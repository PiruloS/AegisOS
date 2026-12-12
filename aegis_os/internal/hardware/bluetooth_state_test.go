package hardware

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

const testMAC = "AA:BB:CC:DD:EE:01"

func btRunner(out map[string]string, errs map[string]error) *simRunner {
	return &simRunner{
		bins:  map[string]string{"bluetoothctl": "/usr/bin/bluetoothctl"},
		globs: map[string][]string{"/sys/class/bluetooth/hci*": {"/sys/class/bluetooth/hci0"}},
		out:   out,
		errs:  errs,
	}
}

func TestBTScanStates(t *testing.T) {
	devs := "Device " + testMAC + " 8BitDo Pro 2\n"
	r := btRunner(map[string]string{"bluetoothctl show": "Controller 00:11 (public)\n\tPowered: yes\n", "bluetoothctl devices": devs}, nil)
	svc := &Service{Runner: r, StateDir: t.TempDir()}
	st, step := svc.ScanBTState(5)
	if step.State != BTStateFound || step.Code != "bt_found" || st.Op.State != BTStateFound || step.MsgES == "" || step.MsgEN == "" {
		t.Fatalf("step %+v", step)
	}
	// Every bluetoothctl call goes through Runner.Run, which always takes a timeout: the scan has seconds+3.
	// Nothing found: failed / not_found.
	r2 := btRunner(map[string]string{"bluetoothctl show": "Controller 00:11\n"}, nil)
	_, step = (&Service{Runner: r2, StateDir: t.TempDir()}).ScanBTState(5)
	if step.State != BTStateFailed || step.Cause != BTCauseNotFound || step.Code != "bt_failed_not_found" {
		t.Fatalf("step %+v", step)
	}
	// Scan timed out and nothing found.
	r3 := btRunner(map[string]string{"bluetoothctl show": "Controller 00:11\n"}, map[string]error{"bluetoothctl --timeout 5 scan on": context.DeadlineExceeded})
	_, step = (&Service{Runner: r3, StateDir: t.TempDir()}).ScanBTState(5)
	if step.Cause != BTCauseTimeout {
		t.Fatalf("step %+v", step)
	}
	// No adapter at all.
	r4 := btRunner(nil, nil)
	r4.globs = nil
	_, step = (&Service{Runner: r4, StateDir: t.TempDir()}).ScanBTState(5)
	if step.Cause != BTCauseNoAdapter || step.Code != "bt_failed_no_adapter" {
		t.Fatalf("step %+v", step)
	}
	// No bluetoothctl: the old error text stays.
	r5 := &simRunner{}
	if _, err := (&Service{Runner: r5, StateDir: t.TempDir()}).ScanBT(5); err == nil || err.Error() != "bluetoothctl_missing" {
		t.Fatalf("err %v", err)
	}
}

func TestBTConnectStates(t *testing.T) {
	show := "Controller 00:11 (public)\n"
	devs := "Device " + testMAC + " 8BitDo Pro 2\n"
	base := func() map[string]string {
		return map[string]string{"bluetoothctl show": show, "bluetoothctl devices": devs}
	}
	// Success: trust, pair, connect; ends connected and the order of states was pairing -> connecting -> connected.
	out := base()
	out["bluetoothctl pair "+testMAC] = "Pairing successful\n"
	out["bluetoothctl connect "+testMAC] = "Connection successful\n"
	r := btRunner(out, nil)
	svc := &Service{Runner: r, StateDir: t.TempDir()}
	st, err := svc.ConnectBT(strings.ToLower(testMAC))
	if err != nil || st.Op.State != BTStateConnected || st.Op.Code != "bt_connected" || st.Op.Name != "8BitDo Pro 2" {
		t.Fatalf("err=%v op=%+v", err, st.Op)
	}
	if st.Op.Seq < 4 {
		t.Fatalf("each step must bump seq: %d", st.Op.Seq)
	}
	// The pad refuses the pairing.
	out = base()
	out["bluetoothctl pair "+testMAC] = "Failed to pair: org.bluez.Error.AuthenticationFailed\n"
	r = btRunner(out, map[string]error{"bluetoothctl pair " + testMAC: errors.New("exit 1")})
	svc = &Service{Runner: r, StateDir: t.TempDir()}
	st, err = svc.ConnectBT(testMAC)
	if err == nil || st.Op.Cause != BTCauseRejected || st.Op.Code != "bt_failed_rejected" {
		t.Fatalf("err=%v op=%+v", err, st.Op)
	}
	for _, c := range r.calls {
		if strings.Contains(c, "connect") {
			t.Fatal("must not try to connect after a rejected pairing")
		}
	}
	// Pairing takes too long.
	out = base()
	r = btRunner(out, map[string]error{"bluetoothctl pair " + testMAC: context.DeadlineExceeded})
	st, _ = (&Service{Runner: r, StateDir: t.TempDir()}).ConnectBT(testMAC)
	if st.Op.Cause != BTCauseTimeout {
		t.Fatalf("op=%+v", st.Op)
	}
	// Already paired, connect fails: the pad is not in range.
	out = base()
	out["bluetoothctl pair "+testMAC] = "Failed to pair: org.bluez.Error.AlreadyExists\n"
	out["bluetoothctl connect "+testMAC] = "Device " + testMAC + " not available\n"
	r = btRunner(out, map[string]error{"bluetoothctl connect " + testMAC: errors.New("exit 1")})
	st, err = (&Service{Runner: r, StateDir: t.TempDir()}).ConnectBT(testMAC)
	if err == nil || !strings.HasPrefix(err.Error(), "bt_connect_failed") || st.Op.Cause != BTCauseNotFound {
		t.Fatalf("err=%v op=%+v", err, st.Op)
	}
	// Bad MAC.
	svc = &Service{Runner: btRunner(base(), nil), StateDir: t.TempDir()}
	_, step := svc.ConnectBTState("nope")
	if step.Cause != BTCauseBadMAC {
		t.Fatalf("step %+v", step)
	}
}

func TestBTTextsComplete(t *testing.T) {
	for _, c := range []BTCause{BTCauseNoAdapter, BTCauseRejected, BTCauseTimeout, BTCauseNotFound, BTCauseBadMAC, BTCauseOther} {
		s := NewBTStep(BTStateFailed, c)
		if s.MsgES == "" || s.MsgEN == "" || s.Code != fmt.Sprintf("bt_failed_%s", c) {
			t.Errorf("cause %s: %+v", c, s)
		}
	}
	for _, st := range []BTState{BTStateSearching, BTStateFound, BTStatePairing, BTStatePaired, BTStateConnecting, BTStateConnected} {
		if s := NewBTStep(st, ""); s.MsgES == "" || s.MsgEN == "" {
			t.Errorf("state %s has no text", st)
		}
	}
}
