package remote

import (
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func movesOf(r *recordedSink) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.moves)
}

func TestUDPMoveNeedsPINAndMenuAndRate(t *testing.T) {
	sink := &recordedSink{}
	s, err := NewServer(Config{StateDir: t.TempDir(), AssetsDir: t.TempDir(), Sink: sink})
	if err != nil {
		t.Fatal(err)
	}
	pin := s.GetPIN()
	s.handleUDPMove("AGMV:0000x:5:5", "10.0.0.9")
	if movesOf(sink) != 0 {
		t.Fatal("a wrong PIN must not move the mouse")
	}
	// A connected phone no longer lets a wrong PIN through.
	s.mu.Lock()
	s.writers[&tcpClient{}] = struct{}{}
	s.mu.Unlock()
	s.handleUDPMove("AGMV:0000x:5:5", "10.0.0.9")
	if movesOf(sink) != 0 {
		t.Fatal("a wrong PIN must not move the mouse, even with a phone connected")
	}
	s.handleUDPMove("AGMV:"+pin+":5:5", "10.0.0.9")
	if movesOf(sink) != 1 {
		t.Fatal("the right PIN moves the mouse")
	}
	s.mu.Lock()
	s.console = "snes"
	s.mu.Unlock()
	s.handleUDPMove("AGMV:"+pin+":5:5", "10.0.0.9")
	if movesOf(sink) != 1 {
		t.Fatal("no mouse move while a game runs")
	}
	s.mu.Lock()
	s.console = ""
	s.mu.Unlock()
	for i := 0; i < udpMoveMax+50; i++ {
		s.handleUDPMove("AGMV:"+pin+":1:1", "10.0.0.9")
	}
	if got := movesOf(sink); got > udpMoveMax {
		t.Fatalf("rate limit not applied: %d moves", got)
	}
}

func TestDiscoveryHidesPINOnlyWhenRequired(t *testing.T) {
	var on atomic.Bool
	srv, err := NewServer(Config{
		StateDir:      t.TempDir(),
		AssetsDir:     t.TempDir(),
		HTTPAddr:      fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t)),
		TCPAddr:       fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t)),
		DiscoveryAddr: fmt.Sprintf("127.0.0.1:%d", freeUDPPort(t)),
		RetroUDPAddr:  "127.0.0.1:9",
		Sink:          &recordedSink{},
		PINRequired:   func() bool { return on.Load() },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ask := func() string {
		c, err := net.Dial("udp4", fmt.Sprintf("127.0.0.1:%d", srv.Snapshot().DiscoveryPort))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		_, _ = c.Write([]byte(DiscoveryMagic))
		buf := make([]byte, 1024)
		n, err := c.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		return string(buf[:n])
	}
	if got := ask(); !strings.Contains(got, `"pin":"`+srv.GetPIN()+`"`) {
		t.Fatalf("PIN off: discovery keeps the PIN: %s", got)
	}
	on.Store(true)
	if got := ask(); strings.Contains(got, `"pin"`) {
		t.Fatalf("PIN on: discovery must not send the PIN: %s", got)
	}
}

func TestUDPBadPINFloodDoesNotStarveValidPhone(t *testing.T) {
	sink := &recordedSink{}
	s, err := NewServer(Config{StateDir: t.TempDir(), AssetsDir: t.TempDir(), Sink: sink})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600; i++ {
		s.handleUDPMove("AGMV:0000x:5:5", "10.0.0.66")
	}
	s.handleUDPMove("AGMV:"+s.GetPIN()+":5:5", "10.0.0.7")
	if movesOf(sink) != 1 {
		t.Fatal("bad-PIN flood must not stop a valid move from another address")
	}
	if !s.limiter.blocked("10.0.0.66") {
		t.Fatal("repeated bad PINs must block the sender")
	}
	s.handleUDPMove("AGMV:"+s.GetPIN()+":5:5", "10.0.0.66")
	if movesOf(sink) != 1 {
		t.Fatal("a blocked address must not move the mouse")
	}
}

func TestRegeneratePINClosesAuthedConnections(t *testing.T) {
	s, err := NewServer(Config{StateDir: t.TempDir(), AssetsDir: t.TempDir(), Sink: &recordedSink{}})
	if err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	defer b.Close()
	s.mu.Lock()
	s.writers[&tcpClient{conn: a}] = struct{}{}
	s.mu.Unlock()
	old := s.GetPIN()
	for s.RegeneratePIN() == old {
	}
	_ = b.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := b.Read(make([]byte, 1)); err == nil || strings.Contains(err.Error(), "timeout") {
		t.Fatalf("connection should be closed after the PIN changed, got %v", err)
	}
}
