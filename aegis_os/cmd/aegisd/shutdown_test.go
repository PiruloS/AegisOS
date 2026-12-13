package main

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fakeRun struct {
	calls []string
	fail  map[string]bool // key: full command line
}

func (f *fakeRun) run(_ time.Duration, name string, args ...string) error {
	line := strings.Join(append([]string{name}, args...), " ")
	f.calls = append(f.calls, line)
	if f.fail[line] {
		return errors.New("boom")
	}
	return nil
}

func newFake(live bool) (*sysPower, *fakeRun, *int32) {
	f := &fakeRun{fail: map[string]bool{}}
	var backups int32
	return &sysPower{run: f.run, live: func() bool { return live },
		backup: func() bool { atomic.AddInt32(&backups, 1); return true },
		grace:  time.Millisecond, backTmo: time.Second}, f, &backups
}

func TestShutdownLiveSkipsBackupAndForces(t *testing.T) {
	p, f, b := newFake(true)
	p.do("poweroff")
	if *b != 0 {
		t.Fatal("live system must not run the backup")
	}
	if got := strings.Join(f.calls, "|"); got != "sync|sudo -n /sbin/poweroff -f|sudo -n sh -c echo 1 > /proc/sys/kernel/sysrq; echo o > /proc/sysrq-trigger" {
		t.Fatalf("calls = %s", got)
	}
}

func TestShutdownInstalledBacksUpThenNormalThenForce(t *testing.T) {
	p, f, b := newFake(false)
	p.do("reboot")
	if *b != 1 {
		t.Fatal("installed system must save settings")
	}
	if got := strings.Join(f.calls, "|"); got != "sync|sudo -n /sbin/reboot|sudo -n /sbin/reboot -f|sudo -n sh -c echo 1 > /proc/sys/kernel/sysrq; echo b > /proc/sysrq-trigger" {
		t.Fatalf("calls = %s", got)
	}
}

func TestShutdownFallsBackWhenSudoFails(t *testing.T) {
	p, f, _ := newFake(true)
	f.fail["sudo -n /sbin/poweroff -f"] = true
	p.do("poweroff")
	if last := f.calls[len(f.calls)-2]; last != "/sbin/poweroff -f" {
		t.Fatalf("last = %s", last)
	}
}

func TestShutdownSlowBackupDoesNotBlock(t *testing.T) {
	p, f, _ := newFake(false)
	p.backup = func() bool { time.Sleep(time.Second); return true }
	p.backTmo = 20 * time.Millisecond
	p.do("poweroff")
	if len(f.calls) < 3 {
		t.Fatalf("did not go on: %v", f.calls)
	}
}

func TestShutdownRejectsOtherVerbs(t *testing.T) {
	p, f, _ := newFake(true)
	p.do("rm -rf")
	if len(f.calls) != 0 {
		t.Fatal("must do nothing")
	}
}

func newKey() (*powerKeyState, *int32, *time.Time) {
	var off int32
	now := time.Unix(1000, 0)
	k := newPowerKeyState(func() { atomic.AddInt32(&off, 1) })
	k.ackWait, k.askWait = 30*time.Millisecond, 60*time.Millisecond
	k.now = func() time.Time { return now }
	return k, &off, &now
}

func TestPowerKeyNoAckPowersOff(t *testing.T) {
	k, off, _ := newKey()
	k.press()
	if v := k.view(); !v.Asking || v.Seq != 1 {
		t.Fatalf("view = %+v", v)
	}
	time.Sleep(120 * time.Millisecond)
	if atomic.LoadInt32(off) != 1 {
		t.Fatal("old TV: must power off by itself")
	}
}

func TestPowerKeyAckThenSecondPressPowersOff(t *testing.T) {
	k, off, now := newKey()
	k.press()
	k.ack()
	*now = now.Add(2 * time.Second)
	k.press()
	if atomic.LoadInt32(off) != 1 {
		t.Fatal("second press must power off")
	}
	time.Sleep(120 * time.Millisecond)
	if atomic.LoadInt32(off) != 1 {
		t.Fatal("only once")
	}
}

func TestPowerKeyCancelAndTimeout(t *testing.T) {
	k, off, _ := newKey()
	k.press()
	k.ack()
	k.cancel()
	time.Sleep(120 * time.Millisecond)
	if atomic.LoadInt32(off) != 0 || k.view().Asking {
		t.Fatal("cancel must close without power off")
	}
	k.lastKey = time.Time{}
	k.press()
	k.ack()
	time.Sleep(150 * time.Millisecond)
	// 0.8.2: the TV showed the question and nobody answered: the PC powers off (the button always works).
	if atomic.LoadInt32(off) != 1 || k.view().Asking {
		t.Fatal("no answer after the ack: must power off once")
	}
}

func TestPowerKeyDebounce(t *testing.T) {
	k, _, now := newKey()
	k.press()
	*now = now.Add(200 * time.Millisecond)
	k.press()
	if k.view().Seq != 1 {
		t.Fatal("bounce counted twice")
	}
}

func TestPowerKeyCommandJSON(t *testing.T) {
	out := string(powerKeyCommand(`{"cmd":"power_key"}`))
	if !strings.Contains(out, `"power_key"`) || !strings.Contains(out, `"asking":false`) {
		t.Fatal(out)
	}
}

// 0.8.2: one physical press seen by three devices at once (ACPI button, keyboard, a second button) is one press:
// the first press always asks, it never counts as "yes".
func TestPowerKeyThreeDevicesOnePress(t *testing.T) {
	k, off, _ := newKey()
	done := make(chan struct{})
	for i := 0; i < 3; i++ {
		go func() { k.press(); done <- struct{}{} }()
	}
	for i := 0; i < 3; i++ {
		<-done
	}
	v := k.view()
	if v.Seq != 1 || !v.Asking || atomic.LoadInt32(off) != 0 {
		t.Fatalf("three devices, one press: view=%+v off=%d", v, atomic.LoadInt32(off))
	}
	k.ack()
	k.cancel() // the user said no
	time.Sleep(150 * time.Millisecond)
	if atomic.LoadInt32(off) != 0 {
		t.Fatal("no must not power off")
	}
}

// 0.8.2: with the ack, "yes" in the TV is power_action (not here); a second press still powers off at once.
func TestPowerKeyAckedNoAnswerPowersOffOnce(t *testing.T) {
	k, off, _ := newKey()
	k.press()
	k.ack()
	k.ack() // a second ack does not start a second timer
	time.Sleep(200 * time.Millisecond)
	if atomic.LoadInt32(off) != 1 {
		t.Fatalf("power off count = %d, want 1", atomic.LoadInt32(off))
	}
}

func TestShutdownStopsAppsUnmountsThenForcesAndLogsSteps(t *testing.T) {
	p, f, _ := newFake(false)
	var steps []string
	stopped := false
	p.stop = func() { stopped = true }
	p.mounts = true
	p.step = func(s string) { steps = append(steps, s) }
	p.do("poweroff")
	if !stopped {
		t.Fatal("apps not stopped")
	}
	got := strings.Join(f.calls, "|")
	if !strings.Contains(got, "sudo -n umount -a -r|sudo -n /sbin/poweroff -f") {
		t.Fatalf("umount must come right before -f: %s", got)
	}
	if len(steps) < 4 || !strings.HasPrefix(steps[0], "poweroff start") {
		t.Fatalf("steps = %v", steps)
	}
}
