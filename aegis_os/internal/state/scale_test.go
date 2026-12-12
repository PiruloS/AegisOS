package state

import (
	"path/filepath"
	"testing"
)

func TestFreeScaleRangeAndRounding(t *testing.T) {
	cases := map[int]int{
		50: 80, 80: 80, 82: 80, 83: 85, 85: 85, 100: 100, 107: 105, 108: 110,
		115: 115, 128: 130, 130: 130, 200: 130,
	}
	for in, want := range cases {
		if got := normalizeScalePct(in); got != want {
			t.Errorf("normalizeScalePct(%d) = %d, want %d", in, got, want)
		}
	}
	for _, ok := range []int{80, 85, 90, 100, 115, 125, 130} {
		if !IsValidScalePct(ok) {
			t.Errorf("%d must be valid", ok)
		}
	}
	for _, bad := range []int{0, 70, 75, 81, 99, 135} {
		if IsValidScalePct(bad) {
			t.Errorf("%d must be refused", bad)
		}
	}
}

func TestFreeScaleSavedAndOldSavesKept(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "state.json")
	if st := SetUIPrefs(sp, "", nil, nil, nil, 125, ""); st.UIScalePct != 125 {
		t.Fatalf("125 not saved: %d", st.UIScalePct)
	}
	if Load(sp).UIScalePct != 125 {
		t.Fatal("125 lost on reload")
	}
	// A save from the old 3-step version must load unchanged.
	if st := SetUIPrefs(sp, "", nil, nil, nil, 85, ""); Load(sp).UIScalePct != 85 || st.UIScalePct != 85 {
		t.Fatal("old value 85 changed")
	}
}
