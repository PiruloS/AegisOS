package remote

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The app sends "ping" every 4 s and treats 12 s of silence as a cut: the server must answer every ping.
// After a cut it reconnects asking for its old player number, and gets it back when it is free.
func TestPingAnswersAndReconnectKeepsThePlayerNumber(t *testing.T) {
	srv, _ := newPadServer(t)
	a := connectPad(t, srv)
	b := connectPad(t, srv)
	if a.player != 1 || b.player != 2 {
		t.Fatalf("players %d %d", a.player, b.player)
	}
	a.send(t, `{"cmd":"ping"}`)
	line, err := a.br.ReadString('\n')
	if err != nil || !strings.Contains(line, `"pong"`) {
		t.Fatalf("ping must get pong: %q %v", line, err)
	}

	// Phone 2 loses Wi-Fi; phone 1 stays.
	_ = b.conn.Close()
	waitFor(t, "slot 2 freed", func() bool { return len(srv.ConnectedSlots()) == 1 })

	// Phone 2 comes back asking for player 2.
	c := connectPadWith(t, srv, `"player":2`)
	if c.player != 2 {
		t.Fatalf("reconnect must keep player 2, got %d", c.player)
	}
	// A third phone asking for a taken number gets a free one.
	d := connectPadWith(t, srv, `"player":1`)
	if d.player == 1 || d.player == 2 || d.player == 0 {
		t.Fatalf("a taken number must not be given twice, got %d", d.player)
	}
	// Phones 1 and 2 must stay open to the end: if the GC collects an unused client, its socket closes and slot 1 frees (the old flake).
	runtime.KeepAlive(a)
	runtime.KeepAlive(c)
}

func connectPadWith(t *testing.T, srv *Server, extra string) *padClient {
	t.Helper()
	c := connectPadRaw(t, srv, fmt.Sprintf(`{"cmd":"auth","pin":"%s",%s}`, srv.GetPIN(), extra))
	time.Sleep(20 * time.Millisecond)
	return c
}
