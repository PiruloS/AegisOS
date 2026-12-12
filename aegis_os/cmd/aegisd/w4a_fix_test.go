package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aegis/internal/state"
)

// M-2: the icons of apps live in the data folder, which is not the state folder on a real device.
func TestBackupSavesIconsFromTheDataFolderAndTheStateFolder(t *testing.T) {
	tmp := t.TempDir()
	stateDir, dataDir := filepath.Join(tmp, "state"), filepath.Join(tmp, "data")
	t.Setenv("AEGIS_STATE_DIR", stateDir)
	t.Setenv("AEGIS_DATA_DIR", dataDir)
	cfg := backupConfig(state.StatePath(), nil)
	dirs := map[string]string{}
	for _, r := range cfg.Roots {
		dirs[r.Name] = r.Dir
	}
	if dirs["icons"] != filepath.Join(dataDir, "app_icons") {
		t.Fatalf("icons root: %v", dirs)
	}
	if dirs["icons_state"] != filepath.Join(stateDir, "app_icons") {
		t.Fatalf("old icons root missing: %v", dirs)
	}
	// Same folder for both: only one root.
	t.Setenv("AEGIS_DATA_DIR", stateDir)
	for _, r := range backupConfig(state.StatePath(), nil).Roots {
		if r.Name == "icons_state" {
			t.Fatal("no second icons root when the folders are the same")
		}
	}
}

// G-1: a marker that cannot be removed gives a clear error, not a silent success.
func TestSafeModeClearFailureSaysSo(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "aegis_safe_mode")
	t.Setenv("AEGIS_SAFE_MODE_FILE", marker)
	if err := os.MkdirAll(filepath.Join(marker, "x"), 0o755); err != nil { // a non-empty folder cannot be removed
		t.Fatal(err)
	}
	_, r := rawCall(`{"cmd":"safe_mode_clear","dry_run":true}`, filepath.Join(dir, "state.json"), nil)
	if r.OK || !strings.HasPrefix(r.Error, "safe_mode_not_cleared") {
		t.Fatalf("want a clear error: %+v", r)
	}
}

// Pad settings saved before wave 3 (ConfigRoot/aegis_pads.json) move to the new place; an existing new file wins.
func TestMigratePads(t *testing.T) {
	dir := t.TempDir()
	oldP, newP := filepath.Join(dir, "aegis_pads.json"), filepath.Join(dir, "state", "pads.json")
	if err := os.WriteFile(oldP, []byte(`{"swap_ab":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	migratePads(oldP, newP)
	if b, _ := os.ReadFile(newP); string(b) != `{"swap_ab":true}` {
		t.Fatalf("not migrated: %q", b)
	}
	if _, err := os.Stat(oldP); err == nil {
		t.Fatal("the old file should be set aside")
	}
	_ = os.WriteFile(oldP, []byte(`{"swap_ab":false}`), 0o644)
	migratePads(oldP, newP)
	if b, _ := os.ReadFile(newP); string(b) != `{"swap_ab":true}` {
		t.Fatalf("the new file must win: %q", b)
	}
}
