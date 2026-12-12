//go:build !linux

package apps

import "os/exec"

func prepareChildCmd(cmd *exec.Cmd) {}

func killChildCmd(cmd *exec.Cmd) error {
	if cmd != nil && cmd.Process != nil {
		return cmd.Process.Kill()
	}
	return nil
}
