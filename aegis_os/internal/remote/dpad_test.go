package remote

import (
	"reflect"
	"testing"
	"time"
)

// The phone's d-pad (pad_hat) must also press the BTN_DPAD_* buttons, because SDL reads the virtual pad's d-pad
// from them. Only changes are sent, and going back to the middle releases what was held.
func TestPhoneDpadAlsoPressesDpadButtons(t *testing.T) {
	srv, sink := newPadServer(t)
	p := connectPad(t, srv)
	for _, c := range []string{
		`{"cmd":"pad_hat","hx":1,"hy":0}`,  // right
		`{"cmd":"pad_hat","hx":1,"hy":-1}`, // right + up
		`{"cmd":"pad_hat","hx":0,"hy":0}`,  // middle
	} {
		p.send(t, c)
	}
	waitFor(t, "d-pad buttons", func() bool {
		sink.mu.Lock()
		defer sink.mu.Unlock()
		return len(sink.padHats) >= 3 && len(sink.padBtns) >= 4
	})
	time.Sleep(30 * time.Millisecond)
	sink.mu.Lock()
	defer sink.mu.Unlock()
	type ev struct {
		code int
		down int
	}
	var got []ev
	for _, b := range sink.padBtns {
		got = append(got, ev{b[1], b[2]})
	}
	want := []ev{{547, 1}, {544, 1}, {544, 0}, {547, 0}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("d-pad buttons: got %v want %v (right down, up down, up up, right up)", got, want)
	}
	if len(sink.padHats) != 3 {
		t.Fatalf("the hat must still be sent: %v", sink.padHats)
	}
}
