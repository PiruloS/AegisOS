package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"aegis/internal/apps"
	"aegis/internal/arcade"
	"aegis/internal/hardware"
	"aegis/internal/installer"
	"aegis/internal/remote"
	"aegis/internal/state"
)

func TestHandleLineStatusAndRemote(t *testing.T) {
	dir := t.TempDir()
	arcDir := filepath.Join(dir, "arcade")
	repo := arcade.NewRepository(arcDir, filepath.Join(dir, "cores"))
	launcher := arcade.NewLauncher(repo, nil)
	appLauncher := apps.NewLauncher(dir)
	sp := filepath.Join(dir, "state.json")
	if _, err := state.BumpBootCounter(sp); err != nil {
		t.Fatal(err)
	}
	rSrv, err := remote.NewServer(remote.Config{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}

	hwSvc := hardware.NewService(dir)
	instSvc := installer.NewService()

	out := handleLine(`{"cmd":"ping"}`, sp, rSrv, true, repo, launcher, appLauncher, hwSvc, instSvc)
	var resp StatusResponse
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || !resp.UInputOK || resp.Phase != 7 {
		t.Fatalf("unexpected ping resp: %+v", resp)
	}

	out = handleLine(`{"cmd":"status"}`, sp, rSrv, true, repo, launcher, appLauncher, hwSvc, instSvc)
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || resp.State.Boots != 1 || len(resp.Remote.PIN) != 4 || resp.Arcade == nil || len(resp.Apps) < 3 || resp.Remote.QRSize < 21 || resp.Hardware == nil {
		t.Fatalf("unexpected status resp: %+v", resp)
	}

	out = handleLine(`{"cmd":"set_hdmi_720p","enabled":true}`, sp, rSrv, true, repo, launcher, appLauncher, hwSvc, instSvc)
	if err := json.Unmarshal(out, &resp); err != nil || !resp.State.SwitchHDMI720p {
		t.Fatalf("expected hdmi 720p persisted: %+v", resp)
	}

	out = handleLine(`{"cmd":"set_limit_retro_fps","enabled":false}`, sp, rSrv, true, repo, launcher, appLauncher, hwSvc, instSvc)
	if err := json.Unmarshal(out, &resp); err != nil || !resp.State.UnlimitedRetroFPS {
		t.Fatalf("expected unlimited_retro_fps=true when limit disabled: %+v", resp)
	}
	out = handleLine(`{"cmd":"set_limit_retro_fps","enabled":true}`, sp, rSrv, true, repo, launcher, appLauncher, hwSvc, instSvc)
	if err := json.Unmarshal(out, &resp); err != nil || resp.State.UnlimitedRetroFPS {
		t.Fatalf("expected unlimited_retro_fps=false when limit enabled: %+v", resp)
	}

	out = handleLine(`{"cmd":"hw_status"}`, sp, rSrv, true, repo, launcher, appLauncher, hwSvc, instSvc)
	if err := json.Unmarshal(out, &resp); err != nil || !resp.OK || resp.Hardware == nil {
		t.Fatalf("expected hw_status resp: %+v", resp)
	}

	out = handleLine(`{"cmd":"arcade_status"}`, sp, rSrv, true, repo, launcher, appLauncher, hwSvc, instSvc)
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || resp.Arcade == nil || resp.Arcade.Count != 0 {
		t.Fatalf("unexpected arcade_status resp: %+v", resp)
	}

	out = handleLine(`bad-json`, sp, rSrv, false, repo, launcher, appLauncher, hwSvc, instSvc)
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.OK {
		t.Fatalf("expected OK=false for bad json")
	}

	out = handleLine(`{"cmd":"set_ui_prefs","theme":"amber","show_qr_home":false,"ui_scale_pct":85,"resolution":"1280x720","dry_run":true}`, sp, rSrv, true, repo, launcher, appLauncher, hwSvc, instSvc)
	if err := json.Unmarshal(out, &resp); err != nil || !resp.OK || resp.State.UITheme != "amber" || resp.State.ShowQRHome || resp.State.UIScalePct != 85 {
		t.Fatalf("set_ui_prefs mismatch: %+v", resp)
	}

	out = handleLine(`{"cmd":"app_toggle_hidden","id":"browser"}`, sp, rSrv, true, repo, launcher, appLauncher, hwSvc, instSvc)
	if err := json.Unmarshal(out, &resp); err != nil || !resp.OK || len(resp.State.HiddenApps) != 1 {
		t.Fatalf("app_toggle_hidden mismatch: %+v", resp)
	}

	out = handleLine(`{"cmd":"set_wallpaper_preset","target":"arcade","preset":"solid:black"}`, sp, rSrv, true, repo, launcher, appLauncher, hwSvc, instSvc)
	if err := json.Unmarshal(out, &resp); err != nil || !resp.OK || resp.State.BgArcade != "solid:black" {
		t.Fatalf("set_wallpaper_preset mismatch: %+v", resp)
	}

	out = handleLine(`{"cmd":"power_action","action":"restart_ui","dry_run":true}`, sp, rSrv, true, repo, launcher, appLauncher, hwSvc, instSvc)
	if err := json.Unmarshal(out, &resp); err != nil || !resp.OK {
		t.Fatalf("power_action dry_run failed: %+v", resp)
	}
	out = handleLine(`{"cmd":"power_action","action":"bad_op","dry_run":true}`, sp, rSrv, true, repo, launcher, appLauncher, hwSvc, instSvc)
	if err := json.Unmarshal(out, &resp); err != nil || resp.OK {
		t.Fatalf("expected bad power_action rejected")
	}

	out = handleLine(`{"cmd":"explorer_volumes"}`, sp, rSrv, true, repo, launcher, appLauncher, hwSvc, instSvc)
	if err := json.Unmarshal(out, &resp); err != nil || !resp.OK || len(resp.Volumes) == 0 {
		t.Fatalf("expected explorer_volumes, got %+v", resp)
	}

	// Setup wizard + OSK + per-ROM core override + delete ROM tests
	repo.CoreOverrideFn = func(sys, file string) string { return state.CoreOverrideFor(state.Load(sp), sys, file) }
	neoDir := filepath.Join(arcDir, "roms", "neogeo")
	if err := os.MkdirAll(neoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repo.CoreDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo.CoreDir, arcade.CoreMame2003Plus), []byte("so"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(neoDir, "mslug.zip"), []byte("rom"), 0o644); err != nil {
		t.Fatal(err)
	}
	out = handleLine(`{"cmd":"setup_complete","setup_done":true}`, sp, rSrv, true, repo, launcher, appLauncher, hwSvc, instSvc)
	if err := json.Unmarshal(out, &resp); err != nil || !resp.OK || !resp.State.SetupDone {
		t.Fatalf("setup_complete failed: %+v", resp)
	}
	out = handleLine(`{"cmd":"set_ui_prefs","osk_mode":"off","dry_run":true}`, sp, rSrv, true, repo, launcher, appLauncher, hwSvc, instSvc)
	if err := json.Unmarshal(out, &resp); err != nil || !resp.OK || resp.State.OSKMode != "off" {
		t.Fatalf("osk_mode update failed: %+v", resp)
	}
	out = handleLine(`{"cmd":"arcade_set_core","system":"neogeo","file":"mslug.zip","core":"mame2003_plus_libretro.so"}`, sp, rSrv, true, repo, launcher, appLauncher, hwSvc, instSvc)
	resp = StatusResponse{}
	if err := json.Unmarshal(out, &resp); err != nil || !resp.OK || resp.Arcade == nil || len(resp.Arcade.Games) != 1 || resp.Arcade.Games[0].CoreName != "mame2003_plus_libretro.so" {
		t.Fatalf("arcade_set_core mismatch: %+v", resp)
	}
	out = handleLine(`{"cmd":"arcade_delete_rom","system":"neogeo","file":"mslug.zip"}`, sp, rSrv, true, repo, launcher, appLauncher, hwSvc, instSvc)
	resp = StatusResponse{}
	if err := json.Unmarshal(out, &resp); err != nil || !resp.OK || resp.Arcade == nil || len(resp.Arcade.Games) != 0 {
		t.Fatalf("arcade_delete_rom mismatch: %+v", resp)
	}
}
