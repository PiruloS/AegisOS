package remote

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

// waitPong sends a ping and waits for the pong; it returns how long that took.
func waitPong(t *testing.T, conn io.Writer, readLine func() string) time.Duration {
	t.Helper()
	start := time.Now()
	fmt.Fprint(conn, "{\"cmd\":\"ping\"}\n")
	for {
		if strings.Contains(readLine(), "pong") {
			return time.Since(start)
		}
	}
}

// M-8: a move with dx=0 and dy=0 (TCP or UDP) must not show the cursor again nor renew lastMove.
func TestR4EmptyMoveDoesNotShowCursor(t *testing.T) {
	srv, _, conn, br := r4Start(t, Config{})
	line := func() string {
		l, err := br.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	fmt.Fprint(conn, "{\"cmd\":\"mouse_move\",\"dx\":6,\"dy\":0}\n")
	waitPong(t, conn, line)
	if !srv.cursorVisible() {
		t.Fatal("a real move must show the cursor")
	}
	fmt.Fprint(conn, "{\"cmd\":\"mouse_hide\"}\n")
	time.Sleep(450 * time.Millisecond) // past hideUntil: the next real move would end the hidden state
	fmt.Fprint(conn, "{\"cmd\":\"mouse_move\",\"dx\":0,\"dy\":0}\n")
	waitPong(t, conn, line)
	if srv.cursorVisible() {
		t.Fatal("an empty TCP move showed the cursor again")
	}
	srv.handleUDPMove(fmt.Sprintf("AGMV:%s:0:0", srv.GetPIN()), "127.0.0.1")
	if srv.cursorVisible() {
		t.Fatal("an empty UDP move showed the cursor again")
	}
	fmt.Fprint(conn, "{\"cmd\":\"mouse_move\",\"dx\":2,\"dy\":0}\n")
	waitPong(t, conn, line)
	if !srv.cursorVisible() {
		t.Fatal("a real move after the hide must show it")
	}
}

// M-7: "always" mode shows the cursor without a recent move; "auto" only 25 s after a move; a nav press hides both.
func TestR4CursorVisibleFollowsTVMode(t *testing.T) {
	mode := "auto"
	srv, _, _, _ := r4Start(t, Config{CursorMode: func() string { return mode }})
	if srv.cursorVisible() {
		t.Fatal("auto, never moved: hidden")
	}
	mode = "always"
	if !srv.cursorVisible() {
		t.Fatal("always, never moved: shown")
	}
	srv.noteNav()
	if srv.cursorVisible() {
		t.Fatal("a navigation press hides it also in always")
	}
	mode = "auto"
	srv.mu.Lock()
	srv.cursorHidden = false
	srv.lastMove = time.Now().Add(-26 * time.Second)
	srv.mu.Unlock()
	if srv.cursorVisible() {
		t.Fatal("26 s after the move the TV may already hide it: the server must say hidden")
	}
	srv.mu.Lock()
	srv.lastMove = time.Now().Add(-20 * time.Second)
	srv.mu.Unlock()
	if !srv.cursorVisible() {
		t.Fatal("20 s after the move it is still shown")
	}
}

// B-1: a slow clipboard (xclip up to 2 s) must not hold the phone loop, and the text still goes before the Enter after it.
func TestR4SlowClipboardDoesNotBlockPhone(t *testing.T) {
	old := setClipboard
	t.Cleanup(func() { setClipboard = old })
	release := make(chan struct{})
	setClipboard = func(string) error { <-release; return nil }
	_, sink, conn, br := r4Start(t, Config{})
	line := func() string {
		l, err := br.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	fmt.Fprint(conn, "{\"cmd\":\"text\",\"value\":\"hola\"}\n{\"cmd\":\"text_live\",\"op\":\"enter\"}\n")
	if d := waitPong(t, conn, line); d > 500*time.Millisecond {
		t.Fatalf("the phone loop waited %v for the clipboard", d)
	}
	sink.mu.Lock()
	early := len(sink.combos) + len(sink.keyTaps)
	sink.mu.Unlock()
	if early != 0 {
		t.Fatalf("Enter ran before the paste finished (%d keys)", early)
	}
	close(release)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sink.mu.Lock()
		n := len(sink.keyTaps)
		sink.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.combos) != 1 || len(sink.keyTaps) != 1 || sink.keyTaps[0] != 28 {
		t.Fatalf("want paste then Enter, got combos=%d keyTaps=%v", len(sink.combos), sink.keyTaps)
	}
}

// The "apps" command: one line with the TV's real apps; a 1.2.3 phone never sends it and ignores unknown lines.
func TestR4AppsCommandAnswersWithTVApps(t *testing.T) {
	_, _, conn, br := r4Start(t, Config{ListApps: func() []AppInfo {
		return []AppInfo{{ID: "browser", Name: "Navegador", Kind: "browser"}, {ID: "jellyfin", Name: "Jellyfin", Kind: "webapp"}}
	}})
	fmt.Fprint(conn, "{\"cmd\":\"apps\"}\n")
	for i := 0; i < 5; i++ {
		l, err := br.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(l, `"event":"apps"`) {
			continue
		}
		var got struct {
			OK   bool      `json:"ok"`
			Apps []AppInfo `json:"apps"`
		}
		if err := json.Unmarshal([]byte(l), &got); err != nil || !got.OK || len(got.Apps) != 2 || got.Apps[1].ID != "jellyfin" {
			t.Fatalf("bad apps line %q err=%v", l, err)
		}
		return
	}
	t.Fatal("no apps line")
}
