//go:build !linux

package arcade

import "os/exec"

func prepareGameCmd(cmd *exec.Cmd) {}

func signalGameCmd(cmd *exec.Cmd, kill bool) {
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
