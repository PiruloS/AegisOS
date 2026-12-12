package remote

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

type padClient struct {
	conn   net.Conn
	br     *bufio.Reader
	player int
}

func (c *padClient) send(t *testing.T, cmd string) {
	t.Helper()
	if _, err := c.conn.Write([]byte(cmd + "\n")); err != nil {
		t.Fatal(err)
	}
}

func connectPad(t *testing.T, srv *Server) *padClient {
	t.Helper()
	return connectPadRaw(t, srv, fmt.Sprintf(`{"cmd":"auth","pin":"%s"}`, srv.GetPIN()))
}

func connectPadRaw(t *testing.T, srv *Server, authLine string) *padClient {
	t.Helper()
	conn, err := net.Dial("tcp4", fmt.Sprintf("127.0.0.1:%d", srv.Snapshot().TCPPort))
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	c := &padClient{conn: conn, br: bufio.NewReader(conn)}
	c.send(t, authLine)
	line, err := c.br.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	var resp struct {
		OK     bool `json:"ok"`
		Player int  `json:"player"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &resp); err != nil || !resp.OK {
		t.Fatalf("auth failed: %s", line)
	}
	_, _ = c.br.ReadString('\n') // console event
	c.player = resp.Player
	return c
}

func newPadServer(t *testing.T) (*Server, *recordedSink) {
	t.Helper()
	sink := &recordedSink{}
	srv, err := NewServer(Config{
		StateDir:      t.TempDir(),
		AssetsDir:     t.TempDir(),
		HTTPAddr:      fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t)),
		TCPAddr:       fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t)),
		DiscoveryAddr: fmt.Sprintf("127.0.0.1:%d", freeUDPPort(t)),
		RetroUDPAddr:  "127.0.0.1:9",
		Sink:          sink,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	return srv, sink
}

// waitFor polls until cond is true (the server handles each connection on its own goroutine).
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestFourPlayersGetOwnPadAndFifthPhoneOnlyControlsTheTV(t *testing.T) {
	srv, sink := newPadServer(t)
	var phones []*padClient
	for i := 1; i <= 4; i++ {
		p := connectPad(t, srv)
		if p.player != i {
			t.Fatalf("phone %d got player %d", i, p.player)
		}
		phones = append(phones, p)
	}
	fifth := connectPad(t, srv)
	if fifth.player != 0 {
		t.Fatalf("the fifth phone must get no pad, got player %d", fifth.player)
	}

	// Each phone presses A (BTN_EAST) and moves both sticks; the event must land on its own pad.
	for i, p := range phones {
		p.send(t, `{"cmd":"pad_btn","code":305,"down":true}`)
		p.send(t, fmt.Sprintf(`{"cmd":"pad_axis","x":%d,"y":0}`, 1000*(i+1)))
		p.send(t, fmt.Sprintf(`{"cmd":"pad_axis2","x":0,"y":%d}`, -1000*(i+1)))
	}
	fifth.send(t, `{"cmd":"pad_btn","code":305,"down":true}`)
	fifth.send(t, `{"cmd":"pad_axis2","x":5,"y":5}`)

	waitFor(t, "all pad events", func() bool {
		sink.mu.Lock()
		defer sink.mu.Unlock()
		return len(sink.padBtns) >= 4 && len(sink.padAxes) >= 4 && len(sink.padAxes2) >= 4
	})
	time.Sleep(80 * time.Millisecond) // room for a wrongly accepted fifth-phone event

	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.padBtns) != 4 || len(sink.padAxes2) != 4 {
		t.Fatalf("the phone without a slot must be ignored: btns=%v axes2=%v", sink.padBtns, sink.padAxes2)
	}
	seen := map[int]bool{}
	for _, e := range sink.padBtns {
		seen[e[0]] = true
	}
	for _, e := range sink.padAxes2 {
		if e[2] != -1000*e[0] {
			t.Errorf("right stick of slot %d carried %d", e[0], e[2])
		}
	}
	for _, e := range sink.padAxes {
		if e[1] != 1000*e[0] {
			t.Errorf("left stick of slot %d carried %d", e[0], e[1])
		}
	}
	for slot := 1; slot <= 4; slot++ {
		if !seen[slot] {
			t.Errorf("slot %d never received its button", slot)
		}
	}
}

func TestStickClicksAndRightStickRangeAreEnforced(t *testing.T) {
	srv, sink := newPadServer(t)
	p := connectPad(t, srv)
	for _, cmd := range []string{
		`{"cmd":"pad_btn","code":317,"down":true}`, // L3
		`{"cmd":"pad_btn","code":318,"down":true}`, // R3
		`{"cmd":"pad_btn","code":319,"down":true}`, // not a pad button
		`{"cmd":"pad_axis2","x":99999,"y":-99999}`, // out of range: clamped
	} {
		p.send(t, cmd)
	}
	waitFor(t, "stick events", func() bool {
		sink.mu.Lock()
		defer sink.mu.Unlock()
		return len(sink.padBtns) >= 2 && len(sink.padAxes2) >= 1
	})
	time.Sleep(60 * time.Millisecond)
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.padBtns) != 2 || sink.padBtns[0][1] != 317 || sink.padBtns[1][1] != 318 {
		t.Fatalf("only L3 and R3 must pass, got %v", sink.padBtns)
	}
	if sink.padAxes2[0][1] != 32767 || sink.padAxes2[0][2] != -32767 {
		t.Fatalf("right stick must be clamped, got %v", sink.padAxes2)
	}
}

func TestFreedSlotIsReusedByTheNextPhone(t *testing.T) {
	srv, _ := newPadServer(t)
	a := connectPad(t, srv)
	b := connectPad(t, srv)
	if a.player != 1 || b.player != 2 {
		t.Fatalf("got players %d and %d", a.player, b.player)
	}
	_ = a.conn.Close()
	waitFor(t, "slot 1 to be freed", func() bool {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		return !srv.slots[0]
	})
	c := connectPad(t, srv)
	if c.player != 1 {
		t.Fatalf("a new phone should take the freed slot 1, got %d", c.player)
	}
}
