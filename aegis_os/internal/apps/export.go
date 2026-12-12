package apps

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"aegis/internal/arcade"
	"aegis/internal/state"
)

// BundleVersion is the aegis_bundle.json format written by ExportBundle. Version 1 bundles (no version field,
// no file list) still import; a version 2 bundle carries a size and SHA-256 for every file it ships.
const BundleVersion = 2

// BundleFile is one file of a bundle with the checksum that import verifies.
type BundleFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Wi-Fi export modes. Passwords are never exported unless the caller asks for WiFiFull on a trusted channel.
const (
	WiFiNone  = ""      // no networks
	WiFiNames = "names" // network names only; the importer asks the user to type the password again
	WiFiFull  = "full"  // names and passwords
)

// ListSavedWiFi returns the networks saved on this device. aegisd sets it; when nil, Wi-Fi is not exported.
var ListSavedWiFi func() ([]BundleWiFi, error)

// ExportOptions selects what ExportBundle writes.
type ExportOptions struct {
	StatePath string
	Repo      *arcade.Repository // nil: no BIOS, ROMs or covers
	Name      string
	BIOS      bool
	ROMs      bool
	Covers    bool
	WiFiMode  string
}

// ExportReport summarizes one export.
type ExportReport struct {
	Files    int      `json:"files"`
	Bytes    int64    `json:"bytes"`
	Apps     int      `json:"apps"`
	Skipped  []string `json:"skipped,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

type exporter struct {
	zw    *zip.Writer
	man   BundleManifest
	rep   ExportReport
	names map[string]bool
}

func storedExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".zip", ".7z", ".rar", ".gz", ".png", ".jpg", ".jpeg", ".chd", ".tcz", ".ogg", ".mp3", ".cso", ".pbp", ".squashfs":
		return true
	}
	return false
}

// addFile copies disk into the zip as zipName and records its size and SHA-256.
func (e *exporter) addFile(zipName, disk string) error {
	if e.names[zipName] {
		return nil
	}
	f, err := os.Open(disk)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	method := zip.Deflate
	if storedExt(disk) {
		method = zip.Store
	}
	w, err := e.zw.CreateHeader(&zip.FileHeader{Name: zipName, Method: method, Modified: info.ModTime()})
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), f)
	if err != nil {
		return err
	}
	e.names[zipName] = true
	e.man.Files = append(e.man.Files, BundleFile{Path: zipName, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))})
	e.rep.Files++
	e.rep.Bytes += n
	return nil
}

func (e *exporter) skip(format string, args ...any) {
	if len(e.rep.Skipped) < maxBundleErrors {
		e.rep.Skipped = append(e.rep.Skipped, fmt.Sprintf(format, args...))
	}
}

// addTree adds every file under root as prefix/<relative path>. skip may veto a file.
func (e *exporter) addTree(root, prefix string, veto func(rel, name string) bool) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p != root {
				e.skip("%s: %v", filepath.Base(p), err)
			}
			return nil
		}
		if d.IsDir() {
			if p != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".part") || strings.HasSuffix(name, ".tmp") {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if veto != nil && veto(rel, name) {
			return nil
		}
		if err := e.addFile(path.Join(prefix, rel), p); err != nil {
			e.skip("%s: %v", rel, err)
		}
		return nil
	})
}

// exportConfig turns the saved state into the settings section of a bundle.
func exportConfig(st state.State) *BundleConfig {
	hdmi, fps := st.SwitchHDMI720p, st.UnlimitedRetroFPS
	cfg := &BundleConfig{
		UITheme:           st.UITheme,
		UIScalePct:        st.UIScalePct,
		OSKMode:           st.OSKMode,
		CursorMode:        st.CursorMode,
		CursorSpeed:       st.CursorSpeed,
		SwitchHDMI720p:    &hdmi,
		UnlimitedRetroFPS: &fps,
		AppOrder:          st.AppOrder,
		CoreOverrides:     st.CoreOverrides,
	}
	valid, _ := validateBundleConfig(cfg)
	return &valid
}

// ExportBundle writes a version 2 bundle (a zip) to w: settings, apps, wallpapers and, when asked, BIOS, ROMs and
// covers. The manifest is written last because it lists the checksum of everything before it.
func ExportBundle(w io.Writer, o ExportOptions) (ExportReport, error) {
	e := &exporter{zw: zip.NewWriter(w), names: map[string]bool{}}
	st := state.Load(o.StatePath)
	name := strings.TrimSpace(o.Name)
	if name == "" {
		name = "Aegis OS"
	}
	e.man = BundleManifest{Name: name, Version: BundleVersion, Created: time.Now().UTC().Format(time.RFC3339)}
	e.man.Config = exportConfig(st)

	// Apps
	localDir := localAppsDirFor(o.StatePath)
	for _, c := range st.CustomApps {
		if !strings.EqualFold(c.Kind, "native") {
			if strings.TrimSpace(c.URL) == "" {
				e.skip("app %s: sin direccion", c.Name)
				continue
			}
			e.man.Apps = append(e.man.Apps, ManifestAppEntry{Name: c.Name, Kind: webKind(c.Kind), URL: c.URL, Color: c.ColorHex, Widevine720p: c.Widevine720p})
			e.rep.Apps++
			continue
		}
		entry := ManifestAppEntry{Name: c.Name, Kind: "native", Color: c.ColorHex}
		switch {
		case c.Tag == "TCZ":
			pkg := filepath.Base(c.ExecPath)
			entry.Package = pkg
			if n := e.addTczWithDeps(pkg); n > 0 {
				entry.Package = "apps/" + pkg + ".tcz"
			}
		case strings.HasPrefix(filepath.Clean(c.ExecPath), filepath.Clean(localDir)+string(filepath.Separator)):
			if err := e.addFile("apps/"+filepath.Base(c.ExecPath), c.ExecPath); err != nil {
				e.skip("app %s: %v", c.Name, err)
				continue
			}
			entry.Package = "apps/" + filepath.Base(c.ExecPath)
		default:
			e.skip("app %s: el programa %s no esta en la carpeta de apps locales", c.Name, c.ExecPath)
			continue
		}
		e.man.Apps = append(e.man.Apps, entry)
		e.rep.Apps++
	}

	// Wallpapers
	for _, wp := range []struct{ src, zipName string }{{st.BgStreaming, "wallpapers/streaming.png"}, {st.BgArcade, "wallpapers/arcade.png"}} {
		if wp.src == "" {
			continue
		}
		if err := e.addFile(wp.zipName, wp.src); err != nil {
			e.skip("fondo %s: %v", filepath.Base(wp.src), err)
			continue
		}
		if e.man.Config.Wallpapers == nil {
			e.man.Config.Wallpapers = &BundleWallpapers{}
		}
		if strings.Contains(wp.zipName, "streaming") {
			e.man.Config.Wallpapers.Streaming = wp.zipName
		} else {
			e.man.Config.Wallpapers.Arcade = wp.zipName
		}
	}
	// Per-console backgrounds.
	for key, src := range ListSystemBackdrops(o.StatePath) {
		zipName := "wallpapers/systems/" + key + ".png"
		if err := e.addFile(zipName, src); err != nil {
			e.skip("fondo de %s: %v", key, err)
			continue
		}
		if e.man.Config.Wallpapers == nil {
			e.man.Config.Wallpapers = &BundleWallpapers{}
		}
		if e.man.Config.Wallpapers.Systems == nil {
			e.man.Config.Wallpapers.Systems = map[string]string{}
		}
		e.man.Config.Wallpapers.Systems[key] = zipName
	}

	// Pad settings (own mappings, swap A/B, player order).
	if pp := padsPathFor(o.StatePath); pp != "" {
		if info, err := os.Stat(pp); err == nil && !info.IsDir() {
			switch {
			case info.Size() > maxPadsFile:
				e.skip("mandos: pads.json pesa mas de 256 KB")
			default:
				if err := e.addFile(bundlePadsRel, pp); err != nil {
					e.skip("mandos: %v", err)
				} else {
					e.man.PadsFile = bundlePadsRel
				}
			}
		}
	}

	// Wi-Fi
	if o.WiFiMode == WiFiNames || o.WiFiMode == WiFiFull {
		if ListSavedWiFi == nil {
			e.rep.Warnings = append(e.rep.Warnings, "este equipo no puede leer sus redes Wi-Fi guardadas")
		} else if nets, err := ListSavedWiFi(); err != nil {
			e.rep.Warnings = append(e.rep.Warnings, "no se pudieron leer las redes Wi-Fi: "+err.Error())
		} else {
			for _, n := range nets {
				if o.WiFiMode == WiFiNames {
					n.Secured = n.Secured || n.PSK != ""
					n.PSK = ""
				}
				e.man.Config.WiFi = append(e.man.Config.WiFi, n)
			}
		}
	}

	// BIOS, ROMs and covers
	if o.Repo != nil {
		if o.BIOS {
			e.man.BiosDir = "bios"
			root := o.Repo.BiosDir()
			e.addTree(root, "bios", func(rel, name string) bool {
				// Copies the importer recreates by itself.
				first, _, nested := strings.Cut(rel, "/")
				if nested && (first == "fbneo" || first == "mame2003-plus") {
					if _, err := os.Stat(filepath.Join(root, name)); err == nil {
						return true
					}
				}
				return false
			})
		}
		if o.ROMs {
			e.man.RomsDir = "roms"
			e.addTree(o.Repo.RomsDir(), "roms", func(rel, name string) bool {
				low := strings.ToLower(name)
				return strings.Contains(rel, "/") && (arcade.IsBiosFileName(low))
			})
		}
		if o.Covers {
			e.man.CoversDir = "covers"
			e.addTree(o.Repo.CoversDir(), "covers", nil)
		}
	}

	sort.Slice(e.man.Files, func(i, j int) bool { return e.man.Files[i].Path < e.man.Files[j].Path })
	raw, err := json.MarshalIndent(e.man, "", "  ")
	if err != nil {
		return e.rep, err
	}
	mw, err := e.zw.Create("aegis_bundle.json")
	if err != nil {
		return e.rep, err
	}
	if _, err := mw.Write(append(raw, '\n')); err != nil {
		return e.rep, err
	}
	return e.rep, e.zw.Close()
}

// addTczWithDeps copies pkg.tcz from the extensions folder with its .dep, .md5.txt and dependencies.
// It returns how many .tcz files were added (0 when the package is not stored on this disk).
func (e *exporter) addTczWithDeps(pkg string) int {
	optional := filepath.Join(tceDir(), "optional")
	count := 0
	visited := map[string]bool{}
	var add func(name string, depth int)
	add = func(name string, depth int) {
		name = strings.TrimSuffix(name, ".tcz")
		if visited[name] || depth > 8 {
			return
		}
		visited[name] = true
		base := filepath.Join(optional, name+".tcz")
		if _, err := os.Stat(base); err != nil {
			return
		}
		for _, suffix := range []string{"", ".dep", ".md5.txt"} {
			if _, err := os.Stat(base + suffix); err == nil {
				if err := e.addFile("apps/"+name+".tcz"+suffix, base+suffix); err != nil {
					e.skip("%s: %v", name+".tcz"+suffix, err)
				}
			}
		}
		count++
		if dep, err := os.ReadFile(base + ".dep"); err == nil {
			for _, l := range strings.Split(string(dep), "\n") {
				if d := strings.TrimSpace(l); d != "" {
					add(d, depth+1)
				}
			}
		}
	}
	add(pkg, 0)
	return count
}

// localAppsDirFor returns the folder where bundle apps are copied to.
func localAppsDirFor(statePath string) string {
	return filepath.Join(dataDirFor(statePath), "local_apps")
}

// dataDirFor is the folder for user data of this state file: the system data folder for the real state file,
// the folder next to the state file otherwise (tests and custom paths).
func dataDirFor(statePath string) string {
	if d := state.DataDir(); d != "" && statePath == state.StatePath() {
		return d
	}
	return filepath.Dir(statePath)
}

// verifyBundleFiles checks the files of a version 2 bundle whose path starts with one of prefixes against the
// sizes and SHA-256 sums in the manifest. It returns one message per file that is missing or does not match.
func verifyBundleFiles(rootDir string, files []BundleFile, prefixes ...string) []string {
	var bad []string
	for _, f := range files {
		match := len(prefixes) == 0
		for _, p := range prefixes {
			if strings.HasPrefix(f.Path, p) {
				match = true
			}
		}
		if !match {
			continue
		}
		disk, ok := arcade.SafeJoin(rootDir, f.Path)
		if !ok {
			bad = append(bad, f.Path+": ruta no permitida")
			continue
		}
		info, err := os.Stat(disk)
		if err != nil {
			bad = append(bad, f.Path+": falta en el paquete")
			continue
		}
		if info.Size() != f.Size {
			bad = append(bad, fmt.Sprintf("%s: tamano distinto (%d en lugar de %d)", f.Path, info.Size(), f.Size))
			continue
		}
		fh, err := os.Open(disk)
		if err != nil {
			bad = append(bad, f.Path+": "+err.Error())
			continue
		}
		h := sha256.New()
		_, cerr := io.Copy(h, fh)
		_ = fh.Close()
		if cerr != nil {
			bad = append(bad, f.Path+": "+cerr.Error())
		} else if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), f.SHA256) {
			bad = append(bad, f.Path+": el contenido no coincide con la suma de control (archivo danado)")
		}
		if len(bad) >= maxBundleErrors {
			break
		}
	}
	return bad
}

// ReadSavedWiFi lists the networks saved in a wpa_supplicant.conf file.
func ReadSavedWiFi(confPath string) ([]BundleWiFi, error) {
	raw, err := os.ReadFile(confPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return parseWPAConf(string(raw)), nil
}

// parseWPAConf extracts ssid and passphrase from network={...} blocks. A 64-digit hex key cannot be re-entered as a
// passphrase, so such a network is exported as secured without a password.
func parseWPAConf(raw string) []BundleWiFi {
	var out []BundleWiFi
	inBlock := false
	var cur BundleWiFi
	open := false
	flush := func() {
		if cur.SSID != "" {
			cur.Secured = cur.Secured || cur.PSK != ""
			out = append(out, cur)
		}
		cur = BundleWiFi{}
		open = false
	}
	for _, line := range strings.Split(raw, "\n") {
		l := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(l, "network={"):
			inBlock = true
			cur = BundleWiFi{}
			open = false
		case l == "}" && inBlock:
			if open {
				cur.Secured = false
			}
			flush()
			inBlock = false
		case inBlock:
			k, v, ok := strings.Cut(l, "=")
			if !ok {
				continue
			}
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			switch k {
			case "ssid":
				cur.SSID = strings.Trim(v, `"`)
			case "psk":
				if strings.HasPrefix(v, `"`) {
					cur.PSK = strings.Trim(v, `"`)
				} else {
					cur.Secured = true
				}
			case "key_mgmt":
				open = strings.EqualFold(v, "NONE")
			}
		}
	}
	return out
}

// BundleRepo is the arcade repository ExportBundle reads BIOS, ROMs and covers from. aegisd sets it.
var BundleRepo *arcade.Repository

// ParseExportFlags reads a comma separated option list ("bios,roms,covers,wifi_names") into o.
// wifi_full (passwords included) is only honored when allowPasswords is true, which callers use for trusted local
// channels only.
func ParseExportFlags(flags string, o ExportOptions, allowPasswords bool) ExportOptions {
	for _, f := range strings.Split(strings.ToLower(flags), ",") {
		switch strings.TrimSpace(f) {
		case "bios":
			o.BIOS = true
		case "roms":
			o.ROMs = true
		case "covers":
			o.Covers = true
		case "wifi_names":
			if o.WiFiMode != WiFiFull {
				o.WiFiMode = WiFiNames
			}
		case "wifi_full":
			if allowPasswords {
				o.WiFiMode = WiFiFull
			} else if o.WiFiMode == WiFiNone {
				o.WiFiMode = WiFiNames
			}
		}
	}
	return o
}

// ExportBundleToPath writes a bundle to dest: a .zip file name, or a folder (a dated name is chosen). The file is
// written under a temporary name and renamed when complete, so a full disk never leaves a broken bundle behind.
func ExportBundleToPath(dest string, o ExportOptions) (ExportReport, string, error) {
	dest = strings.TrimSpace(dest)
	if dest == "" {
		return ExportReport{}, "", fmt.Errorf("empty_path")
	}
	file := dest
	if info, err := os.Stat(dest); (err == nil && info.IsDir()) || !strings.HasSuffix(strings.ToLower(dest), ".zip") {
		if err := os.MkdirAll(dest, 0o755); err != nil {
			return ExportReport{}, "", err
		}
		file = filepath.Join(dest, "aegis_bundle_"+time.Now().Format("20060102-1504")+".zip")
	}
	tmp := file + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return ExportReport{}, "", err
	}
	rep, err := ExportBundle(f, o)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return rep, "", err
	}
	if err := os.Rename(tmp, file); err != nil {
		_ = os.Remove(tmp)
		return rep, "", err
	}
	return rep, file, nil
}
