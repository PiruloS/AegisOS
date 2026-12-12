package arcade

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrefsWhitelist(t *testing.T) {
	ps := &PrefStore{Path: filepath.Join(t.TempDir(), "retro_prefs.json")}
	if err := ps.Set("global", "", "", "aspect", "21_9\nvideo_driver = \"x\""); err != ErrInvalidValue {
		t.Fatalf("free text must be refused: %v", err)
	}
	if err := ps.Set("global", "", "", "video_driver", "gl"); err != ErrInvalidKey {
		t.Fatalf("unknown key: %v", err)
	}
	if err := ps.Set("global", "", "", "rewind", "maybe"); err != ErrInvalidValue {
		t.Fatalf("bad bool: %v", err)
	}
	if err := ps.Set("global", "", "", "rewind", 1.0); err != ErrInvalidValue {
		t.Fatalf("number is not a bool: %v", err)
	}
	if err := ps.Set("galaxy", "", "", "rewind", true); err != ErrInvalidScope {
		t.Fatalf("scope: %v", err)
	}
	if err := ps.Set("system", "nope", "", "rewind", true); err != ErrInvalidSystem {
		t.Fatalf("system: %v", err)
	}
	for _, f := range []string{"", "../x", "a/b.sfc", "a\\b", "..", "x\ny"} {
		if err := ps.Set("game", "snes", f, "rewind", true); err != ErrInvalidFile {
			t.Fatalf("file %q must be refused: %v", f, err)
		}
	}
	if _, err := os.Stat(ps.Path); err == nil {
		t.Fatal("a refused change must not create the file")
	}
}

func TestPrefsPriorityAndConfig(t *testing.T) {
	ps := &PrefStore{Path: filepath.Join(t.TempDir(), "retro_prefs.json")}
	if got := PrefsConfig(ps.Load(), "snes", "A.sfc", true); got != "" {
		t.Fatalf("no choices, no lines: %q", got)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(ps.Set("global", "", "", "aspect", "4_3"))
	must(ps.Set("global", "", "", "rewind", true))
	must(ps.Set("system", "snes", "", "aspect", "16_9"))
	must(ps.Set("game", "snes", "A.sfc", "aspect", "full"))
	must(ps.Set("game", "snes", "A.sfc", "rewind", false))
	p := ps.Load()
	cases := []struct {
		sys, file, key, val, src string
	}{
		{"snes", "A.sfc", "aspect", "full", "game"},
		{"snes", "A.sfc", "rewind", "false", "game"},
		{"snes", "B.sfc", "aspect", "16_9", "system"},
		{"snes", "B.sfc", "rewind", "true", "global"},
		{"nes", "C.nes", "aspect", "4_3", "global"},
		{"nes", "C.nes", "integer_scale", "false", "default"},
	}
	for _, c := range cases {
		e := p.Effective(c.sys, c.file)[c.key]
		if e.Value != c.val || e.Source != c.src {
			t.Errorf("%s/%s %s = %+v, want %s from %s", c.sys, c.file, c.key, e, c.val, c.src)
		}
	}
	cfg := PrefsConfig(p, "nes", "C.nes", true)
	if !strings.Contains(cfg, `aspect_ratio_index = "0"`) || !strings.Contains(cfg, `rewind_enable = "true"`) || strings.Contains(cfg, "scale_integer") {
		t.Fatalf("only changed keys:\n%s", cfg)
	}
	// Removing the game choice shows the layer above.
	must(ps.Set("game", "snes", "A.sfc", "aspect", nil))
	if e := ps.Load().Effective("snes", "A.sfc")["aspect"]; e.Source != "system" {
		t.Fatalf("after removal: %+v", e)
	}
	must(ps.Reset("global", "", ""))
	if e := ps.Load().Effective("nes", "C.nes")["rewind"]; e.Source != "default" {
		t.Fatalf("after reset: %+v", e)
	}
}

func TestPrefsBrokenFileIsDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "retro_prefs.json")
	_ = os.WriteFile(path, []byte("{not json"), 0o644)
	ps := &PrefStore{Path: path}
	if PrefsConfig(ps.Load(), "snes", "A.sfc", true) != "" {
		t.Fatal("broken file must act as defaults")
	}
	if err := ps.Set("global", "", "", "rewind", true); err != nil {
		t.Fatal(err)
	}
}

func TestPrefCaps(t *testing.T) {
	has := func(caps []PrefCap, key string) bool {
		for _, c := range caps {
			if c.Key == key {
				return true
			}
		}
		return false
	}
	caps, err := PrefCaps("ps1", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range caps {
		if (c.Key == "rewind") != (c.Warn == "heavy") {
			t.Fatalf("rewind warns on ps1 only: %+v", c)
		}
	}
	if has(caps, "runahead") {
		t.Fatal("run-ahead must be hidden on a heavy core")
	}
	if snes, _ := PrefCaps("snes", true); !has(snes, "runahead") || !has(snes, "vsync") {
		t.Fatal("snes keeps run-ahead and vsync")
	}
	// Shader: hidden without a GPU, and with a GPU but no preset in the ISO.
	old := ShaderDirs
	defer func() { ShaderDirs = old }()
	dir := t.TempDir()
	ShaderDirs = []string{dir}
	if c, _ := PrefCaps("snes", true); has(c, "shader") {
		t.Fatal("no presets: no shader row")
	}
	_ = os.MkdirAll(filepath.Join(dir, "crt"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "crt", "easymode.glslp"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "bad;name.glslp"), []byte("x"), 0o644)
	if c, _ := PrefCaps("snes", false); has(c, "shader") {
		t.Fatal("no real GPU: no shader row")
	}
	c, _ := PrefCaps("snes", true)
	if !has(c, "shader") {
		t.Fatal("GPU and preset: shader row")
	}
	for _, x := range c {
		if x.Key == "shader" && (len(x.Values) != 2 || x.Values[1] != "crt/easymode.glslp") {
			t.Fatalf("values: %v", x.Values)
		}
	}
	if _, err := PrefCaps("nope", true); err != ErrInvalidSystem {
		t.Fatal(err)
	}
}

// With no choices the launch is as before; with choices they join the one appended file, before the A/B swap.
func TestGameConfigJoinsPadFile(t *testing.T) {
	dir := t.TempDir()
	pads := func() []PadInfo { return []PadInfo{{Index: 0, Name: "Xbox 360 Controller"}} }
	l := &Launcher{ConfigRoot: dir, ListPads: pads, SystemSDL: filepath.Join(dir, "none"), PrefsPath: filepath.Join(dir, "p.json"), RemapDir: filepath.Join(dir, "remaps")}
	if a, _ := l.padSetupFor("snes", "A.sfc", "/c/snes9x_libretro.so", "/r/A.sfc"); len(a) != 2 {
		t.Fatalf("pads known: one appended file, got %v", a)
	}
	base, _ := os.ReadFile(filepath.Join(dir, "aegis_players.cfg"))
	if strings.Contains(string(base), "rewind") {
		t.Fatal("no choice yet")
	}
	ps := &PrefStore{Path: l.PrefsPath}
	_ = ps.Set("game", "snes", "A.sfc", "rewind", true)
	args, _ := l.padSetupFor("snes", "A.sfc", "/c/snes9x_libretro.so", "/r/A.sfc")
	if len(args) != 2 {
		t.Fatalf("still ONE --appendconfig: %v", args)
	}
	raw, _ := os.ReadFile(args[1])
	s := string(raw)
	if !strings.Contains(s, `rewind_enable = "true"`) || strings.Index(s, "rewind_enable") > strings.Index(s, "input_player1_joypad_index") {
		t.Fatalf("prefs first, players after:\n%s", s)
	}
	// Another game is not touched.
	args, _ = l.padSetupFor("snes", "B.sfc", "/c/snes9x_libretro.so", "/r/B.sfc")
	raw, _ = os.ReadFile(args[1])
	if strings.Contains(string(raw), "rewind") {
		t.Fatal("choice leaked to another game")
	}
	// No pads at all: the prefs still go out alone.
	l.ListPads = func() []PadInfo { return nil }
	args, _ = l.padSetupFor("snes", "A.sfc", "/c/snes9x_libretro.so", "/r/A.sfc")
	if len(args) != 2 {
		t.Fatalf("prefs alone: %v", args)
	}
	if a, _ := l.padSetupFor("snes", "B.sfc", "/c/snes9x_libretro.so", "/r/B.sfc"); len(a) != 0 {
		t.Fatalf("nothing changed, nothing passed: %v", a)
	}
}

func TestGraphicsPrefs(t *testing.T) {
	ps := &PrefStore{Path: filepath.Join(t.TempDir(), "retro_prefs.json")}
	// Scopes: fps only global, vsync not per game, runahead not global.
	if err := ps.Set("system", "snes", "", "show_fps", true); err != ErrInvalidScope {
		t.Fatalf("show_fps is global only: %v", err)
	}
	if err := ps.Set("game", "snes", "A.sfc", "vsync", "on"); err != ErrInvalidScope {
		t.Fatalf("vsync is not per game: %v", err)
	}
	if err := ps.Set("global", "", "", "runahead", "1"); err != ErrInvalidScope {
		t.Fatalf("runahead is not global: %v", err)
	}
	if err := ps.Set("system", "ps1", "", "runahead", "1"); err != ErrUnavailable {
		t.Fatalf("run-ahead on a heavy core: %v", err)
	}
	if err := ps.Set("system", "ps1", "", "runahead", "0"); err != nil {
		t.Fatalf("0 is always fine: %v", err)
	}
	if err := ps.Set("global", "", "", "frame_delay", "9"); err != ErrInvalidValue {
		t.Fatalf("frame_delay max 8: %v", err)
	}
	if err := ps.Set("system", "snes", "", "runahead", 3.0); err != ErrInvalidValue {
		t.Fatalf("runahead max 2: %v", err)
	}
	if err := ps.Set("system", "snes", "", "shader", "../../etc/passwd"); err != ErrInvalidValue {
		t.Fatalf("shader must be a shipped preset: %v", err)
	}
	for _, c := range []struct {
		scope, sys, file, key string
		val                   any
	}{
		{"global", "", "", "vsync", "off"},
		{"global", "", "", "frame_delay", 4.0},
		{"global", "", "", "smooth", true},
		{"global", "", "", "show_fps", true},
		{"system", "snes", "", "runahead", "1"},
		{"game", "snes", "A.sfc", "frameskip", "auto"},
	} {
		if err := ps.Set(c.scope, c.sys, c.file, c.key, c.val); err != nil {
			t.Fatalf("%v: %v", c, err)
		}
	}
	cfg := PrefsConfig(ps.Load(), "snes", "A.sfc", true)
	for _, want := range []string{`video_vsync = "false"`, `video_frame_delay = "4"`, `video_smooth = "true"`, `fps_show = "true"`,
		`run_ahead_enabled = "true"`, `run_ahead_frames = "1"`, `video_frame_delay_auto = "true"`} {
		if !strings.Contains(cfg, want) {
			t.Errorf("missing %s in:\n%s", want, cfg)
		}
	}
	if other := PrefsConfig(ps.Load(), "snes", "B.sfc", true); strings.Contains(other, "frame_delay_auto") {
		t.Fatal("frameskip of one game leaked")
	}
	if ps1 := PrefsConfig(ps.Load(), "ps1", "X.cue", true); strings.Contains(ps1, "run_ahead") {
		t.Fatal("no run-ahead on ps1")
	}
	// vsync auto writes nothing: bios.go keeps choosing by GPU.
	_ = ps.Set("global", "", "", "vsync", "auto")
	if strings.Contains(PrefsConfig(ps.Load(), "nes", "N.nes", true), "video_vsync") {
		t.Fatal("auto must not write vsync")
	}
}

func TestShaderNeverWithoutGPU(t *testing.T) {
	old := ShaderDirs
	defer func() { ShaderDirs = old }()
	dir := t.TempDir()
	ShaderDirs = []string{dir}
	_ = os.WriteFile(filepath.Join(dir, "crt.glslp"), []byte("x"), 0o644)
	ps := &PrefStore{Path: filepath.Join(t.TempDir(), "p.json")}
	if err := ps.Set("system", "snes", "", "shader", "crt.glslp"); err != nil {
		t.Fatal(err)
	}
	if cfg := PrefsConfig(ps.Load(), "snes", "A.sfc", true); !strings.Contains(cfg, `video_shader_enable = "true"`) || !strings.Contains(cfg, filepath.Join(dir, "crt.glslp")) {
		t.Fatalf("with GPU:\n%s", cfg)
	}
	if cfg := PrefsConfig(ps.Load(), "snes", "A.sfc", false); strings.Contains(cfg, "shader") {
		t.Fatalf("without GPU nothing about shaders:\n%s", cfg)
	}
}
