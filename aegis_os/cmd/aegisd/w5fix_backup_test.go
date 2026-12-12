package main

import (
	"os"
	"path/filepath"
	"testing"

	"aegis/internal/state"
)

// W5 fix M-4: access.json goes into the USB backup and comes back with a restore.
func TestAccessInBackupRoundTrip(t *testing.T) {
	dir := t.TempDir()
	sp := filepath.Join(dir, "state.json")
	if err := os.WriteFile(sp, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, e := SetAccess(sp, ptrI(10), ptrB(true), ptrB(false)); e != "" {
		t.Fatal(e)
	}
	cfg := backupConfig(sp, nil)
	cfg.UndoDir = filepath.Join(dir, "undo")
	usb := t.TempDir()
	res, err := state.RunBackup(cfg, usb)
	if err != nil {
		t.Fatal(err)
	}
	if _, e := SetAccess(sp, ptrI(0), ptrB(false), ptrB(true)); e != "" {
		t.Fatal(e)
	}
	plan, err := state.PlanRestore(cfg, res.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.ApplyRestore(cfg, plan); err != nil {
		t.Fatal(err)
	}
	if a := LoadAccess(sp); a.SafePct != 10 || !a.HighContrast || a.ThickFocus {
		t.Fatalf("access.json not restored: %+v", a)
	}
}
