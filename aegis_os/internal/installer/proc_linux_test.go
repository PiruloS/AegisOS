//go:build linux

package installer

import (
	"os/exec"
	"strings"
	"testing"
	"time"
)

// M-3: the shell leaves "sleep 30" running in the background and waits for it. The deadline must still cut it.
func TestRunWithTimeoutKillsProcessGroup(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no hay sh")
	}
	t0 := time.Now()
	_, err := runWithTimeout(500*time.Millisecond, "sh", "-c", "sleep 30 & wait")
	if err == nil || !strings.HasPrefix(err.Error(), "timeout:") {
		t.Fatalf("se esperaba timeout, vino %v", err)
	}
	if d := time.Since(t0); d > 8*time.Second {
		t.Fatalf("el plazo no corto el grupo: %s", d)
	}
}
