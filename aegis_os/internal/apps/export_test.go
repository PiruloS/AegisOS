package apps

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aegis/internal/arcade"
	"aegis/internal/state"
)

func writeFile(t *testing.T, p, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func tinyPNG(t *testing.T, p string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for x := 0; x < 8; x++ {
		img.Set(x, x, color.RGBA{R: 200, A: 255})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readManifest(t *testing.T, zipPath string) BundleManifest {
	t.Helper()
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == "aegis_bundle.json" {
			rc, _ := f.Open()
			defer rc.Close()
			var m BundleManifest
			if err := json.NewDecoder(rc).Decode(&m); err != nil {
				t.Fatal(err)
			}
			return m
		}
	}
	t.Fatal("aegis_bundle.json missing")
	return BundleManifest{}
}

// sourceDevice builds a device with settings, apps, wallpaper, BIOS, ROMs and covers.
func sourceDevice(t *testing.T) (statePath string, repo *arcade.Repository) {
	t.Helper()
	tmp := t.TempDir()
	statePath = filepath.Join(tmp, "a", "state.json")
	repo = arcade.NewRepository(filepath.Join(tmp, "a", "arcade"), filepath.Join(tmp, "a", "cores"))

	state.SetUIPrefs(statePath, "amber", nil, nil, nil, 115, "")
	state.SetOSKMode(statePath, "off")
	state.SetCoreOverride(statePath, "snes", "Game.smc", "snes9x_libretro.so")
	state.SaveAppOrder(statePath, []string{"web_radio", "nat_tool"})
	state.AddCustomApp(statePath, state.CustomWebApp{ID: "web_radio", Name: "Radio", URL: "http://127.0.0.1:1/", ColorHex: "#22C55E"})
	tool := filepath.Join(localAppsDirFor(statePath), "tool.sh")
	writeFile(t, tool, "#!/bin/sh\necho hi\n")
	state.AddCustomApp(statePath, state.CustomWebApp{ID: "nat_tool", Name: "Tool", Kind: "native", ExecPath: tool, Tag: "App Nativa"})
	wp := filepath.Join(tmp, "a", "wallpapers", "bg_streaming.png")
	tinyPNG(t, wp)
	state.SetWallpapers(statePath, wp, "", false, false)

	writeFile(t, filepath.Join(repo.BiosDir(), "dc", "dc_boot.bin"), "boot")
	writeFile(t, filepath.Join(repo.BiosDir(), "pgm.zip"), "pgm-bios")
	writeFile(t, filepath.Join(repo.BiosDir(), "fbneo", "pgm.zip"), "pgm-bios")
	writeFile(t, filepath.Join(repo.RomsDir(), "nes", "Demo.nes"), "NESDATA")
	writeFile(t, filepath.Join(repo.RomsDir(), "nes", "neogeo.zip"), "replica")
	writeFile(t, filepath.Join(repo.CoversDir(), "nes", "Demo.png"), "PNG")
	return statePath, repo
}

func TestExportThenImportRoundTrip(t *testing.T) {
	st, repo := sourceDevice(t)
	old := ListSavedWiFi
	defer func() { ListSavedWiFi = old }()
	ListSavedWiFi = func() ([]BundleWiFi, error) {
		return []BundleWiFi{{SSID: "Casa", PSK: "clave-larga-1"}}, nil
	}

	out := filepath.Join(t.TempDir(), "out")
	rep, file, err := ExportBundleToPath(out, ExportOptions{StatePath: st, Repo: repo, Name: "Mi TV", BIOS: true, ROMs: true, Covers: true, WiFiMode: WiFiNames})
	if err != nil || rep.Apps != 2 {
		t.Fatalf("export: %+v %v", rep, err)
	}
	if !strings.HasPrefix(filepath.Base(file), "aegis_bundle_") || strings.HasSuffix(file, ".part") {
		t.Fatalf("unexpected file name %q", file)
	}
	if _, err := os.Stat(file + ".part"); err == nil {
		t.Fatalf("temporary file left behind")
	}

	man := readManifest(t, file)
	if man.Version != BundleVersion || man.Name != "Mi TV" || len(man.Apps) != 2 {
		t.Fatalf("manifest header: %+v", man)
	}
	paths := map[string]bool{}
	for _, f := range man.Files {
		paths[f.Path] = true
		if len(f.SHA256) != 64 || f.Size == 0 {
			t.Errorf("file entry without checksum: %+v", f)
		}
	}
	for _, want := range []string{"bios/dc/dc_boot.bin", "bios/pgm.zip", "roms/nes/Demo.nes", "covers/nes/Demo.png", "apps/tool.sh", "wallpapers/streaming.png"} {
		if !paths[want] {
			t.Errorf("%s missing from the bundle (files: %v)", want, paths)
		}
	}
	if paths["bios/fbneo/pgm.zip"] || paths["roms/nes/neogeo.zip"] {
		t.Errorf("copies the importer recreates must not be exported")
	}
	if len(man.Config.WiFi) != 1 || man.Config.WiFi[0].PSK != "" || !man.Config.WiFi[0].Secured {
		t.Errorf("names-only export must drop the password: %+v", man.Config.WiFi)
	}

	// Import into a brand new device.
	tmpB := t.TempDir()
	stB := filepath.Join(tmpB, "state.json")
	repoB := arcade.NewRepository(filepath.Join(tmpB, "arcade"), filepath.Join(tmpB, "cores"))
	imp, err := ImportBundle(file, stB, repoB, false)
	if err != nil || imp.Failed != 0 {
		t.Fatalf("import: %+v %v", imp, err)
	}
	cur := state.Load(stB)
	if cur.UITheme != "amber" || cur.UIScalePct != 115 || cur.OSKMode != "off" {
		t.Errorf("settings not carried over: %+v", cur)
	}
	if cur.CoreOverrides["snes:game.smc"] != "snes9x_libretro.so" {
		t.Errorf("core override lost: %v", cur.CoreOverrides)
	}
	if len(cur.CustomApps) != 2 || imp.AppsAdded != 2 {
		t.Errorf("apps not carried over: %+v", cur.CustomApps)
	}
	for _, c := range cur.CustomApps {
		if c.Kind == "native" && !strings.HasPrefix(c.ExecPath, localAppsDirFor(stB)) {
			t.Errorf("native app must live in the new device's local_apps: %s", c.ExecPath)
		}
	}
	if cur.BgStreaming == "" {
		t.Errorf("wallpaper not carried over")
	} else if _, err := os.Stat(cur.BgStreaming); err != nil {
		t.Errorf("wallpaper file missing: %v", err)
	}
	for _, p := range []string{
		filepath.Join(repoB.BiosDir(), "dc", "dc_boot.bin"),
		filepath.Join(repoB.BiosDir(), "pgm.zip"),
		filepath.Join(repoB.RomsDir(), "nes", "Demo.nes"),
		filepath.Join(repoB.CoversDir(), "nes", "Demo.png"),
	} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("not imported: %s", p)
		}
	}
	if imp.CoversCopied != 1 || imp.WallpapersSet != 1 {
		t.Errorf("report counts: %+v", imp)
	}
	// The password was left out, so the network is reported instead of joined.
	if len(imp.ConfigIgnored) != 1 || !strings.Contains(imp.ConfigIgnored[0], "Casa") {
		t.Errorf("expected a note about Casa: %v", imp.ConfigIgnored)
	}
}

func TestImportRefusesDamagedBundleBeforeChangingAnything(t *testing.T) {
	st, repo := sourceDevice(t)
	file := filepath.Join(t.TempDir(), "b.zip")
	if _, _, err := ExportBundleToPath(file, ExportOptions{StatePath: st, Repo: repo, BIOS: true, ROMs: true}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "unzipped")
	if err := arcade.ExtractZip(file, dir); err != nil {
		t.Fatal(err)
	}
	// Same size, different bytes: only the checksum can notice.
	writeFile(t, filepath.Join(dir, "roms", "nes", "Demo.nes"), "NESDATX")

	tmpB := t.TempDir()
	stB := filepath.Join(tmpB, "state.json")
	repoB := arcade.NewRepository(filepath.Join(tmpB, "arcade"), filepath.Join(tmpB, "cores"))
	rep, err := ImportBundle(dir, stB, repoB, false)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Failed != 1 || !strings.Contains(strings.Join(rep.Errors, " "), "Demo.nes") || !rep.ConfigSkipped {
		t.Fatalf("expected the damaged ROM to be reported and everything refused: %+v", rep)
	}
	if _, err := os.Stat(filepath.Join(repoB.BiosDir(), "dc", "dc_boot.bin")); err == nil {
		t.Errorf("nothing may be imported from a damaged bundle")
	}
	if state.Load(stB).UITheme == "amber" || len(state.Load(stB).CustomApps) != 0 {
		t.Errorf("settings and apps must stay untouched")
	}
}

func TestExportWiFiModesAndFlags(t *testing.T) {
	st, repo := sourceDevice(t)
	old := ListSavedWiFi
	defer func() { ListSavedWiFi = old }()
	ListSavedWiFi = func() ([]BundleWiFi, error) {
		return []BundleWiFi{{SSID: "Casa", PSK: "clave-larga-1"}, {SSID: "Cafe"}}, nil
	}
	wifiOf := func(mode string) []BundleWiFi {
		var buf bytes.Buffer
		if _, err := ExportBundle(&buf, ExportOptions{StatePath: st, Repo: repo, WiFiMode: mode}); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(t.TempDir(), "x.zip")
		_ = os.WriteFile(p, buf.Bytes(), 0o644)
		return readManifest(t, p).Config.WiFi
	}
	if got := wifiOf(WiFiNone); len(got) != 0 {
		t.Errorf("default must export no networks: %+v", got)
	}
	if got := wifiOf(WiFiFull); len(got) != 2 || got[0].PSK != "clave-larga-1" {
		t.Errorf("full mode keeps passwords: %+v", got)
	}

	if o := ParseExportFlags("wifi_full,bios", ExportOptions{}, false); o.WiFiMode != WiFiNames || !o.BIOS {
		t.Errorf("an untrusted channel must never get passwords: %+v", o)
	}
	if o := ParseExportFlags("wifi_full", ExportOptions{}, true); o.WiFiMode != WiFiFull {
		t.Errorf("the local channel may ask for passwords: %+v", o)
	}
}

func TestParseWPAConf(t *testing.T) {
	conf := `ctrl_interface=/var/run/wpa_supplicant
update_config=1
network={
	ssid="Casa"
	psk="clave-larga-1"
}
network={
	ssid="Cafe"
	key_mgmt=NONE
}
network={
	ssid="Oficina"
	psk=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
}
`
	got := parseWPAConf(conf)
	if len(got) != 3 {
		t.Fatalf("expected 3 networks: %+v", got)
	}
	if got[0].SSID != "Casa" || got[0].PSK != "clave-larga-1" || !got[0].Secured {
		t.Errorf("Casa: %+v", got[0])
	}
	if got[1].SSID != "Cafe" || got[1].PSK != "" || got[1].Secured {
		t.Errorf("an open network is not secured: %+v", got[1])
	}
	if got[2].SSID != "Oficina" || got[2].PSK != "" || !got[2].Secured {
		t.Errorf("a hex key cannot be exported as a passphrase: %+v", got[2])
	}
}
