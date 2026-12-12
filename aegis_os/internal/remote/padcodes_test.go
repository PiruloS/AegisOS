package remote

import (
	"testing"
	"time"

	"aegis/internal/uinput"
)

// The phone sends the top face button as BTN_NORTH (307) and the left one as BTN_WEST (308). The virtual pad must
// emit them swapped, because SDL (TV and RetroArch) reads 307 as "X" (left) and 308 as "Y" (top). Other codes pass.
func TestPhoneTopAndLeftButtonsReachThePadByPosition(t *testing.T) {
	srv, sink := newPadServer(t)
	p := connectPad(t, srv)
	for _, c := range []string{
		`{"cmd":"pad_btn","code":307,"down":true}`, // phone: top
		`{"cmd":"pad_btn","code":308,"down":true}`, // phone: left
		`{"cmd":"pad_btn","code":304,"down":true}`, // phone: bottom
	} {
		p.send(t, c)
	}
	waitFor(t, "three buttons", func() bool {
		sink.mu.Lock()
		defer sink.mu.Unlock()
		return len(sink.padBtns) >= 3
	})
	time.Sleep(30 * time.Millisecond)
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if sink.padBtns[0][1] != 308 || sink.padBtns[1][1] != 307 || sink.padBtns[2][1] != 304 {
		t.Fatalf("want 308, 307, 304 on the virtual pad, got %v", sink.padBtns)
	}
	for _, c := range []uint16{304, 305, 310, 311, 314, 315, 317, 318, 544} {
		if uinput.PhoneToPadCode(c) != c {
			t.Errorf("code %d must pass unchanged", c)
		}
	}
	if len(srv.ConnectedSlots()) != 1 || srv.ConnectedSlots()[0] != p.player {
		t.Fatalf("connected slots: %v, phone is player %d", srv.ConnectedSlots(), p.player)
	}
}
