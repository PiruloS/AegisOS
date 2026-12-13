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
	"fmt"
	"log"
	"os"
	"os/exec"
	"strconv"
	"sync/atomic"
	"time"

	"aegis/internal/state"
)

type sysPower struct {
	run     func(d time.Duration, name string, args ...string) error
	live    func() bool
	backup  func() bool // runs filetool -b; only called on the installed system
	before  func()      // Wake-on-LAN
	stop    func()      // stops the running game and app (nil in tests)
	mounts  bool        // try "umount -a -r" with a time cap before the forced step
	grace   time.Duration
	backTmo time.Duration
	step    func(string) // step log; nil = log.Printf only
}

// shutdownLogPath keeps the steps of the last shutdown, so a hang can be read on the next boot.
var shutdownLogPath = "/home/tc/.aegis/shutdown.log"

func (p *sysPower) note(s string) {
	log.Printf("aegisd: shutdown step: %s", s)
	if p.step != nil {
		p.step(s)
	}
}

func fileStep(s string) {
	if f, err := os.OpenFile(shutdownLogPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		_, _ = f.WriteString(time.Now().Format(time.RFC3339) + " " + s + "\n")
		_ = f.Sync()
		_ = f.Close()
	}
}

// stopApps stops the game and the app with a 5 s cap, so a stuck child cannot hold the shutdown.
func stopRunningApps() {
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer recoverTo("shutdown_stop")
		if powerArc != nil {
			powerArc.Stop()
		}
		if powerApp != nil {
			powerApp.Stop()
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		log.Printf("aegisd: stopping apps took too long, going on")
	}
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
		stop:    stopRunningApps,
		mounts:  installedSystem(), // live media: the USB is the system itself, leave it to poweroff -f
		step:    fileStep,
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
	p.note(verb + " start live=" + strconv.FormatBool(live))
	if verb == "poweroff" && p.before != nil {
		p.before()
	}
	if p.stop != nil {
		p.stop()
		p.note("apps stopped")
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
	p.note("sync done")
	bin := "/sbin/" + verb
	if !live {
		if p.run(10*time.Second, "sudo", "-n", bin) == nil {
			time.Sleep(p.grace) // init is stopping everything; if we are still here it hung
		}
	}
	if p.mounts {
		// The normal way did not stop us. Remount every disk read-only (8 s cap) so the forced step cannot corrupt ROM disks.
		err := p.run(8*time.Second, "sudo", "-n", "umount", "-a", "-r")
		p.note("umount -a -r err=" + fmt.Sprint(err))
	}
	p.note("forced " + verb)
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
