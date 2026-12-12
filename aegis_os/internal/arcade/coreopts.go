package arcade

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// lightCoreOptions are low-power defaults per core. Keys are written once per core (see EnsureLightCoreOptions).
// shortcut: values come from libretro docs by memory and were not run on a real RetroArch; a key a core version
// does not know is ignored by RetroArch.
var lightCoreOptions = map[string]struct {
	name string // core name RetroArch uses for the config folder and the .opt file
	opts [][2]string
}{
	"pcsx_rearmed_libretro.so": {"PCSX-ReARMed", [][2]string{
		{"pcsx_rearmed_drc", "enabled"},
		{"pcsx_rearmed_frameskip_type", "auto"},
		{"pcsx_rearmed_neon_enhancement_enable", "disabled"},
		{"pcsx_rearmed_neon_interlace_enable", "disabled"},
		{"pcsx_rearmed_display_internal_fps", "disabled"},
		{"pcsx_rearmed_pad1type", "dualshock"},
		{"pcsx_rearmed_pad2type", "dualshock"},
		{"pcsx_rearmed_pad3type", "dualshock"},
		{"pcsx_rearmed_pad4type", "dualshock"},
	}},
	"mupen64plus_next_libretro.so": {"Mupen64Plus-Next", [][2]string{
		{"mupen64plus-cpucore", "dynamic_recompiler"},
		{"mupen64plus-rdp-plugin", "gliden64"},
		{"mupen64plus-43screensize", "320x240"},
		{"mupen64plus-FrameDuping", "True"},
		{"mupen64plus-EnableLODEmulation", "False"},
		{"mupen64plus-EnableCopyAuxToRDRAM", "False"},
	}},
	"ppsspp_libretro.so": {"PPSSPP", [][2]string{
		{"ppsspp_cpu_core", "JIT"},
		{"ppsspp_internal_resolution", "480x272"},
		{"ppsspp_auto_frameskip", "enabled"},
		{"ppsspp_skip_buffer_effects", "enabled"},
		{"ppsspp_lazy_texture_caching", "enabled"},
	}},
	"flycast_libretro.so": {"Flycast", [][2]string{
		{"flycast_threaded_rendering", "enabled"},
		{"flycast_internal_resolution", "640x480"},
		{"flycast_enable_dsp", "disabled"},
		{"flycast_mipmapping", "disabled"},
		{"flycast_anisotropic_filtering", "off"},
	}},
	"snes9x_libretro.so": {"Snes9x", [][2]string{
		{"snes9x_audio_interpolation", "none"},
		{"snes9x_blargg", "disabled"},
		{"snes9x_hires_blend", "disabled"},
		{"snes9x_reduce_sprite_flicker", "disabled"},
	}},
}

// EnsureLightCoreOptions writes low-power options for coreFile into <configRoot>/config/<Core>/<Core>.opt, once.
// RetroArch rewrites the whole file when the user changes anything, so "key missing" cannot tell a user choice
// from a default. A marker file per core records that the seed was done; after that the file is never touched
// again, and the seed itself keeps every key already in the file. A core with no entry is a no-op.
func EnsureLightCoreOptions(configRoot, coreFile string) error {
	spec, ok := lightCoreOptions[coreFile]
	if !ok {
		return nil
	}
	dir := filepath.Join(configRoot, "config", spec.name)
	marker := filepath.Join(dir, ".aegis_light_opts")
	if _, err := os.Stat(marker); err == nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	optPath := filepath.Join(dir, spec.name+".opt")
	have := map[string]bool{}
	var out strings.Builder
	if raw, err := os.ReadFile(optPath); err == nil {
		out.Write(raw)
		if len(raw) > 0 && raw[len(raw)-1] != '\n' {
			out.WriteByte('\n')
		}
		for _, ln := range strings.Split(string(raw), "\n") {
			if k, _, found := strings.Cut(ln, "="); found {
				have[strings.TrimSpace(k)] = true
			}
		}
	}
	for _, kv := range spec.opts {
		if !have[kv[0]] {
			fmt.Fprintf(&out, "%s = %q\n", kv[0], kv[1])
		}
	}
	if err := os.WriteFile(optPath, []byte(out.String()), 0o644); err != nil {
		return err
	}
	return os.WriteFile(marker, []byte("1\n"), 0o644)
}
