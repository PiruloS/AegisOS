//go:build linux

package arcade

import (
	"os/exec"
	"syscall"
)

// prepareGameCmd puts the child in its own process group so the whole group can be signalled.
func prepareGameCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// signalGameCmd sends sig to the child's process group (falls back to the process).
func signalGameCmd(cmd *exec.Cmd, kill bool) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	sig := syscall.SIGTERM
	if kill {
		sig = syscall.SIGKILL
	}
	if err := syscall.Kill(-cmd.Process.Pid, sig); err != nil {
		if kill {
			_ = cmd.Process.Kill()
		} else {
			_ = cmd.Process.Signal(sig)
		}
	}
}
