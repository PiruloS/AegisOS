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
)

const (
	w3GuidA = "03000000aaaa0000bbbb000000000000"
	w3GuidB = "03000000cccc0000dddd000000000000"
)

func TestWave3PadCommands(t *testing.T) {
	dir := t.TempDir()
	repo := arcade.NewRepository(filepath.Join(dir, "arcade"), filepath.Join(dir, "cores"))
	l := arcade.NewLauncher(repo, nil)
	l.ConfigRoot = dir
	l.PadStorePath = filepath.Join(dir, "pads.json")
	l.PhoneSlots = func() []int { return nil }
	l.ReadInputDevices = func() string { return "" }
	l.ListPads = func() []arcade.PadInfo {
		return []arcade.PadInfo{
			{Index: 0, Name: "Pad A", GUID: w3GuidA},
			{Index: 1, Name: "Pad B", GUID: w3GuidB},
			{Index: 2, Name: "Aegis Virtual Pad 1"},
		}
	}
	sp := filepath.Join(dir, "state.json")
	rSrv, err := remote.NewServer(remote.Config{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	hw, inst := hardware.NewService(dir), installer.NewService()
	call := func(line string) StatusResponse {
		var r StatusResponse
		if err := json.Unmarshal(handleLine(line, sp, rSrv, true, repo, l, apps.NewLauncher(dir), hw, inst), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}

	r := call(`{"cmd":"pads_report"}`)
	if !r.OK || r.Pads == nil || len(r.Pads.Pads) != 3 || len(r.Pads.Order) != 4 {
		t.Fatalf("pads_report: %+v", r)
	}
	if r := call(`{"cmd":"pad_swap_ab_global","enabled":true}`); !r.OK || !r.Pads.SwapAB || !r.Pads.Pads[0].SwapAB {
		t.Fatalf("global swap: %+v", r)
	}
	if r := call(`{"cmd":"pad_swap_ab_global"}`); r.OK || r.Error != "enabled_required" {
		t.Fatalf("global swap needs enabled: %+v", r)
	}
	if r := call(`{"cmd":"pad_swap_ab","guid":"` + w3GuidA + `","enabled":false}`); !r.OK || r.Pads.Pads[0].SwapAB || r.Pads.Pads[1].SwapAB != true {
		t.Fatalf("own swap must win over global: %+v", r.Pads)
	}
	if r := call(`{"cmd":"pad_swap_ab","guid":"` + w3GuidA + `","enabled":null}`); !r.OK || !r.Pads.Pads[0].SwapAB {
		t.Fatalf("null must follow global: %+v", r.Pads)
	}
	if r := call(`{"cmd":"pad_swap_ab","guid":"bad","enabled":true}`); r.OK || r.Error == "" {
		t.Fatalf("bad guid must fail: %+v", r)
	}

	if r := call(`{"cmd":"swap_players","a":1,"b":2}`); !r.OK || r.Pads.Pads[0].Player != 2 || r.Pads.Pads[1].Player != 1 {
		t.Fatalf("swap_players: %+v", r)
	}
	if r := call(`{"cmd":"swap_players","a":1}`); r.OK || r.Error != "invalid_player" {
		t.Fatalf("swap_players needs a and b: %+v", r)
	}
	if r := call(`{"cmd":"set_player_order","indexes":[0,1]}`); !r.OK || r.Pads.Pads[0].Player != 1 {
		t.Fatalf("set_player_order by index: %+v", r)
	}
	if r := call(`{"cmd":"set_player_order","indexes":[7]}`); r.OK || r.Error != "pad_not_connected" {
		t.Fatalf("missing pad: %+v", r)
	}
	if r := call(`{"cmd":"set_player_order","guids":["` + w3GuidB + `"]}`); !r.OK || r.Pads.Pads[1].Player != 1 {
		t.Fatalf("set_player_order by guid: %+v", r)
	}
	if r := call(`{"cmd":"clear_player_order"}`); !r.OK || r.Pads.Order[0] != "" {
		t.Fatalf("clear_player_order: %+v", r)
	}

	if r := call(`{"cmd":"pad_save_mapping","guid":"` + w3GuidA + `","name":"Pad A","mapping":"a:b0"}`); r.OK {
		t.Fatalf("a mapping with one button must be refused: %+v", r)
	}
	good := `a:b0,b:b1,x:b2,y:b3,leftshoulder:b4,rightshoulder:b5,back:b6,start:b7,dpup:h0.1,dpdown:h0.4,dpleft:h0.8,dpright:h0.2,leftx:a0,lefty:a1`
	if r := call(`{"cmd":"pad_save_mapping","guid":"` + w3GuidA + `","name":"Pad A","mapping":"` + good + `"}`); !r.OK || !r.Pads.Pads[0].Custom || !r.Pads.Pads[0].Known {
		t.Fatalf("save mapping: %+v", r)
	}
	if r := call(`{"cmd":"pad_clear_mapping","guid":"` + w3GuidA + `"}`); !r.OK || r.Pads.Pads[0].Custom {
		t.Fatalf("clear mapping: %+v", r)
	}
	if _, err := os.Stat(l.PadStorePath); err != nil {
		t.Fatalf("pad store not written: %v", err)
	}
	// Old fields still answer (contract with the TV and APK 1.1.0).
	if r := call(`{"cmd":"set_pad_map","action":"reset"}`); !r.OK {
		t.Fatalf("set_pad_map broke: %+v", r)
	}
}

func TestWave3PadCommandsWithoutLauncher(t *testing.T) {
	var r StatusResponse
	if err := json.Unmarshal(padCommand("pads_report", nil, "", "", "", nil, nil, nil, nil, nil), &r); err != nil {
		t.Fatal(err)
	}
	if r.OK || r.Error != "launcher_disabled" {
		t.Fatalf("%+v", r)
	}
}
