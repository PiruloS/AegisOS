package main

import (
	"archive/zip"
	"encoding/json"
	"strings"
	"path/filepath"
	"testing"

	"aegis/internal/apps"
	"aegis/internal/arcade"
	"aegis/internal/hardware"
	"aegis/internal/installer"
	"aegis/internal/remote"
	"aegis/internal/state"
)

func TestWave2SocketCommands(t *testing.T) {
	dir := t.TempDir()
	repo := arcade.NewRepository(filepath.Join(dir, "arcade"), filepath.Join(dir, "cores"))
	launcher := arcade.NewLauncher(repo, nil)
	appLauncher := apps.NewLauncher(dir)
	sp := filepath.Join(dir, "state.json")
	rSrv, err := remote.NewServer(remote.Config{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	hw, inst := hardware.NewService(dir), installer.NewService()
	call := func(line string) StatusResponse {
		var r StatusResponse
		if err := json.Unmarshal(handleLine(line, sp, rSrv, true, repo, launcher, appLauncher, hw, inst), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}

	if r := call(`{"cmd":"set_screen_off","delta":7}`); r.OK {
		t.Fatal("7 minutes must be refused")
	}
	if r := call(`{"cmd":"set_screen_off","delta":0}`); !r.OK || state.EffectiveScreenOffMin(state.Load(sp)) != 0 {
		t.Fatalf("0 (never) not saved: %+v", r)
	}
	if r := call(`{"cmd":"set_screen_off","delta":30}`); !r.OK || state.EffectiveScreenOffMin(state.Load(sp)) != 30 {
		t.Fatalf("30 not saved: %+v", r)
	}

	if r := call(`{"cmd":"set_lang","action":"fr"}`); r.OK {
		t.Fatal("unknown language must be refused")
	}
	if state.EffectiveLang(state.Load(sp)) != "es" {
		t.Fatal("default language is Spanish")
	}
	if r := call(`{"cmd":"set_lang","action":"EN"}`); !r.OK || state.EffectiveLang(state.Load(sp)) != "en" {
		t.Fatalf("english not saved: %+v", r)
	}
	if r := call(`{"cmd":"set_pad_map","action":"accept","delta":1}`); !r.OK || state.EffectivePadMap(state.Load(sp))["back"] != 0 {
		t.Fatalf("pad map not saved with swap: %+v", r)
	}
	if r := call(`{"cmd":"set_pad_map","action":"nope","delta":1}`); r.OK {
		t.Fatal("unknown action must be refused")
	}
	if r := call(`{"cmd":"set_pad_map","action":"reset"}`); !r.OK || state.Load(sp).PadMap != nil {
		t.Fatalf("reset failed: %+v", r)
	}

	out := filepath.Join(dir, "usb", "diag.zip")
	r := call(`{"cmd":"diag_export","path":` + mustJSON(out) + `}`)
	if !r.OK || r.ExportFile != out {
		t.Fatalf("diag_export failed: %+v", r)
	}
	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	found := false
	for _, f := range zr.File {
		if f.Name == "files/state.json" {
			found = true
		}
	}
	if !found {
		t.Fatal("the diagnostic must contain the settings file")
	}
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestArcadeSnapshotPublishesBothNeedsGPUFormats(t *testing.T) {
	snap := ArcadeSnapshot{NeedsGPUSystems: []string{"n64"}, Systems: []arcade.SystemFlag{{Key: "n64", NeedsGPU: true}, {Key: "snes"}}}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"needs_gpu_systems":["n64"]`, `"systems":[{"key":"n64","needs_gpu":true},{"key":"snes","needs_gpu":false}]`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("missing %s in %s", want, raw)
		}
	}
}
