package hardware

import (
	"context"
	"sync"
	"testing"
	"time"
)

// hangRunner makes every bluetoothctl call take its whole time limit (on a fake clock) and fail.
type hangRunner struct {
	simRunner
	mu    *sync.Mutex
	clock *time.Time
	spent time.Duration
}

func (h *hangRunner) Run(timeout time.Duration, name string, args ...string) (string, error) {
	if len(args) > 0 && args[0] == "show" {
		*h.clock = h.clock.Add(timeout)
		h.spent += timeout
		return "Controller 00:11\n", nil
	}
	*h.clock = h.clock.Add(timeout)
	h.spent += timeout
	return "", context.DeadlineExceeded
}

func TestBTConnectStaysInBudget(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	old := btNow
	btNow = func() time.Time { return clock }
	defer func() { btNow = old }()
	h := &hangRunner{clock: &clock, mu: &sync.Mutex{}}
	h.bins = map[string]string{"bluetoothctl": "/usr/bin/bluetoothctl"}
	h.globs = map[string][]string{"/sys/class/bluetooth/hci*": {"/sys/class/bluetooth/hci0"}}
	svc := &Service{Runner: h, StateDir: t.TempDir()}
	start := clock
	st, step := svc.ConnectBTState(testMAC)
	if el := clock.Sub(start); el > 31*time.Second {
		t.Fatalf("connect took %v on the fake clock", el)
	}
	if step.State != BTStateFailed || step.Cause != BTCauseTimeout || st.Op.Code != "bt_failed_timeout" {
		t.Fatalf("final step must be failed/timeout: %+v", step)
	}
}

func TestBTStepGoesStale(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	old := btNow
	btNow = func() time.Time { return clock }
	defer func() { btNow = old }()
	svc := &Service{Runner: &simRunner{}, StateDir: t.TempDir()}
	svc.setBT(BTStateConnected, "", testMAC, "pad")
	if got := svc.BTStepNow(); got.State != BTStateConnected || got.Time != clock.Unix() {
		t.Fatalf("fresh step: %+v", got)
	}
	clock = clock.Add(59 * time.Second)
	if got := svc.BTStepNow(); got.State != BTStateConnected {
		t.Fatalf("59 s old must stay: %+v", got)
	}
	clock = clock.Add(2 * time.Second)
	if got := svc.BTStepNow(); got.State != BTStateIdle || got.Code != "bt_idle" {
		t.Fatalf("61 s old must be idle: %+v", got)
	}
}
