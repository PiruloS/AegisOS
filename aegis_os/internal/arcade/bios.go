package arcade

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"aegis/internal/state"
)

type aliasPair struct {
	alias  string
	source string
	lo64   bool
}

var neoGeoAliases = []aliasPair{
	{"sfix.sfx", "sfix.sfix", false},
	{"sfix.rom", "sfix.sfix", false},
	{"ng-sfix.rom", "sfix.sfix", false},
	{"mame.sm1", "sm1.sm1", false},
	{"sm1.rom", "sm1.sm1", false},
	{"ng-sm1.rom", "sm1.sm1", false},
	{"mamelo.lo", "000-lo.lo", true},
	{"ng-lo.rom", "000-lo.lo", true},
	{"neo-geo.rom", "sp-s2.sp1", false},
	{"asia-s3.rom", "sp-s3.sp1", false},
	{"sp-s2.bin", "sp-s2.sp1", false},
	{"sp-s2.rom", "sp-s2.sp1", false},
}

// EnsureUniversalNeoGeoBios enriches neogeo.zip with cross-core aliases (including 65536 B mamelo.lo) and replicates it.
func EnsureUniversalNeoGeoBios(sourceZip string, replicaTargets ...string) error {
	zr, err := zip.OpenReader(sourceZip)
	if err != nil {
		return err
	}
	orig := make(map[string][]byte)
	origNames := make([]string, 0, len(zr.File))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			_ = zr.Close()
			return err
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			_ = zr.Close()
			return err
		}
		low := strings.ToLower(f.Name)
		orig[low] = data
		origNames = append(origNames, f.Name)
	}
	_ = zr.Close()

	needsWrite := false
	rewriteLo := make(map[string]bool)
	for _, p := range neoGeoAliases {
		cur, exists := orig[p.alias]
		_, hasSrc := orig[p.source]
		if !exists && hasSrc {
			needsWrite = true
		} else if p.lo64 && exists && len(cur) > 65536 && hasSrc {
			needsWrite = true
			rewriteLo[p.alias] = true
		}
	}

	if needsWrite {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, origName := range origNames {
			low := strings.ToLower(origName)
			if rewriteLo[low] {
				continue
			}
			w, err := zw.Create(origName)
			if err != nil {
				return err
			}
			if _, err := w.Write(orig[low]); err != nil {
				return err
			}
		}
		for _, p := range neoGeoAliases {
			_, exists := orig[p.alias]
			srcData, hasSrc := orig[p.source]
			if (!exists || rewriteLo[p.alias]) && hasSrc {
				out := srcData
				if p.lo64 && len(out) > 65536 {
					out = out[:65536]
				}
				w, err := zw.Create(p.alias)
				if err != nil {
					return err
				}
				if _, err := w.Write(out); err != nil {
					return err
				}
			}
		}
		if err := zw.Close(); err != nil {
			return err
		}
		tmp := sourceZip + ".tmp"
		if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
			return err
		}
		if err := renameRetry(tmp, sourceZip); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}

	srcBytes, err := os.ReadFile(sourceZip)
	if err != nil {
		return err
	}
	srcAbs, _ := filepath.Abs(sourceZip)
	var firstErr error
	for _, dst := range replicaTargets {
		if dst == "" {
			continue
		}
		dstAbs, _ := filepath.Abs(dst)
		if dstAbs == srcAbs {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if info, err := os.Stat(dst); err != nil || int(info.Size()) != len(srcBytes) {
			tmp := dst + ".tmp"
			werr := os.WriteFile(tmp, srcBytes, 0o644)
			if werr == nil {
				werr = renameRetry(tmp, dst)
			}
			if werr != nil {
				_ = os.Remove(tmp)
				if firstErr == nil {
					firstErr = werr
				}
			}
		}
	}
	return firstErr
}

// ZipContainsEntry returns true if entryName exists in zipPath (case-insensitive).
func ZipContainsEntry(zipPath, entryName string) bool {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return false
	}
	defer zr.Close()
	want := strings.ToLower(entryName)
	for _, f := range zr.File {
		if strings.ToLower(f.Name) == want {
			return true
		}
	}
	return false
}

// EnsureMame2003PlusOptions configures skip_warnings, skip_disclaimer, and unibios40.
func EnsureMame2003PlusOptions(configRoot string, hasUnibios40 bool) error {
	optPaths := []string{
		filepath.Join(configRoot, "config", "MAME 2003-Plus", "MAME 2003-Plus.opt"),
		filepath.Join(configRoot, "retroarch-core-options.cfg"),
	}
	for _, optPath := range optPaths {
		if err := os.MkdirAll(filepath.Dir(optPath), 0o755); err != nil {
			return err
		}
		kv := make(map[string]string)
		var order []string
		if raw, err := os.ReadFile(optPath); err == nil {
			for _, ln := range strings.Split(string(raw), "\n") {
				ln = strings.TrimSpace(ln)
				if ln == "" || strings.HasPrefix(ln, "#") {
					continue
				}
				k, v, ok := strings.Cut(ln, "=")
				if !ok {
					continue
				}
				k = strings.TrimSpace(k)
				v = strings.TrimSpace(v)
				if _, seen := kv[k]; !seen {
					order = append(order, k)
				}
				kv[k] = v
			}
		}
		setOpt := func(k, v string) {
			if _, seen := kv[k]; !seen {
				order = append(order, k)
			}
			kv[k] = fmt.Sprintf("%q", v)
		}
		setOpt("mame2003-plus_skip_warnings", "enabled")
		setOpt("mame2003-plus_skip_disclaimer", "enabled")
		setOpt("fbneo-diagnostic-input", "None")
		setOpt("fbneo-allow-depth-32", "enabled")
		if hasUnibios40 {
			setOpt("mame2003-plus_neogeo_bios", "unibios40")
		}
		var out strings.Builder
		for _, k := range order {
			out.WriteString(k)
			out.WriteString(" = ")
			out.WriteString(kv[k])
			out.WriteByte('\n')
		}
		if err := os.WriteFile(optPath, []byte(out.String()), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// EnsureRetroArchConfig writes a working RetroArch config tuned for hardware DRM or QEMU software.
func EnsureRetroArchConfig(cfgPath, systemDir, configRoot string, screenW, screenH int, hasDRM bool) error {
	st := state.Load(state.StatePath())
	return EnsureRetroArchConfigWithOptions(cfgPath, systemDir, configRoot, screenW, screenH, hasDRM, st.AudioDevice, !st.UnlimitedRetroFPS)
}

// EnsureRetroArchConfigWithAudio writes retroarch.cfg respecting saved ALSA/PipeWire audio routing and persistent saves.
func EnsureRetroArchConfigWithAudio(cfgPath, systemDir, configRoot string, screenW, screenH int, hasDRM bool, savedAudioDev string) error {
	return EnsureRetroArchConfigWithOptions(cfgPath, systemDir, configRoot, screenW, screenH, hasDRM, savedAudioDev, true)
}

// EnsureRetroArchConfigWithOptions writes retroarch.cfg with full audio routing, persistent saves, and native ROM FPS cap.
func EnsureRetroArchConfigWithOptions(cfgPath, systemDir, configRoot string, screenW, screenH int, hasDRM bool, savedAudioDev string, limitNativeFPS bool) error {
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		return err
	}
	_ = os.MkdirAll(systemDir, 0o755)
	_ = os.MkdirAll(filepath.Join(configRoot, "config"), 0o755)
	savesDir := filepath.Join(configRoot, "saves")
	statesDir := filepath.Join(configRoot, "states")
	_ = os.MkdirAll(savesDir, 0o755)
	_ = os.MkdirAll(statesDir, 0o755)
	if screenW <= 0 {
		screenW = 1280
	}
	if screenH <= 0 {
		screenH = 720
	}
	var b strings.Builder
	b.WriteString("fps_show = \"false\"\n")
	b.WriteString("fps_update_interval = \"30\"\n")
	b.WriteString("video_threaded = \"true\"\n")
	b.WriteString("video_hard_sync = \"false\"\n")
	b.WriteString("video_max_swapchain_images = \"2\"\n")
	b.WriteString("video_frame_delay = \"0\"\n")
	b.WriteString("rewind_enable = \"false\"\n")
	b.WriteString("run_ahead_enabled = \"false\"\n")
	b.WriteString("savestate_auto_save = \"false\"\n")
	// SRAM is flushed to disk every 10 s, so a power cut loses little. Saves and states stay where they were (no per-core sorting: it hides existing saves).
	b.WriteString("autosave_interval = \"10\"\n")
	b.WriteString("config_save_on_exit = \"false\"\n")
	b.WriteString("menu_driver = \"rgui\"\n")
	softGPU := !hasDRM || IsSoftwareOrVirtualGPU()
	if hasDRM {
		if softGPU {
			// gl1 (OpenGL 1.1 fixed-function) evita shaders GLSL en llvmpipe y cuadruplica los FPS
			b.WriteString("video_driver = \"gl1\"\n")
			b.WriteString("video_smooth = \"false\"\n")
			b.WriteString("video_vsync = \"false\"\n")
		} else {
			b.WriteString("video_driver = \"gl\"\n")
			if limitNativeFPS {
				b.WriteString("video_vsync = \"true\"\n")
			} else {
				b.WriteString("video_vsync = \"false\"\n")
			}
		}
		b.WriteString("video_fullscreen = \"true\"\n")
	} else {
		// Sin DRM en Xorg puro, sdl2 software a ventana ajustada al monitor evita bloqueos WM y llvmpipe
		b.WriteString("video_driver = \"sdl2\"\n")
		b.WriteString("video_fullscreen = \"false\"\n")
		b.WriteString("video_windowed_fullscreen = \"false\"\n")
		fmt.Fprintf(&b, "video_window_auto_width_max = \"%d\"\n", screenW)
		fmt.Fprintf(&b, "video_window_auto_height_max = \"%d\"\n", screenH)
		b.WriteString("video_scale = \"4\"\n")
		b.WriteString("video_vsync = \"false\"\n")
	}
	b.WriteString("notification_show_autoconfig = \"false\"\n")
	b.WriteString("notification_show_config_override_load = \"false\"\n")
	b.WriteString("notification_show_remap_load = \"false\"\n")
	b.WriteString(retroPadBinds())
	if hasPulseSocket() {
		b.WriteString("audio_driver = \"pulse\"\n")
	} else {
		b.WriteString("audio_driver = \"alsa\"\n")
		alsaDev := "plughw:0,0"
		if strings.HasPrefix(savedAudioDev, "alsa:hw:") {
			alsaDev = "plughw:" + strings.TrimPrefix(savedAudioDev, "alsa:hw:")
		}
		fmt.Fprintf(&b, "audio_device = \"%s\"\n", alsaDev)
	}
	if limitNativeFPS {
		// Limita la velocidad del nucleo a los Hz nativos de cada ROM (evita fisica/audio acelerados a 200+ FPS)
		b.WriteString("audio_sync = \"true\"\n")
		b.WriteString("audio_rate_control = \"true\"\n")
		if softGPU {
			// En GPU virtual QEMU evitamos fastforward_ratio=1.0 porque duplica la espera y baja de ~45 a ~24 FPS
			b.WriteString("fastforward_ratio = \"0.000000\"\n")
		} else {
			b.WriteString("fastforward_ratio = \"1.000000\"\n")
			b.WriteString("video_refresh_rate = \"60.000000\"\n")
		}
		b.WriteString("audio_latency = \"64\"\n")
	} else {
		b.WriteString("audio_sync = \"false\"\n")
		b.WriteString("audio_rate_control = \"false\"\n")
		b.WriteString("fastforward_ratio = \"0.000000\"\n")
		if softGPU {
			b.WriteString("audio_latency = \"128\"\n")
		} else {
			b.WriteString("audio_latency = \"64\"\n")
		}
	}
	b.WriteString("network_cmd_enable = \"true\"\n")
	b.WriteString("network_cmd_port = \"55355\"\n")
	fmt.Fprintf(&b, "system_directory = \"%s\"\n", systemDir)
	fmt.Fprintf(&b, "rgui_config_directory = \"%s\"\n", filepath.Join(configRoot, "config"))
	fmt.Fprintf(&b, "savefile_directory = \"%s\"\n", savesDir)
	fmt.Fprintf(&b, "savestate_directory = \"%s\"\n", statesDir)
	return os.WriteFile(cfgPath, []byte(b.String()), 0o644)
}

// IsSoftwareOrVirtualGPU detects virtual/software KMS adapters (QEMU bochs/virtio/qxl/vmwgfx/simpledrm).
func IsSoftwareOrVirtualGPU() bool {
	matches, _ := filepath.Glob("/sys/class/drm/card*/device/uevent")
	if len(matches) == 0 {
		matches = []string{"/sys/class/drm/card0/device/uevent"}
	}
	for _, p := range matches {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		low := strings.ToLower(string(raw))
		for _, v := range []string{"bochs", "virtio", "qxl", "vmwgfx", "simpledrm", "cirrus"} {
			if strings.Contains(low, v) {
				return true
			}
		}
	}
	return false
}

func hasPulseSocket() bool {
	cands := []string{
		filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "pulse", "native"),
		"/run/user/1001/pulse/native",
		"/run/user/1000/pulse/native",
	}
	for _, p := range cands {
		if p != "" && p != filepath.Join("", "pulse", "native") {
			if _, err := os.Stat(p); err == nil {
				return true
			}
		}
	}
	return false
}
