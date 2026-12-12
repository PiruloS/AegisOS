package arcade

import (
	"os/exec"
	"testing"
)

func TestClearFailedLaunchDropsSession(t *testing.T) {
	prev := &exec.Cmd{}
	l := &Launcher{activeCmd: prev, detached: prev, activeTitle: "Old", activeRom: "old.zip"}
	l.mu.Lock()
	restore := l.clearFailedLaunchLocked(prev)
	l.mu.Unlock()
	if restore {
		t.Fatal("no scaled display, nothing to restore")
	}
	if l.activeCmd != nil || l.detached != nil || l.activeTitle != "" || l.activeRom != "" {
		t.Fatal("session not cleared")
	}
	l.scaledDisplay = true
	l.mu.Lock()
	restore = l.clearFailedLaunchLocked(nil)
	l.mu.Unlock()
	if !restore || l.scaledDisplay {
		t.Fatal("scaled display not flagged for restore")
	}
}
