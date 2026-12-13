package state

import (
	"os"
	"path/filepath"
	"testing"
)

// R3 (B-3): state.json missing but .bak present -> Load returns the saved copy, and a save leaves no .bak.tmp behind.
func TestLoadFallsBackToBakWhenStateMissing(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	st := Load(p)
	st.UIScalePct = 130
	if err := SaveAtomic(st, p); err != nil {
		t.Fatal(err)
	}
	st.UIScalePct = 120
	if err := SaveAtomic(st, p); err != nil { // second save writes .bak (= the 130 copy)
		t.Fatal(err)
	}
	if _, err := os.Stat(p + ".bak.tmp"); err == nil {
		t.Fatal(".bak.tmp left behind")
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if got := Load(p).UIScalePct; got != 130 {
		t.Fatalf("scale from .bak = %d, want 130", got)
	}
}
