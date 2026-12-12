//go:build !linux

package installer

import "os/exec"

// killGroupOnCancel: the installer only runs on Linux; elsewhere the default kill applies.
func killGroupOnCancel(cmd *exec.Cmd) {}
