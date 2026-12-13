package remote

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func r4cLines(t *testing.T, br interface{ ReadString(byte) (string, error) }) func() string {
	return func() string {
		for {
			l, err := br.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(l, `"ok":`) { // skip the console event lines
				return l
			}
		}
	}
}

// M-1 / M-2: an invented or hidden app id is refused; nothing is emitted and the console does not change.
func TestR4cLaunchUnknownOrHiddenAppIsRefused(t *testing.T) {
	launchedCh := make(chan string, 8)
	cfg := Config{
		ListApps: func() []AppInfo { return []AppInfo{{ID: "jellyfin", Name: "Jellyfin"}} }, // hidden apps are not in this list
		OnEvent: func(ev RemoteEvent) {
			if ev.Type == "launch" {
				launchedCh <- ev.Value
			}
		},
	}
	_, _, conn, br := r4Start(t, cfg)
	line := r4cLines(t, br)
	fmt.Fprint(conn, "{\"cmd\":\"launch\",\"pkg\":\"inventada\"}\n")
	if l := line(); !strings.Contains(l, `"error":"unknown_app"`) {
		t.Fatalf("invented id answer: %q", l)
	}
	fmt.Fprint(conn, "{\"cmd\":\"launch\",\"pkg\":\"app-oculta\"}\n")
	if l := line(); !strings.Contains(l, `"error":"unknown_app"`) {
		t.Fatalf("hidden id answer: %q", l)
	}
	fmt.Fprint(conn, "{\"cmd\":\"launch\",\"pkg\":\"jellyfin\"}\n")
	if l := line(); !strings.Contains(l, `"ok":true`) {
		t.Fatalf("visible app answer: %q", l)
	}
	fmt.Fprint(conn, "{\"cmd\":\"launch\",\"pkg\":\"com.retroarch\"}\n")
	if l := line(); !strings.Contains(l, `"ok":true`) {
		t.Fatalf("retroarch answer: %q", l)
	}
	var launched []string
	for len(launched) < 2 {
		select {
		case v := <-launchedCh:
			launched = append(launched, v)
		case <-time.After(2 * time.Second):
			t.Fatalf("only the valid ones may reach the TV, got %v", launched)
		}
	}
	time.Sleep(100 * time.Millisecond)
	if len(launchedCh) != 0 || launched[0] != "jellyfin" || launched[1] != "retroarch" {
		t.Fatalf("only the valid ones may reach the TV, got %v + %d more", launched, len(launchedCh))
	}
}

// M-3: what the TV reports beats the guess; unknown goes back to guessing; a nav press still hides.
func TestR4cTVCursorStateWins(t *testing.T) {
	srv, _, _, _ := r4Start(t, Config{CursorMode: func() string { return "always" }})
	if !srv.cursorVisible() {
		t.Fatal("always, nothing reported: the guess says visible")
	}
	srv.SetTVCursor(false)
	if srv.cursorVisible() {
		t.Fatal("the TV says hidden: no click may go out")
	}
	srv.SetTVCursor(true)
	if !srv.cursorVisible() {
		t.Fatal("the TV says visible")
	}
	srv.noteNav()
	if srv.cursorVisible() {
		t.Fatal("a navigation press hides it even if the report was still 'visible'")
	}
	srv.ForgetTVCursor()
	srv.mu.Lock()
	srv.cursorHidden = false
	srv.mu.Unlock()
	if !srv.cursorVisible() {
		t.Fatal("after ForgetTVCursor the guess returns")
	}
}

// R5 B-3: a TV report older than 60 s is stale; OK must then send Enter, not click.
func TestR4cTVCursorReportExpires(t *testing.T) {
	srv, _, _, _ := r4Start(t, Config{CursorMode: func() string { return "always" }})
	srv.SetTVCursor(true)
	if !srv.cursorVisible() {
		t.Fatal("fresh report: visible")
	}
	srv.mu.Lock()
	srv.tvCursorAt = time.Now().Add(-61 * time.Second)
	srv.mu.Unlock()
	if srv.cursorVisible() {
		t.Fatal("a report older than 60 s must not allow a click")
	}
	srv.SetTVCursor(true)
	if !srv.cursorVisible() {
		t.Fatal("a new report brings it back")
	}
}

// B-1: the apps answer is reused for 2 s, so a loop of "apps" reads the state once.
func TestR4cAppsAnswerIsCached(t *testing.T) {
	var calls int32
	srv, _, _, _ := r4Start(t, Config{ListApps: func() []AppInfo {
		atomic.AddInt32(&calls, 1)
		return []AppInfo{{ID: "a", Name: "A"}}
	}})
	for i := 0; i < 5; i++ {
		if l := srv.appsLineCached(); !strings.Contains(l, `"id":"a"`) {
			t.Fatalf("bad line %q", l)
		}
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("ListApps ran %d times for 5 asks", n)
	}
	srv.mu.Lock()
	srv.appsAt = time.Now().Add(-3 * time.Second)
	srv.mu.Unlock()
	srv.appsLineCached()
	if n := atomic.LoadInt32(&calls); n != 2 {
		t.Fatalf("after 2 s it must read again, calls=%d", n)
	}
}

// B-3: a long text without xclip is answered, not dropped in silence.
func TestR4cLongTextWithoutXclipSaysSo(t *testing.T) {
	old := clipboardAvailable
	t.Cleanup(func() { clipboardAvailable = old })
	clipboardAvailable = func() bool { return false }
	_, _, conn, br := r4Start(t, Config{})
	line := r4cLines(t, br)
	fmt.Fprintf(conn, "{\"cmd\":\"text\",\"value\":\"%s\"}\n", strings.Repeat("a", 241))
	if l := line(); !strings.Contains(l, `"error":"text_too_long"`) {
		t.Fatalf("answer: %q", l)
	}
	fmt.Fprintf(conn, "{\"cmd\":\"text\",\"value\":\"%s\"}\n", strings.Repeat("a", 240))
	if l := line(); !strings.Contains(l, `"ok":true`) {
		t.Fatalf("240 letters are typed: %q", l)
	}
	clipboardAvailable = func() bool { return true }
	fmt.Fprintf(conn, "{\"cmd\":\"text\",\"value\":\"%s\"}\n", strings.Repeat("a", 300))
	if l := line(); !strings.Contains(l, `"ok":true`) {
		t.Fatalf("with xclip a long text is fine: %q", l)
	}
}
