package state

import (
	"path/filepath"
	"testing"
)

func TestPadMapDefaultsSwapAndReset(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "state.json")
	if got := EffectivePadMap(Load(sp)); got["accept"] != 0 || got["back"] != 1 || got["mode"] != 3 || got["menu"] != 6 {
		t.Fatalf("bad defaults: %v", got)
	}
	if _, err := SetPadMapButton(sp, "fly", 2); err == nil {
		t.Fatal("unknown action must be refused")
	}
	if _, err := SetPadMapButton(sp, "accept", 99); err == nil {
		t.Fatal("button out of range must be refused")
	}
	if _, err := SetPadMapButton(sp, "accept", -1); err == nil {
		t.Fatal("negative button must be refused")
	}
	// Nintendo style: A and B swapped. "accept" takes 1, so "back" must get 0 (no button does two jobs).
	st, err := SetPadMapButton(sp, "accept", 1)
	if err != nil {
		t.Fatal(err)
	}
	m := EffectivePadMap(st)
	if m["accept"] != 1 || m["back"] != 0 {
		t.Fatalf("swap failed: %v", m)
	}
	seen := map[int]string{}
	for k, v := range m {
		if o, dup := seen[v]; dup {
			t.Fatalf("button %d used by %s and %s", v, o, k)
		}
		seen[v] = k
	}
	if m2 := EffectivePadMap(Load(sp)); m2["accept"] != 1 || m2["back"] != 0 {
		t.Fatalf("not saved: %v", m2)
	}
	if got := EffectivePadMap(ResetPadMap(sp)); got["accept"] != 0 || got["back"] != 1 {
		t.Fatalf("reset failed: %v", got)
	}
}
