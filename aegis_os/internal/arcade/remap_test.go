package arcade

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemapValidationAndPaths(t *testing.T) {
	dir := t.TempDir()
	rs := &RemapStore{Dir: filepath.Join(dir, "remaps")}
	if err := rs.Save("game", "snes", "../x", 1, map[string]string{"a": "b"}); err != ErrInvalidFile {
		t.Fatalf("a game named ../x must be refused: %v", err)
	}
	if err := rs.Save("system", "../etc", "", 1, map[string]string{"a": "b"}); err != ErrInvalidSystem {
		t.Fatalf("system: %v", err)
	}
	if err := rs.Save("global", "", "", 1, map[string]string{"a": "turbo"}); err != ErrInvalidMapping {
		t.Fatalf("bad button: %v", err)
	}
	if err := rs.Save("global", "", "", 1, map[string]string{"zz": "a"}); err != ErrInvalidMapping {
		t.Fatalf("bad source: %v", err)
	}
	if err := rs.Save("global", "", "", 5, map[string]string{"a": "b"}); err != ErrInvalidPlayer {
		t.Fatalf("player: %v", err)
	}
	if err := rs.Save("global", "", "", 1, nil); err != ErrInvalidMapping {
		t.Fatalf("empty: %v", err)
	}
	if _, err := os.Stat(rs.Dir); err == nil {
		t.Fatal("nothing valid was saved, no folder expected")
	}
	// A hostile but legal file name only goes inside the JSON; the file on disk is named by a hash.
	if err := rs.Save("game", "snes", "Odd ..name.sfc", 1, map[string]string{"a": "b"}); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(rs.Dir)
	if len(ents) != 1 || !strings.HasPrefix(ents[0].Name(), "game-") {
		t.Fatalf("unexpected files: %v", ents)
	}
}

func TestRemapMergeAndRmp(t *testing.T) {
	dir := t.TempDir()
	rs := &RemapStore{Dir: filepath.Join(dir, "remaps")}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(rs.Save("global", "", "", 1, map[string]string{"a": "b", "x": "y"}))
	must(rs.Save("system", "snes", "", 1, map[string]string{"x": "none"}))
	must(rs.Save("game", "snes", "G.sfc", 1, map[string]string{"a": "a"}))
	run := filepath.Join(dir, "run")
	if !rs.Materialize(run, "/cores/snes9x_libretro.so", "snes", "G.sfc", "G") {
		t.Fatal("expected files")
	}
	core, _ := os.ReadFile(filepath.Join(run, "Snes9x", "Snes9x.rmp"))
	game, _ := os.ReadFile(filepath.Join(run, "Snes9x", "G.rmp"))
	has := func(b []byte, line string) bool { return strings.Contains(string(b), line+"\n") }
	if !has(core, `input_player1_btn_a = "0"`) || !has(core, `input_player1_btn_x = "-1"`) || !has(core, `input_player1_btn_b = "0"`) {
		t.Fatalf("core file wrong:\n%s", core)
	}
	if !has(game, `input_player1_btn_a = "8"`) || !has(game, `input_player1_btn_x = "-1"`) {
		t.Fatalf("game file must be the full merge, game last:\n%s", game)
	}
	// Another game gets only the core file.
	rs.Materialize(run, "/cores/snes9x_libretro.so", "snes", "Other.sfc", "Other")
	if _, err := os.Stat(filepath.Join(run, "Snes9x", "Other.rmp")); err == nil {
		t.Fatal("no game file for a game with no remap")
	}
	// Clear one layer, then everything.
	must(rs.Clear("game", "snes", "G.sfc", 0))
	must(rs.Clear("system", "snes", "", 0))
	must(rs.Clear("global", "", "", 1))
	if rs.Materialize(run, "/cores/snes9x_libretro.so", "snes", "G.sfc", "G") {
		t.Fatal("all cleared: nothing to write")
	}
	if _, err := os.Stat(run); err == nil {
		t.Fatal("the launch folder must be empty after a clear")
	}
}

// The remap folder is announced to RetroArch, and the pad A/B swap still comes last in the same file.
func TestRemapGoesIntoLaunchConfig(t *testing.T) {
	dir := t.TempDir()
	l := &Launcher{ConfigRoot: dir, ListPads: func() []PadInfo { return nil }, SystemSDL: filepath.Join(dir, "none"), RemapDir: filepath.Join(dir, "remaps")}
	rs := &RemapStore{Dir: l.RemapDir}
	if err := rs.Save("system", "nes", "", 1, map[string]string{"a": "b"}); err != nil {
		t.Fatal(err)
	}
	args, _ := l.padSetupFor("nes", "Z.nes", "/c/fceumm_libretro.so", "/r/Z.nes")
	if len(args) != 2 {
		t.Fatalf("args %v", args)
	}
	raw, _ := os.ReadFile(args[1])
	if !strings.Contains(string(raw), `input_remapping_directory = "`+filepath.Join(dir, "aegis_remaps")+`"`) {
		t.Fatalf("missing remap dir:\n%s", raw)
	}
	if _, err := os.Stat(filepath.Join(dir, "aegis_remaps", "FCEUmm", "FCEUmm.rmp")); err != nil {
		t.Fatal(err)
	}
}
