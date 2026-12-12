package main

// Power off and reboot of the whole machine (0.8.1).
//
// Why the old way failed on the live system (Ventoy): "sudo /sbin/poweroff" asks Tiny Core's init to run
// rc.shutdown. On live media there is no save partition, the extensions sit on a read-only loop mount, and
// rc.shutdown / filetool.sh print errors on the screen and may hang. Now:
//
//	live       sync, then "poweroff -f" at once (no save, no rc.shutdown, no messages)
//	installed  save the settings (filetool, 15 s limit), sync, normal poweroff, and after 30 s "poweroff -f"
//
// Both always end in "poweroff -f" if the normal way did not stop the machine. Nothing here prints to the screen.

import (
	"context"
	"log"
	"os/exec"
	"sync/atomic"
	"time"

	"aegis/internal/state"
)

type sysPower struct {
	run     func(d time.Duration, name string, args ...string) error
	live    func() bool
	backup  func() bool // runs filetool -b; only called on the installed system
	before  func()      // Wake-on-LAN
	grace   time.Duration
	backTmo time.Duration
}

var shutdownBusy atomic.Bool

func runErr(d time.Duration, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	err := exec.CommandContext(ctx, name, args...).Run() // no stdin/stdout/stderr: nothing reaches the screen
	if err != nil {
		log.Printf("aegisd: %s %v: %v", name, args, err)
	}
	return err
}

func realSysPower() *sysPower {
	return &sysPower{
		run:     runErr,
		live:    func() bool { return !installedSystem() },
		backup:  state.PersistBackup,
		before:  w7BeforePoweroff,
		grace:   30 * time.Second,
		backTmo: 15 * time.Second,
	}
}

// systemPower stops the machine. verb is "poweroff" or "reboot". It returns only if the machine is still on.
func (p *sysPower) do(verb string) {
	if verb != "poweroff" && verb != "reboot" {
		return
	}
	if !shutdownBusy.CompareAndSwap(false, true) {
		return // already going down
	}
	defer shutdownBusy.Store(false)
	live := p.live()
	if verb == "poweroff" && p.before != nil {
		p.before()
	}
	if !live && p.backup != nil {
		done := make(chan struct{})
		go func() { p.backup(); close(done) }()
		select {
		case <-done:
		case <-time.After(p.backTmo):
			log.Printf("aegisd: save of settings took too long, going on")
		}
	}
	_ = p.run(10*time.Second, "sync")
	bin := "/sbin/" + verb
	if !live {
		if p.run(10*time.Second, "sudo", "-n", bin) == nil {
			time.Sleep(p.grace) // init is stopping everything; if we are still here it hung
		}
	}
	log.Printf("aegisd: %s now (live=%v)", verb, live)
	if p.run(10*time.Second, "sudo", "-n", bin, "-f") != nil {
		_ = p.run(10*time.Second, bin, "-f") // aegisd runs as root on some setups
	}
	// 0.8.2: still here (a forced poweroff should not return): ask the kernel directly (sysrq o = off, b = reboot).
	time.Sleep(p.grace / 6)
	letter := "o"
	if verb == "reboot" {
		letter = "b"
	}
	log.Printf("aegisd: %s did not stop the machine, using sysrq", verb)
	_ = p.run(10*time.Second, "sudo", "-n", "sh", "-c", "echo 1 > /proc/sys/kernel/sysrq; echo "+letter+" > /proc/sysrq-trigger")
}

func systemPowerAction(verb string) { realSysPower().do(verb) }
