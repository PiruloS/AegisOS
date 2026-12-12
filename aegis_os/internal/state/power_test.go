package state

import (
	"path/filepath"
	"testing"
)

func TestScreenOffDefaultSetAndRefuse(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "state.json")
	if got := EffectiveScreenOffMin(Load(sp)); got != DefaultScreenOffMin {
		t.Fatalf("default should be %d, got %d", DefaultScreenOffMin, got)
	}
	if _, ok := SetScreenOffMin(sp, 7); ok {
		t.Fatal("7 minutes is not a choice")
	}
	st, ok := SetScreenOffMin(sp, 0)
	if !ok || EffectiveScreenOffMin(st) != 0 {
		t.Fatalf("0 (never) must be kept: %+v", st)
	}
	if EffectiveScreenOffMin(Load(sp)) != 0 {
		t.Fatal("0 must survive a reload (it is not the same as 'not set')")
	}
	if st, _ := SetScreenOffMin(sp, 30); EffectiveScreenOffMin(st) != 30 {
		t.Fatal("30 not saved")
	}
}

func TestSafeModeKeepsDataAndCanBeUndone(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "state.json")
	SetUIPrefs(sp, "emerald", nil, nil, nil, 115, "1920x1080")
	ToggleFavorite(sp, "nes", "a.nes")
	if SafeModeUsed(sp) {
		t.Fatal("no backup yet")
	}
	if err := ApplySafeMode(sp); err != nil {
		t.Fatal(err)
	}
	cur := Load(sp)
	if cur.UITheme != "aegis" || cur.UIScalePct != 100 || cur.Resolution != "" || cur.CustomTheme != nil {
		t.Fatalf("look not reset: %+v", cur)
	}
	if len(cur.Favorites) != 1 {
		t.Fatalf("favorites must be kept: %+v", cur.Favorites)
	}
	if !SafeModeUsed(sp) {
		t.Fatal("backup missing")
	}
	if err := RestoreFromSafeMode(sp); err != nil {
		t.Fatal(err)
	}
	cur = Load(sp)
	if cur.UITheme != "emerald" || cur.UIScalePct != 115 || cur.Resolution != "1920x1080" {
		t.Fatalf("look not restored: %+v", cur)
	}
	if SafeModeUsed(sp) {
		t.Fatal("backup should be gone")
	}
}

func TestPowerPrefsDefaultsAndChoices(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "state.json")
	if p := EffectivePower(Load(sp)); p.IdleOffMin != 0 || p.WOL || p.Profile != "" {
		t.Fatalf("defaults: %+v", p)
	}
	for _, c := range []struct {
		key string
		val any
	}{{"idle_off_min", 45}, {"idle_off_min", "60"}, {"idle_off_min", 1.5}, {"profile", "turbo"}, {"profile", 3}, {"wol", "true"}, {"nope", 1}} {
		if _, err := SetPower(sp, c.key, c.val); err == nil {
			t.Fatalf("%v must be refused", c)
		}
	}
	for _, c := range []struct {
		key string
		val any
	}{{"idle_off_min", 120}, {"idle_off_min", 30.0}, {"profile", "saver"}, {"wol", true}} {
		if _, err := SetPower(sp, c.key, c.val); err != nil {
			t.Fatalf("%v: %v", c, err)
		}
	}
	if p := EffectivePower(Load(sp)); p.IdleOffMin != 30 || p.Profile != "saver" || !p.WOL {
		t.Fatalf("saved: %+v", p)
	}
	if _, err := SetUIOverscan(sp, 11); err == nil {
		t.Fatal("overscan max 10")
	}
	if st, err := SetUIOverscan(sp, 10); err != nil || st.UIOverscan != 10 || EffectivePower(st).IdleOffMin != 30 {
		t.Fatalf("%v %+v", err, st)
	}
}
