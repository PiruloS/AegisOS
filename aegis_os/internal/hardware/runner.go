// Package hardware provides Wi-Fi, Bluetooth, PipeWire/ALSA audio routing, and GPU/VA-API inspection.
package hardware

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Runner abstracts external CLI calls and sysfs reads so hardware managers stay testable off-target.
type Runner interface {
	LookPath(name string) (string, error)
	Run(timeout time.Duration, name string, args ...string) (string, error)
	RunStdin(timeout time.Duration, stdin, name string, args ...string) (string, error)
	ReadFile(path string) (string, error)
	WriteFile(path string, data []byte, perm fs.FileMode) error
	Glob(pattern string) ([]string, error)
}

// OSRunner executes real Linux commands and filesystem operations.
type OSRunner struct{}

func (OSRunner) LookPath(name string) (string, error) {
	return exec.LookPath(name)
}

func (OSRunner) Run(timeout time.Duration, name string, args ...string) (string, error) {
	return (OSRunner{}).RunStdin(timeout, "", name, args...)
}

func (OSRunner) RunStdin(timeout time.Duration, stdin, name string, args ...string) (string, error) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		cmd.Stdin = bytes.NewBufferString(stdin)
	}
	out, err := cmd.CombinedOutput()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return string(out), context.DeadlineExceeded
	}
	return string(out), err
}

func (OSRunner) ReadFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	return string(b), err
}

func (OSRunner) WriteFile(path string, data []byte, perm fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, perm)
}

func (OSRunner) Glob(pattern string) ([]string, error) {
	return filepath.Glob(pattern)
}
