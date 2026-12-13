package arcade

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeCHD writes a minimal v5 CHD header plus one metadata entry with the given tag.
func writeCHD(t *testing.T, tag string) string {
	t.Helper()
	b := make([]byte, 128)
	copy(b, "MComprHD")
	binary.BigEndian.PutUint32(b[8:], 124)
	binary.BigEndian.PutUint32(b[12:], 5)
	binary.BigEndian.PutUint64(b[48:], 100) // metadata offset
	copy(b[100:], tag)
	p := filepath.Join(t.TempDir(), "game.chd")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCHDSniffAndLooseDiscNotGuessed(t *testing.T) {
	if got := sniffCHDSystem(writeCHD(t, "CHGD")); got != "dreamcast" {
		t.Errorf("GD-ROM chd: got %q", got)
	}
	cd := writeCHD(t, "CHT2")
	if got := sniffCHDSystem(cd); got != "" {
		t.Errorf("plain CD chd must stay unknown, got %q", got)
	}
	// A loose CD .chd with no console folder is not PlayStation by default.
	if _, sys := ClassifyFile(cd, "downloads"); sys != "" {
		t.Errorf("loose chd classified as %q, want unclassified", sys)
	}
	// Broken files never loop or panic.
	junk := filepath.Join(t.TempDir(), "x.chd")
	_ = os.WriteFile(junk, []byte("not a chd"), 0o644)
	if sniffCHDSystem(junk) != "" {
		t.Error("junk chd must be unknown")
	}
}

func TestHotkeysListMatchesConfig(t *testing.T) {
	list := HotkeyList()
	if len(list) < 9 {
		t.Fatalf("hotkeys: %d", len(list))
	}
	cfg := retroPadBinds()
	for _, h := range list {
		if h.ES == "" || h.EN == "" || h.Button == "" {
			t.Errorf("%s: missing text", h.Action)
		}
		if !strings.Contains(cfg, h.CfgKey+"_btn") {
			t.Errorf("%s not written to the config", h.CfgKey)
		}
	}
}

func TestLightCoreOptionsNewCores(t *testing.T) {
	root := t.TempDir()
	for core, want := range map[string]string{
		"mednafen_saturn_libretro.so": "beetle_saturn_horizontal_blend",
		"genesis_plus_gx_libretro.so": "genesis_plus_gx_lcd_filter",
		"mgba_libretro.so":            "mgba_interframe_blending",
		"picodrive_libretro.so":       "picodrive_sprlim",
		"fbneo_libretro.so":           "fbneo-allow-patched-romsets",
	} {
		if err := EnsureLightCoreOptions(root, core); err != nil {
			t.Fatal(err)
		}
		spec := lightCoreOptions[core]
		raw, err := os.ReadFile(filepath.Join(root, "config", spec.name, spec.name+".opt"))
		if err != nil || !strings.Contains(string(raw), want) {
			t.Errorf("%s: %v %s", core, err, raw)
		}
	}
}

func TestDiscExtensionsAndMissingBiosBadge(t *testing.T) {
	for _, sys := range []string{"saturn", "segacd"} {
		spec, _ := GetSystemSpec(sys)
		if !containsString(spec.Extensions, ".ccd") || !containsString(spec.Extensions, ".mdf") {
			t.Errorf("%s lacks .ccd/.mdf", sys)
		}
	}
	repo, _ := newBiosRepo(t)
	in := []GameEntry{{SystemKey: "segacd", RomPath: "/x/a.cue"}, {SystemKey: "snes", RomPath: "/x/a.sfc"}}
	out := repo.AnnotateMissingBios(in)
	if len(out[0].MissingBios) == 0 || len(out[1].MissingBios) != 0 {
		t.Errorf("badge data wrong: %+v", out)
	}
	if in[0].MissingBios != nil {
		t.Error("input slice was modified")
	}
}
