package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBumpBootCounterAndRestore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")

	st1, err := BumpBootCounter(path)
	if err != nil {
		t.Fatalf("first bump failed: %v", err)
	}
	if st1.Boots != 1 || st1.Restored {
		t.Fatalf("unexpected boot 1 state: %+v", st1)
	}

	st2, err := BumpBootCounter(path)
	if err != nil {
		t.Fatalf("second bump failed: %v", err)
	}
	if st2.Boots != 2 || !st2.Restored {
		t.Fatalf("unexpected boot 2 state: %+v", st2)
	}

	loaded := Load(path)
	if loaded.Boots != 2 || !loaded.Restored {
		t.Fatalf("reload mismatch: %+v", loaded)
	}
}

func TestLoadCorruptFallsBackToZero(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte("{corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := Load(path)
	if st.Boots != 0 || st.Restored {
		t.Fatalf("expected zero state, got %+v", st)
	}
}

func TestParseMeminfo(t *testing.T) {
	sample := "MemTotal:        2042000 kB\nMemFree:          500000 kB\nMemAvailable:    1536000 kB\n"
	tot, free := ParseMeminfo(sample)
	if tot != 1994 || free != 1500 {
		t.Fatalf("unexpected meminfo parse: total=%d free=%d", tot, free)
	}
}

func TestUIPrefsHiddenAppsAndWallpaper(t *testing.T) {
	dir := t.TempDir()
	sp := filepath.Join(dir, "state.json")

	st := Load(sp)
	if st.UITheme != "aegis" || !st.ShowQRHome || !st.ShowTopClock || !st.ShowAppTags || st.UIScalePct != 100 {
		t.Fatalf("unexpected defaults: %+v", st)
	}

	f := false
	st = SetUIPrefs(sp, "emerald", &f, nil, &f, 115, "1920x1080")
	if st.UITheme != "emerald" || st.ShowQRHome || !st.ShowTopClock || st.ShowAppTags || st.UIScalePct != 115 || st.Resolution != "1920x1080" {
		t.Fatalf("prefs mismatch: %+v", st)
	}

	hid, st := ToggleHiddenApp(sp, "browser")
	if !hid || len(st.HiddenApps) != 1 || st.HiddenApps[0] != "browser" {
		t.Fatalf("expected browser hidden: %v %+v", hid, st.HiddenApps)
	}
	hid2, st := ToggleHiddenApp(sp, "browser")
	if hid2 || len(st.HiddenApps) != 0 {
		t.Fatalf("expected browser unhidden: %v %+v", hid2, st.HiddenApps)
	}

	st = SetWallpaperPreset(sp, "streaming", "solid:black")
	if st.BgStreaming != "solid:black" {
		t.Fatalf("expected solid:black bg_streaming, got %q", st.BgStreaming)
	}

	if st.OSKMode != "auto" || st.SetupDone {
		t.Fatalf("unexpected default setup/osk: setup=%v osk=%q", st.SetupDone, st.OSKMode)
	}
	st = SetSetupDone(sp, true)
	st = SetOSKMode(sp, "always")
	st = SetCoreOverride(sp, "neogeo", "mslug.zip", "mame2003_plus_libretro.so")
	if !st.SetupDone || st.OSKMode != "always" || CoreOverrideFor(st, "neogeo", "mslug.zip") != "mame2003_plus_libretro.so" {
		t.Fatalf("expected setup/osk/core_override persisted: %+v", st)
	}
	st = SetCoreOverride(sp, "neogeo", "mslug.zip", "auto")
	if CoreOverrideFor(st, "neogeo", "mslug.zip") != "" {
		t.Fatalf("expected core_override cleared on auto: %+v", st.CoreOverrides)
	}
}
