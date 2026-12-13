package main

import (
	"path/filepath"
	"testing"

	"aegis/internal/apps"
	"aegis/internal/state"
)

// R5 M-1: a visible app passes; an invented id and a hidden app do not.
func TestLaunchTargetOK(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "state.json")
	cat := apps.Catalog(sp)
	if len(cat) == 0 {
		t.Fatal("empty catalog")
	}
	id := cat[0].ID
	if !launchTargetOK(id, sp) {
		t.Fatalf("visible app %q must pass", id)
	}
	if launchTargetOK("id-inventado", sp) {
		t.Fatal("an invented id must not pass")
	}
	if hidden, _ := state.ToggleHiddenApp(sp, id); !hidden {
		t.Fatal("test setup: the app should be hidden now")
	}
	if launchTargetOK(id, sp) {
		t.Fatalf("hidden app %q must not pass", id)
	}
}
