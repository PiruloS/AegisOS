package remote

import (
	"bufio"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// r4Start starts a server with a recording sink and returns it with an authenticated phone connection.
func r4Start(t *testing.T, cfg Config) (*Server, *recordedSink, net.Conn, *bufio.Reader) {
	t.Helper()
	sink := &recordedSink{}
	cfg.StateDir = t.TempDir()
	cfg.TCPAddr = fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t))
	cfg.HTTPAddr = fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t))
	cfg.DiscoveryAddr = fmt.Sprintf("127.0.0.1:%d", freeUDPPort(t))
	cfg.Sink = sink
	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	conn, err := net.Dial("tcp4", cfg.TCPAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	br := bufio.NewReader(conn)
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	fmt.Fprintf(conn, "{\"cmd\":\"auth\",\"pin\":\"%s\"}\n", srv.GetPIN())
	for i := 0; i < 2; i++ { // auth reply and the first console event
		if _, err := br.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
	}
	return srv, sink, conn, br
}

// Cause 1 of the freeze: OnEvent (stop the game, open an app) ran inside the loop that reads the phone. A burst of
// 500 presses with 100 "home" keys took 100 x OnEvent time. Measured here with a 20 ms OnEvent; on the TV Stop()
// waits for a process to die, which is much longer.
func TestR4BurstWithSlowOnEventDoesNotFreezeButtons(t *testing.T) {
	var ran atomic.Int32
	_, sink, conn, br := r4Start(t, Config{OnEvent: func(RemoteEvent) {
		time.Sleep(20 * time.Millisecond)
		ran.Add(1)
	}})
	start := time.Now()
	w := bufio.NewWriter(conn)
	for i := 0; i < 500; i++ {
		code := 20 // DPAD_DOWN
		if i%5 == 0 {
			code = 3 // HOME: runs OnEvent
		}
		fmt.Fprintf(w, "{\"cmd\":\"key\",\"code\":%d}\n", code)
	}
	_ = w.Flush()
	for i := 0; i < 500; i++ {
		if _, err := br.ReadString('\n'); err != nil {
			t.Fatalf("reply %d: %v", i, err)
		}
	}
	took := time.Since(start)
	if took > 1500*time.Millisecond {
		t.Fatalf("500 presses took %v: OnEvent blocks the phone loop (100 x 20 ms = 2 s before the fix)", took)
	}
	sink.mu.Lock()
	n := len(sink.keyTaps)
	sink.mu.Unlock()
	if n != 500 {
		t.Fatalf("expected 500 key taps, got %d", n)
	}
	// The events still run, in order, in the background.
	deadline := time.Now().Add(5 * time.Second)
	for ran.Load() < 64 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if ran.Load() == 0 {
		t.Fatal("OnEvent never ran")
	}
	t.Logf("500 presses (100 home) answered in %v; OnEvent ran %d times so far", took, ran.Load())
}

// Cause 2: Snapshot (every TV poll: status, events) scanned the network cards while holding s.mu, so mouse, mode and
// launch commands waited behind it. The 3 ms stands for the scan on the Celeron with the TV busy.
func TestR4SnapshotDoesNotBlockPhoneCommands(t *testing.T) {
	old := privateIP
	privateIP = func() net.IP { time.Sleep(3 * time.Millisecond); return net.ParseIP("10.0.0.2") }
	t.Cleanup(func() { privateIP = old })
	srv, _, conn, br := r4Start(t, Config{})

	var stop atomic.Bool
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ { // the TV polls events (150 ms) and status (1 s); 4 back to back is a worse case
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				srv.Snapshot()
			}
		}()
	}
	lat := make([]time.Duration, 0, 500)
	for i := 0; i < 500; i++ {
		t0 := time.Now()
		fmt.Fprint(conn, "{\"cmd\":\"mouse_btn\",\"btn\":0,\"click\":true}\n")
		if _, err := br.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
		lat = append(lat, time.Since(t0))
	}
	stop.Store(true)
	wg.Wait()
	sort.Slice(lat, func(a, b int) bool { return lat[a] < lat[b] })
	p99, max := lat[len(lat)*99/100], lat[len(lat)-1]
	t.Logf("500 clicks while the TV polls: p99=%v max=%v", p99, max)
	if p99 > 8*time.Millisecond {
		t.Fatalf("p99 %v: commands wait behind Snapshot", p99)
	}
}

// Cause 3: NotifyConsole wrote to every phone in the caller. A phone that is gone but not closed holds 5 s.
func TestR4NotifyConsoleReturnsAtOnce(t *testing.T) {
	srv, _, _, _ := r4Start(t, Config{})
	// A second client whose writeLine blocks: a pipe nobody reads.
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	stuck := &tcpClient{conn: a, bw: bufio.NewWriter(a), ip: "10.9.9.9"}
	srv.mu.Lock()
	srv.writers[stuck] = struct{}{}
	srv.mu.Unlock()
	t0 := time.Now()
	srv.NotifyConsole("snes")
	if d := time.Since(t0); d > 200*time.Millisecond {
		t.Fatalf("NotifyConsole took %v with a stuck phone", d)
	}
	srv.mu.Lock()
	delete(srv.writers, stuck)
	srv.mu.Unlock()
}

// Gyro off: the phone sends mouse_hide. The TV gets {cursor, hide}; moves already on the way are dropped; a real
// move later works again. Phones that never send it (APK 1.2.3) are not changed.
func TestR4MouseHideEventAndLateMoves(t *testing.T) {
	srv, sink, conn, br := r4Start(t, Config{})
	fmt.Fprint(conn, "{\"cmd\":\"mouse_move\",\"dx\":5,\"dy\":0}\n")
	fmt.Fprint(conn, "{\"cmd\":\"mouse_hide\"}\n")
	if line, err := br.ReadString('\n'); err != nil || line != "{\"ok\":true}\n" {
		t.Fatalf("mouse_hide reply %q %v", line, err)
	}
	var hide bool
	for _, ev := range srv.PopEvents() {
		if ev.Type == "cursor" && ev.Value == "hide" {
			hide = true
		}
	}
	if !hide {
		t.Fatal("no {cursor, hide} event for the TV")
	}
	fmt.Fprint(conn, "{\"cmd\":\"mouse_move\",\"dx\":7,\"dy\":0}\n") // late move: dropped
	fmt.Fprint(conn, "{\"cmd\":\"ping\"}\n")
	if _, err := br.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	sink.mu.Lock()
	n := len(sink.moves)
	sink.mu.Unlock()
	if n != 1 {
		t.Fatalf("late move after hide must be dropped, moves=%d", n)
	}
	time.Sleep(450 * time.Millisecond)
	fmt.Fprint(conn, "{\"cmd\":\"mouse_move\",\"dx\":9,\"dy\":0}\n")
	fmt.Fprint(conn, "{\"cmd\":\"ping\"}\n")
	if _, err := br.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	sink.mu.Lock()
	n = len(sink.moves)
	sink.mu.Unlock()
	if n != 2 {
		t.Fatalf("a real move after the window must work, moves=%d", n)
	}
}

// Any navigation press hides the TV cursor (one event, not one per press); a real move lets it come back, and the
// next press hides it again.
func TestR4NavPressHidesCursor(t *testing.T) {
	srv, _, conn, br := r4Start(t, Config{})
	count := func() int {
		n := 0
		for _, ev := range srv.PopEvents() {
			if ev.Type == "cursor" && ev.Value == "hide" {
				n++
			}
		}
		return n
	}
	send := func(line string) {
		fmt.Fprint(conn, line+"\n")
		fmt.Fprint(conn, "{\"cmd\":\"ping\"}\n")
		for {
			l, err := br.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(l, "pong") {
				return
			}
		}
	}
	send(`{"cmd":"key","code":20}`)
	send(`{"cmd":"pad_btn","code":304,"down":true}`)
	send(`{"cmd":"pad_hat","hx":1,"hy":0}`)
	send(`{"cmd":"media","action":"next"}`)
	if n := count(); n != 1 {
		t.Fatalf("4 presses must give 1 hide event, got %d", n)
	}
	send(`{"cmd":"mouse_move","dx":5,"dy":0}`)
	send(`{"cmd":"key","code":20}`)
	if n := count(); n != 1 {
		t.Fatalf("press after a real move must hide again, got %d", n)
	}
	send(`{"cmd":"pad_btn","code":304,"down":false}`)
	send(`{"cmd":"pad_hat","hx":0,"hy":0}`)
	if n := count(); n != 0 {
		t.Fatalf("releases must not hide, got %d", n)
	}
}

// text from the phone: clipboard + Ctrl+V when xclip works, letter by letter when it does not (xclip_missing).
func TestR4TextUsesClipboardThenFallsBack(t *testing.T) {
	old := setClipboard
	t.Cleanup(func() { setClipboard = old })
	var got string
	setClipboard = func(s string) error { got = s; return nil }
	srv, sink, conn, br := r4Start(t, Config{})
	ping := func() {
		fmt.Fprint(conn, "{\"cmd\":\"ping\"}\n")
		for {
			l, err := br.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(l, "pong") {
				return
			}
		}
	}
	_ = srv
	waitSink := func(ok func() bool) { // the text runs on its own worker (B-1)
		for i := 0; i < 300 && !ok(); i++ {
			time.Sleep(10 * time.Millisecond)
		}
	}
	fmt.Fprint(conn, "{\"cmd\":\"text\",\"value\":\"canci\u00f3n larga\"}\n")
	ping()
	waitSink(func() bool { sink.mu.Lock(); defer sink.mu.Unlock(); return len(sink.combos) == 1 })
	sink.mu.Lock()
	combos, chords := len(sink.combos), len(sink.chords)
	ok := combos == 1 && sink.combos[0].code == 47 && len(sink.combos[0].mods) == 1 && sink.combos[0].mods[0] == 29
	sink.mu.Unlock()
	if got != "canci\u00f3n larga" || !ok || chords != 0 {
		t.Fatalf("clipboard=%q combos=%d chords=%d", got, combos, chords)
	}
	setClipboard = func(string) error { return fmt.Errorf("xclip_missing") }
	fmt.Fprint(conn, "{\"cmd\":\"text\",\"value\":\"ab\"}\n")
	ping()
	waitSink(func() bool { sink.mu.Lock(); defer sink.mu.Unlock(); return len(sink.chords) == 2 })
	sink.mu.Lock()
	chords = len(sink.chords)
	sink.mu.Unlock()
	if chords != 2 {
		t.Fatalf("fallback must type 2 letters, got %d", chords)
	}
}

// OK is the only click: cursor visible -> click and keep it; hidden or never moved -> Enter and hide.
func TestR4OKClicksWhenCursorVisible(t *testing.T) {
	_, sink, conn, br := r4Start(t, Config{})
	do := func(line string) {
		fmt.Fprint(conn, line+"\n{\"cmd\":\"ping\"}\n")
		for {
			l, err := br.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(l, "pong") {
				return
			}
		}
	}
	do(`{"cmd":"key","code":23}`) // never moved: Enter
	do(`{"cmd":"mouse_move","dx":4,"dy":0}`)
	do(`{"cmd":"key","code":23}`) // visible: click
	do(`{"cmd":"key","code":23}`) // still visible: click again
	do(`{"cmd":"key","code":20}`) // d-pad hides
	do(`{"cmd":"key","code":23}`) // hidden: Enter
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.clicks) != 2 || len(sink.keyTaps) != 3 {
		t.Fatalf("clicks=%d keyTaps=%v", len(sink.clicks), sink.keyTaps)
	}
}
