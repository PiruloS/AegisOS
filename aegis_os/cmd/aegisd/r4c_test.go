package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"aegis/internal/apps"
	"aegis/internal/arcade"
	"aegis/internal/hardware"
	"aegis/internal/installer"
	"aegis/internal/remote"
)

// R4-c M-3: the TV reports its cursor with cursor_state; with or without a remote server it answers ok.
func TestCursorStateCommand(t *testing.T) {
	dir := t.TempDir()
	repo := arcade.NewRepository(filepath.Join(dir, "arcade"), filepath.Join(dir, "cores"))
	launcher := arcade.NewLauncher(repo, nil)
	appLauncher := apps.NewLauncher(dir)
	sp := filepath.Join(dir, "state.json")
	rSrv, err := remote.NewServer(remote.Config{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	hwSvc := hardware.NewService(dir)
	instSvc := installer.NewService()
	for _, srv := range []*remote.Server{rSrv, nil} {
		for _, line := range []string{`{"cmd":"cursor_state","visible":true}`, `{"cmd":"cursor_state","visible":false}`, `{"cmd":"cursor_state"}`} {
			out := handleLine(line, sp, srv, true, repo, launcher, appLauncher, hwSvc, instSvc)
			var resp StatusResponse
			if err := json.Unmarshal(out, &resp); err != nil || !resp.OK || resp.Cmd != "cursor_state" {
				t.Fatalf("%s -> %s (%v)", line, out, err)
			}
		}
	}
}
