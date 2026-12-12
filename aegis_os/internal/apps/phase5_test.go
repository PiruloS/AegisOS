package apps

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aegis/internal/arcade"
	"aegis/internal/state"
)

func parseCfg(t *testing.T, raw string) *BundleConfig {
	t.Helper()
	var c BundleConfig
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatal(err)
	}
	return &c
}

func TestValidateBundleConfigRefusesBadValuesWithoutChangingThem(t *testing.T) {
	bad := parseCfg(t, `{
		"ui_theme":"neon","ui_scale_pct":70,"osk_mode":"sometimes","cursor_mode":"big","cursor_speed":99,
		"app_order":["web_ok","bad id!","web_ok","x/y"],
		"core_overrides":{
			"snes:Game.smc":"snes9x_libretro.so",
			"nes:a.nes":"../../tmp/evil_libretro.so",
			"nosuchconsole:a.bin":"snes9x_libretro.so",
			"snes:../x.smc":"snes9x_libretro.so",
			"snes:b.smc":"notacore.so",
			"gba:c.gba":"auto"
		},
		"wifi":[{"ssid":"Casa","psk":"clave-larga-1"},{"ssid":"","psk":"abcdefgh"},{"ssid":"Corta","psk":"123"},{"ssid":"Abierta"}]
	}`)
	got, notes := validateBundleConfig(bad)
	if got.UITheme != "" || got.UIScalePct != 0 || got.OSKMode != "" || got.CursorMode != "" || got.CursorSpeed != 0 {
		t.Errorf("invalid scalar settings must be dropped, not corrected: %+v", got)
	}
	if len(got.AppOrder) != 1 || got.AppOrder[0] != "web_ok" {
		t.Errorf("app order should keep only the valid, unique id: %v", got.AppOrder)
	}
	if len(got.CoreOverrides) != 2 || got.CoreOverrides["snes:game.smc"] != "snes9x_libretro.so" || got.CoreOverrides["gba:c.gba"] != "auto" {
		t.Errorf("only the 2 valid core overrides must remain: %v", got.CoreOverrides)
	}
	if len(got.WiFi) != 2 || got.WiFi[0].SSID != "Casa" || got.WiFi[1].SSID != "Abierta" {
		t.Errorf("only the valid networks must remain: %+v", got.WiFi)
	}
	// 5 scalar notes + 2 app order + 4 core overrides + 2 wifi.
	if len(notes) != 13 {
		t.Errorf("expected 13 notes explaining what was dropped, got %d: %v", len(notes), notes)
	}
}

func TestValidateBundleConfigKeepsGoodValues(t *testing.T) {
	good := parseCfg(t, `{"ui_theme":"Amber","ui_scale_pct":115,"osk_mode":"off","cursor_mode":"hidden","cursor_speed":5,
		"switch_hdmi_720p":true,"unlimited_retro_fps":false,"app_order":["a","b"]}`)
	got, notes := validateBundleConfig(good)
	if len(notes) != 0 || got.UITheme != "amber" || got.UIScalePct != 115 || got.OSKMode != "off" ||
		got.CursorMode != "hidden" || got.CursorSpeed != 5 || got.SwitchHDMI720p == nil || !*got.SwitchHDMI720p ||
		got.UnlimitedRetroFPS == nil || *got.UnlimitedRetroFPS || len(got.AppOrder) != 2 {
		t.Fatalf("good settings must pass untouched: %+v notes=%v", got, notes)
	}
}

func writeCfgBundle(t *testing.T, dir, manifest string) {
	t.Helper()
	_ = os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "aegis_bundle.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestConfigIsSkippedWhenAnotherPartFailsAndAppliedOtherwise(t *testing.T) {
	tmp := t.TempDir()
	repo := arcade.NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	st := filepath.Join(tmp, "state.json")

	// "http://" has no host, so the web app fails offline; the theme must then stay as it was.
	failing := filepath.Join(tmp, "fail")
	writeCfgBundle(t, failing, `{"name":"F","apps":[{"name":"Malo","kind":"webapp","url":"http://"}],"config":{"ui_theme":"amber"}}`)
	rep, err := ImportBundle(failing, st, repo, false)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Failed != 1 || !rep.ConfigSkipped || rep.ConfigSaved || len(rep.Warnings) == 0 {
		t.Fatalf("settings must be skipped after a failure: %+v", rep)
	}
	if got := state.Load(st).UITheme; got == "amber" {
		t.Fatalf("theme changed although the import failed")
	}
	if _, serr := os.Stat(backupPath(st)); serr == nil {
		t.Fatalf("no backup is needed when nothing was applied")
	}

	ok := filepath.Join(tmp, "ok")
	writeCfgBundle(t, ok, `{"name":"G","config":{"ui_theme":"amber","ui_scale_pct":70,"cursor_speed":4}}`)
	rep, err = ImportBundle(ok, st, repo, false)
	if err != nil || rep.Failed != 0 || !rep.ConfigSaved || len(rep.ConfigIgnored) != 1 {
		t.Fatalf("good bundle: %+v err=%v", rep, err)
	}
	cur := state.Load(st)
	if cur.UITheme != "amber" || cur.CursorSpeed != 4 || cur.UIScalePct != 100 {
		t.Fatalf("valid settings applied, invalid scale untouched: %+v", cur)
	}
}

func TestUndoBundleConfigRestoresOnlyTheSettings(t *testing.T) {
	tmp := t.TempDir()
	repo := arcade.NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	st := filepath.Join(tmp, "state.json")
	state.SetUIPrefs(st, "emerald", nil, nil, nil, 100, "")
	state.SetOSKMode(st, "always")
	if err := UndoBundleConfig(st); err == nil || err.Error() != "no_backup" {
		t.Fatalf("undo without an import must say no_backup, got %v", err)
	}

	dir := filepath.Join(tmp, "b")
	writeCfgBundle(t, dir, `{"name":"B","config":{"ui_theme":"mono","osk_mode":"off","app_order":["x","y"]}}`)
	if _, err := ImportBundle(dir, st, repo, false); err != nil {
		t.Fatal(err)
	}
	// A favorite chosen after the import must survive the undo.
	state.ToggleFavorite(st, "nes", "a.nes")
	if err := UndoBundleConfig(st); err != nil {
		t.Fatal(err)
	}
	cur := state.Load(st)
	if cur.UITheme != "emerald" || cur.OSKMode != "always" || len(cur.AppOrder) != 0 {
		t.Fatalf("settings not restored: %+v", cur)
	}
	if len(cur.Favorites) != 1 {
		t.Fatalf("data changed after the import must be kept: %+v", cur.Favorites)
	}
	if _, err := os.Stat(backupPath(st)); err == nil {
		t.Fatalf("the backup should be gone after an undo")
	}
}

func TestWiFiIsAppliedAfterSettingsAndOnlyWarnsOnFailure(t *testing.T) {
	tmp := t.TempDir()
	repo := arcade.NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	st := filepath.Join(tmp, "state.json")
	old := ApplyWiFi
	defer func() { ApplyWiFi = old }()

	var joined []string
	ApplyWiFi = func(ssid, psk string) error {
		joined = append(joined, ssid+"/"+psk)
		if ssid == "Lejos" {
			return errors.New("fuera de alcance")
		}
		return nil
	}
	dir := filepath.Join(tmp, "w")
	writeCfgBundle(t, dir, `{"name":"W","config":{"ui_theme":"mono","wifi":[{"ssid":"Casa","psk":"clave-larga-1"},{"ssid":"Lejos"},{"ssid":"Mal","psk":"1"}]}}`)
	rep, err := ImportBundle(dir, st, repo, false)
	if err != nil || rep.Failed != 0 || !rep.ConfigSaved {
		t.Fatalf("a Wi-Fi that cannot connect must not fail the import: %+v err=%v", rep, err)
	}
	if len(joined) != 2 || joined[0] != "Casa/clave-larga-1" || joined[1] != "Lejos/" {
		t.Fatalf("only the 2 valid networks are tried, in order: %v", joined)
	}
	if len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], "Lejos") || len(rep.ConfigIgnored) != 1 {
		t.Fatalf("expected a warning for Lejos and a note for Mal: %+v", rep)
	}
	if state.Load(st).UITheme != "mono" {
		t.Fatalf("theme should be applied even if a network failed")
	}

	ApplyWiFi = nil
	rep, _ = ImportBundle(dir, st, repo, false)
	if len(rep.Warnings) == 0 || rep.Failed != 0 {
		t.Fatalf("without Wi-Fi support the entries are reported, not failed: %+v", rep)
	}
}

func TestPendingShowsOnlyValidSettingsAndWhatWillBeIgnored(t *testing.T) {
	resetPending()
	tmp := t.TempDir()
	repo := arcade.NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	usb := filepath.Join(tmp, "usb")
	writeCfgBundle(t, filepath.Join(usb, "AegisBundle"),
		`{"name":"P","config":{"ui_theme":"mono","ui_scale_pct":70,"wifi":[{"ssid":"Casa","psk":"clave-larga-1"}]}}`)
	_ = AutoImportUSBBundles([]string{usb}, filepath.Join(tmp, "state.json"), repo)
	pend := ListPending()
	if len(pend) != 1 {
		t.Fatalf("expected 1 pending, got %+v", pend)
	}
	keys := strings.Join(pend[0].ConfigKeys, ",")
	if !strings.Contains(keys, "tema") || !strings.Contains(keys, "Wi-Fi Casa") || strings.Contains(keys, "tamano") {
		t.Fatalf("the confirmation screen must list only what will apply: %v", pend[0].ConfigKeys)
	}
	if len(pend[0].ConfigIgnored) != 1 {
		t.Fatalf("the invalid scale must be listed as ignored: %v", pend[0].ConfigIgnored)
	}
}

func TestCustomThemeImportedValidatedAndUndone(t *testing.T) {
	tmp := t.TempDir()
	repo := arcade.NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	st := filepath.Join(tmp, "state.json")
	state.SetUIPrefs(st, "emerald", nil, nil, nil, 100, "")

	bad := filepath.Join(tmp, "bad")
	writeCfgBundle(t, bad, `{"name":"B","config":{"custom_theme":{"name":"x","primary":"rojo"}}}`)
	if _, err := ImportBundle(bad, st, repo, false); err != nil {
		t.Fatal(err)
	}
	if cur := state.Load(st); cur.CustomTheme != nil || cur.UITheme != "emerald" {
		t.Fatalf("a bad color must refuse the whole theme: %+v", cur)
	}

	good := filepath.Join(tmp, "good")
	writeCfgBundle(t, good, `{"name":"G","config":{"custom_theme":{"name":"Neon","primary":"#FF00AA","bg_top":"#0a0a14ff"}}}`)
	if _, err := ImportBundle(good, st, repo, false); err != nil {
		t.Fatal(err)
	}
	cur := state.Load(st)
	if cur.UITheme != "custom" || cur.CustomTheme == nil || cur.CustomTheme.Primary != "#ff00aa" || cur.CustomTheme.Name != "Neon" {
		t.Fatalf("custom theme not applied: %+v", cur)
	}
	if err := UndoBundleConfig(st); err != nil {
		t.Fatal(err)
	}
	if cur := state.Load(st); cur.UITheme != "emerald" || cur.CustomTheme != nil {
		t.Fatalf("undo must bring back the old theme: %+v", cur)
	}
}

func TestValidateThemeColorsLimits(t *testing.T) {
	if _, err := state.ValidateThemeColors(&state.ThemeColors{Name: strings.Repeat("a", 40), Primary: "#112233"}); err == nil {
		t.Fatal("a long name must be refused")
	}
	if _, err := state.ValidateThemeColors(&state.ThemeColors{Name: "vacio"}); err == nil {
		t.Fatal("a theme without colors must be refused")
	}
	if _, err := state.ValidateThemeColors(&state.ThemeColors{Primary: "#12345"}); err == nil {
		t.Fatal("a short hex must be refused")
	}
}
