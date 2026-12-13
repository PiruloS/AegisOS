package state

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestSaveKeepsBakAndLoadFallsBack(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	a := defaultState()
	a.Boots = 3
	if err := SaveAtomic(a, p); err != nil {
		t.Fatal(err)
	}
	b := a
	b.Boots = 4
	if err := SaveAtomic(b, p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p + ".bak"); err != nil {
		t.Fatalf("no .bak: %v", err)
	}
	if err := os.WriteFile(p, []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := Load(p).Boots; got != 3 {
		t.Fatalf("Boots from .bak = %d, want 3", got)
	}
}

func TestSaveErrorIsReported(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")
	_ = os.WriteFile(blocker, []byte("x"), 0o644)
	if err := SaveAtomic(defaultState(), filepath.Join(blocker, "state.json")); err == nil {
		t.Fatal("expected error")
	}
	if LastSaveError() == nil {
		t.Fatal("LastSaveError empty after failure")
	}
	if err := SaveAtomic(defaultState(), filepath.Join(dir, "ok.json")); err != nil || LastSaveError() != nil {
		t.Fatalf("good save should clear the error: %v / %v", err, LastSaveError())
	}
}

// Many setters at once must not lose each other's change.
func TestSettersDoNotLoseUpdates(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	_ = SaveAtomic(defaultState(), p)
	var wg sync.WaitGroup
	files := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	for _, f := range files {
		wg.Add(1)
		go func(f string) { defer wg.Done(); ToggleFavorite(p, "snes", f) }(f)
	}
	wg.Wait()
	if n := len(Load(p).Favorites); n != len(files) {
		t.Fatalf("favorites = %d, want %d", n, len(files))
	}
}
