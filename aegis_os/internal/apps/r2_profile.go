package apps

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// writeFileAtomic writes data to a temp file in the same folder, flushes it, then renames it over path.
// A power cut leaves either the old file or the new one, never half of one. (R2 P1-07)
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(e error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return e
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	_ = os.Chmod(name, perm)
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

const profileBackupExt = ".aegis-bak"

// readProfileJSON reads a Brave profile JSON file into out. If the file is missing or damaged (a cut during an old
// write), it falls back to the backup copy. It reports whether something usable was read.
func readProfileJSON(path string, out *map[string]any) bool {
	for _, p := range []string{path, path + profileBackupExt} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		m := map[string]any{}
		if json.Unmarshal(raw, &m) == nil {
			*out = m
			return true
		}
	}
	return false
}

// saveProfileJSON backs up the current valid file (path+".aegis-bak") and then writes the new content atomically.
func saveProfileJSON(path string, v map[string]any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	if old, err := os.ReadFile(path); err == nil && json.Valid(old) {
		_ = writeFileAtomic(path+profileBackupExt, old, 0o644)
	}
	_ = writeFileAtomic(path, b, 0o644)
}

// WidevineStatus says whether Brave already downloaded the Widevine module into the profile.
// Aegis never ships Widevine (it belongs to Google): Brave downloads it once, with internet.
type WidevineStatus struct {
	Present bool   `json:"present"`
	Version string `json:"version,omitempty"`
	// Msg/MsgEN explain the state in plain words for the TV.
	Msg   string `json:"msg"`
	MsgEN string `json:"msg_en"`
}

// widevineSystemGlobs are the places where an installed Brave or Chrome keeps its own Widevine (a variable so tests can change it).
// shortcut: paths from the usual Linux packages, not checked on the Tiny Core Brave; fix here if the notice shows with Widevine installed.
var widevineSystemGlobs = []string{
	"/opt/brave.com/brave/WidevineCdm",
	"/opt/brave*/WidevineCdm",
	"/usr/lib/brave-browser/WidevineCdm",
	"/usr/local/lib/brave*/WidevineCdm",
	"/opt/google/chrome/WidevineCdm",
}

// CheckWidevine looks for WidevineCdm/<version>/ with a manifest.json or libwidevinecdm.so inside profileDir.
func CheckWidevine(profileDir string) WidevineStatus {
	// R3 (B-4): the Brave package may ship Widevine in its own folder instead of the profile; that counts as present.
	var pats []string
	if profileDir != "" {
		pats = append(pats, filepath.Join(profileDir, "WidevineCdm", "*"))
	}
	pats = append(pats, widevineSystemGlobs...)
	{
		var dirs []string
		for _, pat := range pats {
			m, _ := filepath.Glob(pat)
			dirs = append(dirs, m...)
		}
		for _, d := range dirs {
			ok := false
			for _, f := range []string{"manifest.json", filepath.Join("_platform_specific", "linux_x64", "libwidevinecdm.so"), "libwidevinecdm.so"} {
				if st, err := os.Stat(filepath.Join(d, f)); err == nil && !st.IsDir() {
					ok = true
					break
				}
			}
			if ok {
				return WidevineStatus{Present: true, Version: filepath.Base(d),
					Msg: "La reproducción protegida está lista.", MsgEN: "Protected playback is ready."}
			}
		}
	}
	return WidevineStatus{
		Msg:   "Falta el componente de reproducción protegida. Se descarga una sola vez, con internet, al abrir Netflix, Disney+ o Prime Video.",
		MsgEN: "The protected playback component is missing. It downloads once, with internet, when you open Netflix, Disney+ or Prime Video.",
	}
}

// needsWidevine tells whether an app plays protected video: the ones marked widevine_720p, or a known DRM host.
func needsWidevine(app AppEntry) bool {
	return app.Kind != "native" && app.Kind != "browser" && (app.Widevine720p || templateWidevine(app.URL))
}

// Hardware video decoding flags per GPU vendor (R2 P1-11).
// shortcut: flags chosen from Chromium docs, not verified on the ISO's Brave. Check on a real PC with `vainfo`
// and brave://gpu (Video Decode: Hardware accelerated); change here if it is not.
const (
	vendorIntel = "intel"
	vendorAMD   = "amd"
)

// gpuVendor reads the PCI vendor of the first GPU in /sys/class/drm. Empty when unknown (VM, no DRM).
func gpuVendor(sysGlob string) string {
	matches, _ := filepath.Glob(sysGlob)
	for _, p := range matches {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(string(raw))) {
		case "0x8086":
			return vendorIntel
		case "0x1002":
			return vendorAMD
		}
	}
	return ""
}

// hwDecodeArgs returns the Brave flags for hardware video decoding. AMD needs VaapiIgnoreDriverChecks because Mesa's
// VA driver is not on Chromium's allow list; Intel keeps the plain decoder (libva picks iHD or i965 by itself).
func hwDecodeArgs(vendor string) []string {
	feat := "--enable-features=VaapiVideoDecoder"
	if vendor == vendorAMD {
		feat += ",VaapiIgnoreDriverChecks"
	}
	return []string{feat, "--ignore-gpu-blocklist"}
}
