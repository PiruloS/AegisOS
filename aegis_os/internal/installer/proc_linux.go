//go:build linux

package installer

import (
	"os/exec"
	"syscall"
)

// killGroupOnCancel puts the command in its own process group and kills the whole group on timeout,
// so "sudo parted ..." dies together with its child.
// shortcut: when sudo runs the child as root, a non-root caller may not be allowed to signal it (EPERM);
// WaitDelay still frees the installer. Upgrade: run the installer helper as root.
func killGroupOnCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
