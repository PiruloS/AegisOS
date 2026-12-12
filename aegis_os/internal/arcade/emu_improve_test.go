package arcade

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMissingRequiredBiosFromCatalog(t *testing.T) {
	repo, _ := newBiosRepo(t)
	for _, sys := range []string{"segacd", "lynx", "atari5200", "saturn"} {
		if m := repo.MissingRequiredBios(sys, "/x/game.cue"); len(m) == 0 {
			t.Errorf("%s: expected a blocking missing BIOS", sys)
		}
	}
	// PC Engine: the CD card blocks disc games only.
	if m := repo.MissingRequiredBios("pce", "/x/game.cue"); len(m) != 1 || m[0] != "syscard3.pce" {
		t.Errorf("pce disc: got %v", m)
	}
	if m := repo.MissingRequiredBios("pce", "/x/game.pce"); len(m) != 0 {
		t.Errorf("pce cartridge must not need the CD card, got %v", m)
	}
	if m := repo.MissingRequiredBios("snes", "/x/g.sfc"); len(m) != 0 {
		t.Errorf("snes: got %v", m)
	}
	// One file of a group satisfies it (Saturn: either firmware).
	bios := repo.BiosDir()
	_ = os.MkdirAll(bios, 0o755)
	_ = os.WriteFile(filepath.Join(bios, "mpr-17933.bin"), []byte("x"), 0o644)
	if m := repo.MissingRequiredBios("saturn", "/x/g.cue"); len(m) != 0 {
		t.Errorf("saturn with one firmware: got %v", m)
	}
}

func TestClassifyLaunchFailure(t *testing.T) {
	cases := []struct {
		sys, log, want string
		soft           bool
	}{
		{"segacd", "[info] system directory: /mnt/arcade/bios\n[error] bios_cd_u.bin not found\n", LaunchMissingBios, false},
		{"snes", "[info] system directory: /mnt/arcade/bios\nfailed to load content\n", LaunchCoreFailed, false},
		{"n64", "failed to load content\n", LaunchNeedsGPU, true},
		{"n64", "failed to load content\n", LaunchCoreFailed, false},
		{"n64", "error: cannot open shared object file\n", LaunchCoreFailed, true},
		{"psp", "undefined symbol: foo\nfailed to load content\n", LaunchCoreFailed, true},
		{"nes", "segmentation fault\n", LaunchCrash, false},
	}
	for _, c := range cases {
		if code, title, msg := classifyLaunchFailure(c.sys, c.soft, c.log); code != c.want || title == "" || msg == "" {
			t.Errorf("%s %q: got %s, want %s", c.sys, c.log, code, c.want)
		}
	}
}

func TestFailedEarly(t *testing.T) {
	if !failedEarly(2*time.Second, false, true, "") {
		t.Error("early error exit must count")
	}
	if failedEarly(2*time.Second, true, true, "") {
		t.Error("a stop asked by the user must not count")
	}
	if failedEarly(30*time.Second, false, true, "") {
		t.Error("a late exit must not count")
	}
	if failedEarly(2*time.Second, false, false, "all fine") {
		t.Error("a clean quick exit must not count")
	}
	if !failedEarly(2*time.Second, false, false, "[error] failed to load content") {
		t.Error("exit 0 with a load failure in the log must count")
	}
}

func TestLaunchErrorSeqGrows(t *testing.T) {
	l := &Launcher{}
	if l.LastLaunchError() != nil {
		t.Fatal("no error expected at start")
	}
	l.setLaunchError(LaunchCrash, "a", "b")
	a := l.LastLaunchError().Seq
	l.setLaunchError(LaunchCrash, "a", "b")
	if b := l.LastLaunchError().Seq; b != a+1 {
		t.Errorf("seq %d then %d", a, b)
	}
}

func TestHangDetector(t *testing.T) {
	h := &hangDetector{limit: 45 * time.Second}
	t0 := time.Now()
	if h.Observe(t0, 100, false) {
		t.Fatal("first reading is never a hang")
	}
	if h.Observe(t0.Add(30*time.Second), 100, false) {
		t.Fatal("30 s is under the limit")
	}
	if !h.Observe(t0.Add(50*time.Second), 100, false) {
		t.Fatal("50 s without log growth or answer is a hang")
	}
	h2 := &hangDetector{limit: 45 * time.Second}
	h2.Observe(t0, 100, false)
	if h2.Observe(t0.Add(50*time.Second), 100, true) {
		t.Fatal("an answer on the command port means alive")
	}
	if h2.Observe(t0.Add(80*time.Second), 200, false) {
		t.Fatal("log growth means alive")
	}
}

func TestDiscDetection(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, at int, sig string) string {
		b := make([]byte, 0x9400)
		copy(b[at:], sig)
		p := filepath.Join(dir, name)
		_ = os.WriteFile(p, []byte(b), 0o644)
		return p
	}
	cases := []struct {
		file string
		at   int
		sig  string
		want string
	}{
		{"saturn.iso", 0, "SEGA SEGASATURN ", "saturn"},
		{"dc.iso", 0, "SEGA SEGAKATANA ", "dreamcast"},
		{"scd.iso", 0, "SEGADISCSYSTEM  ", "segacd"},
		{"ps1.iso", 0x8008, "PLAYSTATION", "ps1"},
		{"ps1raw.iso", 0x9318, "PLAYSTATION", "ps1"},
		{"scdraw.iso", 16, "SEGADISCSYSTEM  ", "segacd"},
		{"mystery.iso", 0, "", ""},
	}
	for _, c := range cases {
		p := write(c.file, c.at, c.sig)
		if k, s := ClassifyFile(p, "misc"); k != "rom" || s != c.want {
			t.Errorf("%s: got %s/%s, want rom/%q", c.file, k, s, c.want)
		}
	}
	// A .cue is read through its first track; a .chd outside a console folder is left to the user.
	_ = write("track.bin", 16, "SEGA SEGASATURN ")
	cue := filepath.Join(dir, "game.cue")
	_ = os.WriteFile(cue, []byte("FILE \"track.bin\" BINARY\n  TRACK 01 MODE1/2352\n"), 0o644)
	if _, s := ClassifyFile(cue, "misc"); s != "saturn" {
		t.Errorf("cue: got %q", s)
	}
	chd := filepath.Join(dir, "x.chd")
	_ = os.WriteFile(chd, []byte("MComprHD"), 0o644)
	if _, s := ClassifyFile(chd, "misc"); s != "" {
		t.Errorf("loose chd must stay unclassified, got %q", s)
	}
	if _, s := ClassifyFile(chd, "saturn"); s != "saturn" {
		t.Errorf("chd in saturn folder: got %q", s)
	}
	for ext, want := range map[string]string{".smd": "genesis", ".unf": "nes", ".swc": "snes", ".fig": "snes", ".sgb": "gb"} {
		if _, s := ClassifyFile(filepath.Join(dir, "g"+ext), "misc"); s != want {
			t.Errorf("%s: got %q, want %q", ext, s, want)
		}
	}
}

func TestLightCoreOptionsSeedOnce(t *testing.T) {
	root := t.TempDir()
	if err := EnsureLightCoreOptions(root, "pcsx_rearmed_libretro.so"); err != nil {
		t.Fatal(err)
	}
	opt := filepath.Join(root, "config", "PCSX-ReARMed", "PCSX-ReARMed.opt")
	raw, _ := os.ReadFile(opt)
	if !strings.Contains(string(raw), `pcsx_rearmed_pad1type = "dualshock"`) {
		t.Fatalf("seed missing:\n%s", raw)
	}
	// The user changes a value: a second call must not touch the file.
	_ = os.WriteFile(opt, []byte(`pcsx_rearmed_drc = "disabled"`+"\n"), 0o644)
	_ = EnsureLightCoreOptions(root, "pcsx_rearmed_libretro.so")
	raw, _ = os.ReadFile(opt)
	if string(raw) != `pcsx_rearmed_drc = "disabled"`+"\n" {
		t.Errorf("user options were overwritten:\n%s", raw)
	}
	// First seed with a user value already there keeps it.
	root2 := t.TempDir()
	dir := filepath.Join(root2, "config", "Snes9x")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "Snes9x.opt"), []byte(`snes9x_blargg = "enabled"`+"\n"), 0o644)
	_ = EnsureLightCoreOptions(root2, "snes9x_libretro.so")
	raw, _ = os.ReadFile(filepath.Join(dir, "Snes9x.opt"))
	if !strings.Contains(string(raw), `snes9x_blargg = "enabled"`) || strings.Contains(string(raw), `snes9x_blargg = "disabled"`) {
		t.Errorf("existing key replaced:\n%s", raw)
	}
}

func TestRetroConfigSavesAndQuitCombo(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "retroarch.cfg")
	if err := EnsureRetroArchConfigWithOptions(cfg, t.TempDir(), t.TempDir(), 1280, 720, false, "", true); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(cfg)
	for _, want := range []string{`autosave_interval = "10"`, `input_quit_gamepad_combo = "7"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(string(raw), "sort_save") {
		t.Error("per-core save sorting must stay off: it hides existing saves")
	}
}

func TestSaturnSystemAndNeedsGPU(t *testing.T) {
	s, ok := GetSystemSpec("saturn")
	if !ok || s.Core != "mednafen_saturn_libretro.so" {
		t.Fatalf("saturn spec: %+v %v", s, ok)
	}
	for _, k := range []string{"n64", "psp", "dreamcast"} {
		if sp, _ := GetSystemSpec(k); !sp.NeedsGPU {
			t.Errorf("%s must be marked needs_gpu", k)
		}
	}
}

func TestSystemFlagsMatchTVKeys(t *testing.T) {
	flags := SystemFlags()
	got := map[string]bool{}
	for _, f := range flags {
		got[f.Key] = f.NeedsGPU
	}
	for _, k := range []string{"n64", "psp", "dreamcast", "naomi", "atomiswave", "snes"} {
		if _, ok := got[k]; !ok {
			t.Errorf("system %s missing from the published list", k)
		}
	}
	if got["snes"] {
		t.Error("snes never needs a GPU")
	}
}

func TestBothNeedsGPUFormatsAgree(t *testing.T) {
	var fromFlags []string
	for _, f := range SystemFlags() {
		if f.NeedsGPU {
			fromFlags = append(fromFlags, f.Key)
		}
	}
	list := NeedsGPUSystems()
	if strings.Join(list, ",") != strings.Join(fromFlags, ",") {
		t.Errorf("list %v differs from systems[] %v", list, fromFlags)
	}
}

func TestParseCPUTicks(t *testing.T) {
	line := "123 (retro arch) S 1 2 3 4 5 6 7 8 9 10 111 222 0 0 20 0 1"
	if n, ok := parseCPUTicks(line); !ok || n != 333 {
		t.Errorf("got %d %v, want 333", n, ok)
	}
	if _, ok := parseCPUTicks("garbage"); ok {
		t.Error("garbage must not parse")
	}
}
