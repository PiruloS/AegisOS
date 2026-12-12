package arcade

import (
	"context"
	"os/exec"
	"time"
)

// Time limits for external commands (CUELLOS_DE_BOTELLA A3).
const (
	mountTimeout  = 20 * time.Second
	blkidTimeout  = 5 * time.Second
	umountTimeout = 10 * time.Second
	miscTimeout   = 10 * time.Second
	xrandrTimeout = 5 * time.Second
	sevenZTimeout = 10 * time.Minute
)

// runCmd runs name with args and kills it when timeout passes.
func runCmd(timeout time.Duration, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Run()
}

// outputCmd is runCmd that returns stdout.
func outputCmd(timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Output()
}
