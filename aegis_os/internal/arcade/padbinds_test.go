package arcade

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRetroPadBindsUseSDLNumbersForEveryPlayer(t *testing.T) {
	cfg := retroPadBinds()
	lines := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSpace(cfg), "\n") {
		lines[l] = true
	}
	for _, want := range []string{
		`input_joypad_driver = "sdl2"`,
		`input_enable_hotkey_btn = "4"`, `input_exit_emulator_btn = "6"`,
		`input_save_state_btn = "10"`, `input_load_state_btn = "9"`, `input_menu_toggle_btn = "3"`,
		`quit_press_twice = "false"`,
	} {
		if !lines[want] {
			t.Errorf("missing line: %s", want)
		}
	}
	for p := 1; p <= 4; p++ {
		pre := "input_player" + string(rune('0'+p)) + "_"
		for _, want := range []string{
			pre + `joypad_index = "` + string(rune('0'+p-1)) + `"`,
			// RetroPad by position (SNES names) <- SDL by position (Xbox names).
			pre + `b_btn = "0"`, pre + `a_btn = "1"`, pre + `y_btn = "2"`, pre + `x_btn = "3"`,
			pre + `select_btn = "4"`, pre + `start_btn = "6"`, pre + `l3_btn = "7"`, pre + `r3_btn = "8"`,
			pre + `l_btn = "9"`, pre + `r_btn = "10"`,
			pre + `up_btn = "11"`, pre + `down_btn = "12"`, pre + `left_btn = "13"`, pre + `right_btn = "14"`,
			pre + `l2_axis = "+4"`, pre + `r2_axis = "+5"`,
			pre + `l_x_plus_axis = "+0"`, pre + `l_y_minus_axis = "-1"`,
			pre + `r_x_plus_axis = "+2"`, pre + `r_y_minus_axis = "-3"`,
		} {
			if !lines[want] {
				t.Errorf("missing line: %s", want)
			}
		}
	}
	if strings.Contains(cfg, "input_player5_") {
		t.Errorf("only four players exist")
	}
}

func TestRetroArchConfigIncludesPadBinds(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "retroarch.cfg")
	if err := EnsureRetroArchConfigWithOptions(cfgPath, filepath.Join(dir, "system"), dir, 1280, 720, false, "", true); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`input_player4_r3_btn = "8"`, `input_player2_joypad_index = "1"`, `input_joypad_driver = "sdl2"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("retroarch.cfg lacks %s", want)
		}
	}
}

func TestParsePadList(t *testing.T) {
	got := ParsePadList("0\tXbox Wireless Controller\n1\tAegis Virtual Pad 1\nbroken line\n2\t  8BitDo SN30 Pro  \n99\tToo far\n")
	want := []PadInfo{{Index: 0, Name: "Xbox Wireless Controller"}, {Index: 1, Name: "Aegis Virtual Pad 1"}, {Index: 2, Name: "8BitDo SN30 Pro"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestAssignPlayers(t *testing.T) {
	virtual := []PadInfo{{Index: 0, Name: "Aegis Virtual Pad 1"}, {Index: 1, Name: "Aegis Virtual Pad 2"}, {Index: 2, Name: "Aegis Virtual Pad 3"}, {Index: 3, Name: "Aegis Virtual Pad 4"}}
	cases := []struct {
		name   string
		pads   []PadInfo
		phones []int
		want   []int
	}{
		{"only phone pads, nobody connected: same as before", virtual, nil, []int{0, 1, 2, 3}},
		// Players without a physical pad get the phone pad of their own number, so a phone that joins later as
		// player N plays as player N at once.
		{"one physical pad, no phone: it is player 1",
			append([]PadInfo{{Index: 4, Name: "Xbox 360 Controller"}}, virtual...), nil, []int{4, 1, 2, 3}},
		{"physical pad listed first by SDL",
			[]PadInfo{{Index: 0, Name: "8BitDo Pro 2"}, {Index: 1, Name: "Aegis Virtual Pad 1"}, {Index: 2, Name: "Aegis Virtual Pad 2"}, {Index: 3, Name: "Aegis Virtual Pad 3"}, {Index: 4, Name: "Aegis Virtual Pad 4"}},
			nil, []int{0, 2, 3, 4}},
		{"phone on slot 1 keeps player 1, physical pad is player 2",
			append([]PadInfo{{Index: 4, Name: "DualSense Wireless Controller"}}, virtual...), []int{1}, []int{0, 4, 2, 3}},
		{"phone on slot 2 and two physical pads",
			append([]PadInfo{{Index: 4, Name: "Pad A"}, {Index: 5, Name: "Pad B"}}, virtual...), []int{2}, []int{4, 1, 5, 3}},
		{"four phones: physical pad waits",
			append([]PadInfo{{Index: 4, Name: "Pad A"}}, virtual...), []int{1, 2, 3, 4}, []int{0, 1, 2, 3}},
		{"no virtual pads at all (uinput missing)",
			[]PadInfo{{Index: 0, Name: "Pad A"}, {Index: 1, Name: "Pad B"}}, []int{1}, []int{0, 1, 0, 1}},
	}
	for _, c := range cases {
		got := AssignPlayers(c.pads, c.phones)
		if c.name == "no virtual pads at all (uinput missing)" {
			// Two pads for four players: players 1 and 2 get them; 3 and 4 fall back to their default index.
			if got[0] != 0 || got[1] != 1 {
				t.Errorf("%s: got %v", c.name, got)
			}
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
		seen := map[int]bool{}
		for _, i := range got {
			if seen[i] {
				t.Errorf("%s: pad %d used by two players: %v", c.name, i, got)
			}
			seen[i] = true
		}
	}
	if AssignPlayers(nil, []int{1}) != nil {
		t.Error("no list: keep the defaults")
	}
}

func TestPadSetupWritesPlayersAndMergedDB(t *testing.T) {
	dir := t.TempDir()
	db1, db2 := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")
	_ = os.WriteFile(db1, []byte("030000005e0400008e02000014010000,X360,a:b0,platform:Linux,"), 0o644)
	_ = os.WriteFile(db2, []byte("03000000aaaa0000bbbb000000000000,MyPad,a:b1,platform:Linux,"), 0o644)
	l := &Launcher{
		ConfigRoot: dir,
		ListPads: func() []PadInfo {
			return []PadInfo{{Index: 0, Name: "Aegis Virtual Pad 1"}, {Index: 1, Name: "Xbox 360 Controller"}}
		},
		PhoneSlots: func() []int { return nil },
		PadDBFiles: []string{db1, filepath.Join(dir, "missing.txt"), db2},
		SystemSDL:  filepath.Join(dir, "no-sdl.so"),
	}
	args, env := l.padSetup()
	if len(args) != 2 || args[0] != "--appendconfig" {
		t.Fatalf("args: %v", args)
	}
	raw, _ := os.ReadFile(args[1])
	if !strings.Contains(string(raw), `input_player1_joypad_index = "1"`) || !strings.Contains(string(raw), `input_player2_joypad_index = "0"`) {
		t.Fatalf("physical pad must be player 1 when no phone is connected:\n%s", raw)
	}
	if len(env) != 1 || !strings.HasPrefix(env[0], "SDL_GAMECONTROLLERCONFIG_FILE=") {
		t.Fatalf("env: %v", env)
	}
	merged, _ := os.ReadFile(strings.TrimPrefix(env[0], "SDL_GAMECONTROLLERCONFIG_FILE="))
	if !strings.Contains(string(merged), "X360") || !strings.Contains(string(merged), "MyPad") ||
		strings.Index(string(merged), "X360") > strings.Index(string(merged), "MyPad") {
		t.Fatalf("merged db wrong (user file must come last):\n%s", merged)
	}
	// Nothing known: no extra arguments, RetroArch keeps its defaults.
	l2 := &Launcher{ConfigRoot: dir, ListPads: func() []PadInfo { return nil }, SystemSDL: filepath.Join(dir, "no-sdl.so")}
	if a, e := l2.padSetup(); len(a) != 0 || len(e) != 0 {
		t.Fatalf("expected no extras, got %v %v", a, e)
	}
	// The system SDL is preloaded when it exists (RetroArch's own old copy numbers pads differently).
	sdl := filepath.Join(dir, "libSDL2-2.0.so.0")
	_ = os.WriteFile(sdl, []byte("x"), 0o644)
	l3 := &Launcher{ConfigRoot: dir, ListPads: func() []PadInfo { return nil }, SystemSDL: sdl}
	if _, e := l3.padSetup(); len(e) != 1 || e[0] != "LD_PRELOAD="+sdl {
		t.Fatalf("system SDL must be preloaded: %v", e)
	}
}
