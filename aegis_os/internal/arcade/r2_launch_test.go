package arcade

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDroppedMidGame(t *testing.T) {
	if !droppedMidGame(5*time.Minute, false, true) {
		t.Fatal("a crash after 5 minutes must be reported")
	}
	if droppedMidGame(5*time.Minute, true, true) || droppedMidGame(5*time.Minute, false, false) || droppedMidGame(time.Second, false, true) {
		t.Fatal("stopped, clean exit and early exit are not mid-game drops")
	}
}

func TestCleanOrphanParts(t *testing.T) {
	repo, _ := buildLib(t, 6)
	d := filepath.Join(repo.RomsDir(), "snes")
	_ = os.MkdirAll(d, 0o755)
	old, fresh := filepath.Join(d, "old.sfc.part"), filepath.Join(d, "new.sfc.part")
	_ = os.WriteFile(old, []byte("x"), 0o644)
	_ = os.WriteFile(fresh, []byte("x"), 0o644)
	past := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(old, past, past)
	if n := repo.CleanOrphanParts(time.Hour); n != 1 {
		t.Fatalf("removed %d, want 1", n)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("a fresh .part may be an upload in progress")
	}
}
