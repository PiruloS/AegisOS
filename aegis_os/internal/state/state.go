// Package state manages Aegis OS persistent state and system metrics on Tiny Core Linux.
package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// RecentGame tracks recently launched arcade titles.
type RecentGame struct {
	System string `json:"system"`
	File   string `json:"file"`
	Title  string `json:"title"`
}

// CustomWebApp describes a user-installed web app, manifest app, or native app/AppImage.
type CustomWebApp struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Short    string `json:"short"`
	Tag      string `json:"tag"`
	ColorHex string `json:"color"`
	URL      string `json:"url"`
	Kind     string `json:"kind,omitempty"` // webapp (default) | youtube | native
	// Widevine720p asks the launcher to switch the HDMI output to 720p for this app (Widevine L3 streaming sites).
	Widevine720p bool   `json:"widevine_720p,omitempty"`
	ExecPath     string `json:"exec_path,omitempty"` // local binary / AppImage / tcz command
	IconPath     string `json:"icon_path,omitempty"`
}

// State represents persisted boot and session metadata stored in state.json.
type State struct {
	Boots             int          `json:"boots"`
	Restored          bool         `json:"restored"`
	LastBoot          string       `json:"last_boot"`
	Favorites         []string     `json:"favorites,omitempty"`
	RecentGames       []RecentGame `json:"recent_games,omitempty"`
	SwitchHDMI720p    bool         `json:"switch_hdmi_720p"`
	UnlimitedRetroFPS bool         `json:"unlimited_retro_fps"`
	CursorMode        string       `json:"cursor_mode,omitempty"`
	CursorSpeed       int          `json:"cursor_speed,omitempty"`
	UITheme           string       `json:"ui_theme,omitempty"`
	CustomTheme       *ThemeColors `json:"custom_theme,omitempty"`
	// PadMap holds the buttons a user chose for the TV menus: accept, back, mode, menu (SDL button numbers).
	// Missing keys use the defaults of the TV (0, 1, 3, 6).
	PadMap map[string]int `json:"pad_map,omitempty"`
	// ScreenOffMin is the idle time before the screen turns off (nil = default 15 min, 0 = never).
	ScreenOffMin *int `json:"screen_off_min,omitempty"`
	// Power is the energy choices of wave 7 (nil = all defaults: never power off, CPU profile untouched, no Wake-on-LAN).
	Power *PowerPrefs `json:"power,omitempty"`
	// BgPerSystem gives each console its own arcade background (nil = on, the default).
	BgPerSystem *bool `json:"bg_per_system,omitempty"`
	// Lang is the interface language: "es" (default) or "en".
	Lang         string   `json:"lang,omitempty"`
	ShowQRHome   bool     `json:"show_qr_home"`
	ShowTopClock bool     `json:"show_top_clock"`
	ShowAppTags  bool     `json:"show_app_tags"`
	HiddenApps   []string `json:"hidden_apps,omitempty"`
	UIScalePct   int      `json:"ui_scale_pct,omitempty"`
	// UIOverscan is the safe margin in percent (0 to 15) the TV keeps free on every side, for screens that cut the edges.
	UIOverscan      int               `json:"ui_overscan,omitempty"`
	Resolution      string            `json:"resolution,omitempty"`
	ExtraArcadeDirs []string          `json:"extra_arcade_dirs,omitempty"`
	AudioDevice     string            `json:"audio_device,omitempty"`
	AudioInDevice   string            `json:"audio_in_device,omitempty"` // 0.9.1: chosen microphone
	AudioInVolume   int               `json:"audio_in_volume,omitempty"` // 0.9.1: 0 = not set (shortcut: a saved 0 is not kept)
	AppOrder        []string          `json:"app_order,omitempty"`
	CustomApps      []CustomWebApp    `json:"custom_apps,omitempty"`
	BgStreaming     string            `json:"bg_streaming,omitempty"`
	BgArcade        string            `json:"bg_arcade,omitempty"`
	SetupDone       bool              `json:"setup_done"`
	OSKMode         string            `json:"osk_mode,omitempty"`
	CoreOverrides   map[string]string `json:"core_overrides,omitempty"`
	// RequirePIN makes the web pages and the phone remote ask for the pairing PIN. Off by default.
	RequirePIN bool `json:"require_pin"`
	// DisplayMode is the confirmed screen arrangement (primary_only, duplicate, extend, secondary_only).
	DisplayMode string `json:"display_mode,omitempty"`
	// DisplayResolutions maps an output name to its confirmed resolution ("1920x1080" or "1920x1080@60.00").
	DisplayResolutions map[string]string `json:"display_resolutions,omitempty"`
}

// SysInfo holds lightweight Linux memory and uptime readings.
type SysInfo struct {
	Arch       string `json:"arch"`
	MemTotalMB int    `json:"mem_total_mb"`
	MemFreeMB  int    `json:"mem_free_mb"`
	UptimeSec  int64  `json:"uptime_s"`
}

// StateDir returns AEGIS_STATE_DIR or ~/.aegis.
func StateDir() string {
	if v := os.Getenv("AEGIS_STATE_DIR"); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "/home/tc/.aegis"
	}
	return filepath.Join(home, ".aegis")
}

// StatePath returns the default full path to state.json.
func StatePath() string {
	return filepath.Join(StateDir(), "state.json")
}

// DataDir resolves persistent partition root (AEGIS_DATA_DIR, /etc/sysconfig/tcedir parent, or /mnt/sda1).
func DataDir() string {
	if v := os.Getenv("AEGIS_DATA_DIR"); v != "" {
		return v
	}
	if link, err := os.Readlink("/etc/sysconfig/tcedir"); err == nil && link != "" {
		if !filepath.IsAbs(link) {
			link = filepath.Clean(filepath.Join("/etc/sysconfig", link))
		}
		parent := filepath.Dir(link)
		if info, err := os.Stat(parent); err == nil && info.IsDir() {
			return parent
		}
	}
	return "/mnt/sda1"
}

func defaultState() State {
	return State{
		CursorMode:   "auto",
		CursorSpeed:  3,
		UITheme:      "aegis",
		ShowQRHome:   true,
		ShowTopClock: true,
		ShowAppTags:  true,
		UIScalePct:   100,
		OSKMode:      "auto",
	}
}

func normalizeOSKMode(m string) string {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "always", "off", "auto":
		return strings.ToLower(strings.TrimSpace(m))
	default:
		return "auto"
	}
}

func normalizeTheme(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "emerald", "amber", "mono", "aegis", "custom":
		return strings.ToLower(strings.TrimSpace(t))
	default:
		return "aegis"
	}
}

// Interface size: any step of 5 between 80 and 130 percent (old saves used 85, 100 and 115; they stay valid).
const (
	MinScalePct  = 80
	MaxScalePct  = 130
	StepScalePct = 5
)

// normalizeScalePct keeps p inside 80..130 and rounds it to the nearest step of 5.
func normalizeScalePct(p int) int {
	if p < MinScalePct {
		p = MinScalePct
	}
	if p > MaxScalePct {
		p = MaxScalePct
	}
	return ((p + StepScalePct/2) / StepScalePct) * StepScalePct
}

// Load reads State from path, returning defaultState if missing or invalid.
func Load(path string) State {
	if path == "" {
		path = StatePath()
	}
	info, statErr := os.Stat(path)
	if statErr == nil {
		if st, ok := cacheGet(path, info); ok {
			return st
		}
	}
	raw, err := os.ReadFile(path)
	fromBak := false
	if err != nil {
		// R3 (B-3): state.json missing (cut between steps) but the last good copy is there: use it, not the defaults.
		raw, err = os.ReadFile(path + ".bak")
		if err != nil || !json.Valid(raw) {
			return defaultState()
		}
		fromBak = true
	}
	st := defaultState()
	if err := json.Unmarshal(raw, &st); err != nil {
		// Corrupt state.json: use the last good copy instead of dropping every setting.
		st = defaultState()
		bak, berr := os.ReadFile(path + ".bak")
		if berr != nil || json.Unmarshal(bak, &st) != nil {
			return defaultState()
		}
	}
	st.UITheme = normalizeTheme(st.UITheme)
	if st.UITheme == "custom" && st.CustomTheme == nil {
		st.UITheme = "aegis"
	}
	if st.UIScalePct == 0 {
		st.UIScalePct = 100
	} else {
		st.UIScalePct = normalizeScalePct(st.UIScalePct)
	}
	if st.CursorMode == "" {
		st.CursorMode = "auto"
	}
	if st.CursorSpeed < 1 || st.CursorSpeed > 5 {
		st.CursorSpeed = 3
	}
	st.OSKMode = normalizeOSKMode(st.OSKMode)
	if !fromBak && statErr == nil {
		cachePut(path, info, st)
	}
	return st
}

// Cache of the last parsed state.json, keyed by path, ModTime and size (one os.Stat per Load instead of read + parse).
// shortcut: two different writes with the same size inside one ModTime tick look equal; SaveAtomic drops the cache.
var stateCache struct {
	mu    sync.Mutex
	path  string
	mtime time.Time
	size  int64
	st    State
	ok    bool
}

func cacheGet(path string, info os.FileInfo) (State, bool) {
	stateCache.mu.Lock()
	defer stateCache.mu.Unlock()
	if stateCache.ok && stateCache.path == path && stateCache.size == info.Size() && stateCache.mtime.Equal(info.ModTime()) {
		return cloneState(stateCache.st), true
	}
	return State{}, false
}

func cachePut(path string, info os.FileInfo, st State) {
	stateCache.mu.Lock()
	stateCache.path, stateCache.mtime, stateCache.size = path, info.ModTime(), info.Size()
	stateCache.st, stateCache.ok = cloneState(st), true
	stateCache.mu.Unlock()
}

// cloneState copies every slice, map and pointer so callers can edit what Load returns.
func cloneState(s State) State {
	s.Favorites = append([]string(nil), s.Favorites...)
	s.RecentGames = append([]RecentGame(nil), s.RecentGames...)
	s.HiddenApps = append([]string(nil), s.HiddenApps...)
	s.ExtraArcadeDirs = append([]string(nil), s.ExtraArcadeDirs...)
	s.AppOrder = append([]string(nil), s.AppOrder...)
	s.CustomApps = append([]CustomWebApp(nil), s.CustomApps...)
	if s.CustomTheme != nil {
		t := *s.CustomTheme
		s.CustomTheme = &t
	}
	if s.ScreenOffMin != nil {
		v := *s.ScreenOffMin
		s.ScreenOffMin = &v
	}
	if s.Power != nil {
		v := *s.Power
		s.Power = &v
	}
	if s.BgPerSystem != nil {
		v := *s.BgPerSystem
		s.BgPerSystem = &v
	}
	if s.PadMap != nil {
		m := make(map[string]int, len(s.PadMap))
		for k, v := range s.PadMap {
			m[k] = v
		}
		s.PadMap = m
	}
	for _, mp := range []*map[string]string{&s.CoreOverrides, &s.DisplayResolutions} {
		if *mp != nil {
			m := make(map[string]string, len(*mp))
			for k, v := range *mp {
				m[k] = v
			}
			*mp = m
		}
	}
	return s
}

var (
	saveMu sync.Mutex // one writer at a time: the temp file name is shared
	rmwMu  sync.Mutex // a setter's Load + change + SaveAtomic must not interleave with another setter
)

var lastSaveErr atomic.Value // string; "" after a good save

// recordSaveErr remembers (and logs) a failed save. The setters keep their signatures, so callers that
// must tell the user ("could not save") read LastSaveError right after a setter.
func recordSaveErr(path string, err error) {
	if err == nil {
		lastSaveErr.Store("")
		return
	}
	lastSaveErr.Store(err.Error())
	fmt.Fprintf(os.Stderr, "state: save %s failed: %v\n", path, err)
}

// LastSaveError returns the error of the most recent SaveAtomic, or nil if it worked.
func LastSaveError() error {
	if s, _ := lastSaveErr.Load().(string); s != "" {
		return errors.New(s)
	}
	return nil
}

// syncDir flushes a folder so the rename survives a power cut. Errors are ignored: Windows cannot open a folder.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

// SaveAtomic writes State atomically to path using a temp file and rename.
func SaveAtomic(st State, path string) (err error) {
	defer func() { recordSaveErr(path, err) }()
	if path == "" {
		path = StatePath()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	saveMu.Lock()
	defer saveMu.Unlock()
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(payload); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	// fsync before rename: a power cut must not leave an empty state.json.
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	// Keep the last good file as path.bak (hard-link-free copy); Load falls back to it if state.json is corrupt.
	if old, err := os.ReadFile(path); err == nil && json.Valid(old) {
		// R3 (B-3): atomic .bak (tmp + rename), so a cut cannot leave a truncated safety copy.
		if werr := os.WriteFile(path+".bak.tmp", old, 0o644); werr == nil {
			if rerr := os.Rename(path+".bak.tmp", path+".bak"); rerr != nil {
				os.Remove(path + ".bak.tmp")
			}
		}
	}
	if err := renameRetry(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	syncDir(filepath.Dir(path))
	stateCache.mu.Lock()
	stateCache.ok = false
	stateCache.mu.Unlock()
	return nil
}

// BumpBootCounter increments Boots, marks Restored if Boots > 0, and saves atomically.
func BumpBootCounter(path string) (State, error) {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	restored := st.Boots > 0
	st.Boots++
	st.Restored = restored
	st.LastBoot = time.Now().Format("2006-01-02 15:04:05")
	if err := SaveAtomic(st, path); err != nil {
		return st, err
	}
	return st, nil
}

// ToggleFavorite adds or removes "system:file" from Favorites and persists state.
func ToggleFavorite(path, system, file string) (bool, State) {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	key := strings.ToLower(strings.TrimSpace(system)) + ":" + strings.TrimSpace(file)
	var next []string
	removed := false
	for _, f := range st.Favorites {
		if f == key {
			removed = true
			continue
		}
		next = append(next, f)
	}
	if !removed {
		next = append([]string{key}, next...)
	}
	st.Favorites = next
	_ = SaveAtomic(st, path)
	return !removed, st
}

// RecordRecentGame prepends a game to RecentGames (max 6) and persists state.
func RecordRecentGame(path, system, file, title string) State {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	sys := strings.ToLower(strings.TrimSpace(system))
	fn := strings.TrimSpace(file)
	next := []RecentGame{{System: sys, File: fn, Title: title}}
	for _, r := range st.RecentGames {
		if r.System == sys && r.File == fn {
			continue
		}
		next = append(next, r)
		if len(next) >= 6 {
			break
		}
	}
	st.RecentGames = next
	_ = SaveAtomic(st, path)
	return st
}

// SetHDMI720p updates the SwitchHDMI720p preference and persists state.
func SetHDMI720p(path string, enabled bool) State {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	st.SwitchHDMI720p = enabled
	_ = SaveAtomic(st, path)
	return st
}

// SetLimitRetroFPS controls whether RetroArch caps framerate to native ROM speed (~60 Hz).
func SetLimitRetroFPS(path string, limitEnabled bool) State {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	st.UnlimitedRetroFPS = !limitEnabled
	_ = SaveAtomic(st, path)
	return st
}

// SetCursorPrefs updates virtual cursor visibility (auto|always|hidden) and gyro speed (1..5).
func SetCursorPrefs(path, mode string, speed int) State {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "always", "hidden", "auto":
		st.CursorMode = strings.ToLower(strings.TrimSpace(mode))
	}
	if speed > 0 {
		if speed < 1 {
			speed = 1
		}
		if speed > 5 {
			speed = 5
		}
		st.CursorSpeed = speed
	}
	_ = SaveAtomic(st, path)
	return st
}

// SetUIPrefs updates theme, home visibility toggles, UI scale percentage, and display resolution.
func SetUIPrefs(path, theme string, showQR, showClock, showTags *bool, scalePct int, resolution string) State {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	if strings.TrimSpace(theme) != "" {
		st.UITheme = normalizeTheme(theme)
		if st.UITheme == "custom" && st.CustomTheme == nil {
			st.UITheme = "aegis"
		}
	}
	if showQR != nil {
		st.ShowQRHome = *showQR
	}
	if showClock != nil {
		st.ShowTopClock = *showClock
	}
	if showTags != nil {
		st.ShowAppTags = *showTags
	}
	if scalePct > 0 {
		st.UIScalePct = normalizeScalePct(scalePct)
	}
	res := strings.TrimSpace(resolution)
	if res == "auto" {
		st.Resolution = ""
	} else if res != "" {
		st.Resolution = res
	}
	_ = SaveAtomic(st, path)
	return st
}

// AddExtraArcadeDir registers an extra disk ROM root in ExtraArcadeDirs without duplicates.
func AddExtraArcadeDir(path, dir string) State {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	clean := filepath.Clean(strings.TrimSpace(dir))
	if clean == "" || clean == "." {
		return st
	}
	for _, existing := range st.ExtraArcadeDirs {
		if filepath.Clean(existing) == clean {
			return st
		}
	}
	st.ExtraArcadeDirs = append(st.ExtraArcadeDirs, clean)
	_ = SaveAtomic(st, path)
	return st
}

// ToggleHiddenApp hides or shows an app ID from the home dock while keeping it in customization.
func ToggleHiddenApp(path, appID string) (bool, State) {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	id := strings.ToLower(strings.TrimSpace(appID))
	if id == "" {
		return false, st
	}
	var next []string
	found := false
	for _, h := range st.HiddenApps {
		if strings.ToLower(strings.TrimSpace(h)) == id {
			found = true
			continue
		}
		next = append(next, h)
	}
	if !found {
		next = append(next, id)
	}
	st.HiddenApps = next
	_ = SaveAtomic(st, path)
	return !found, st
}

// SetWallpaperPreset updates Streaming or Arcade wallpaper to default, solid OLED black, gradient, or custom path.
func SetWallpaperPreset(path, target, preset string) State {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	val := strings.TrimSpace(preset)
	if val == "default" {
		val = ""
	}
	switch strings.ToLower(strings.TrimSpace(target)) {
	case "arcade":
		st.BgArcade = val
	case "streaming":
		st.BgStreaming = val
	default:
		st.BgStreaming = val
		st.BgArcade = val
	}
	_ = SaveAtomic(st, path)
	return st
}

// SaveAppOrder persists customized app ordering on the Streaming dock & All Apps view.
func SaveAppOrder(path string, order []string) State {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	st.AppOrder = order
	_ = SaveAtomic(st, path)
	return st
}

// AddCustomApp appends or replaces a user-defined web app shortcut in State.
func AddCustomApp(path string, app CustomWebApp) State {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	var next []CustomWebApp
	for _, c := range st.CustomApps {
		if c.ID == app.ID {
			continue
		}
		next = append(next, c)
	}
	next = append(next, app)
	st.CustomApps = next
	_ = SaveAtomic(st, path)
	return st
}

// RemoveCustomApp removes a user-defined web app shortcut and cleans AppOrder.
func RemoveCustomApp(path, id string) State {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	var next []CustomWebApp
	for _, c := range st.CustomApps {
		if c.ID != id {
			next = append(next, c)
		}
	}
	st.CustomApps = next
	var nextOrder []string
	for _, oid := range st.AppOrder {
		if oid != id {
			nextOrder = append(nextOrder, oid)
		}
	}
	st.AppOrder = nextOrder
	_ = SaveAtomic(st, path)
	return st
}

// SetWallpapers updates custom background image paths for Streaming and/or Arcade.
func SetWallpapers(path, bgStreaming, bgArcade string, clearStream, clearArcade bool) State {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	if clearStream {
		st.BgStreaming = ""
	} else if bgStreaming != "" {
		st.BgStreaming = bgStreaming
	}
	if clearArcade {
		st.BgArcade = ""
	} else if bgArcade != "" {
		st.BgArcade = bgArcade
	}
	_ = SaveAtomic(st, path)
	return st
}

// SetSetupDone updates first-boot wizard completion flag and persists state.
func SetSetupDone(path string, done bool) State {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	st.SetupDone = done
	_ = SaveAtomic(st, path)
	return st
}

// SetOSKMode updates on-screen keyboard preference ("auto", "always", "off") and persists state.
func SetOSKMode(path, mode string) State {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	st.OSKMode = normalizeOSKMode(mode)
	_ = SaveAtomic(st, path)
	return st
}

// SetRequirePIN turns the PIN requirement of the web pages and the remote on or off (off by default).
func SetRequirePIN(path string, on bool) State {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	st.RequirePIN = on
	_ = SaveAtomic(st, path)
	return st
}

// CoreOverrideKey returns canonical lookup key for per-ROM libretro core overrides.
func CoreOverrideKey(system, file string) string {
	return strings.ToLower(strings.TrimSpace(system)) + ":" + strings.ToLower(strings.TrimSpace(file))
}

// CoreOverrideFor returns any stored libretro core override for (system, file).
func CoreOverrideFor(st State, system, file string) string {
	if len(st.CoreOverrides) == 0 {
		return ""
	}
	return st.CoreOverrides[CoreOverrideKey(system, file)]
}

// SetCoreOverride persists or clears ("auto" / "") a manual libretro core override for a ROM.
func SetCoreOverride(path, system, file, core string) State {
	rmwMu.Lock()
	defer rmwMu.Unlock()
	st := Load(path)
	k := CoreOverrideKey(system, file)
	if strings.TrimSpace(system) == "" || strings.TrimSpace(file) == "" {
		return st
	}
	c := strings.TrimSpace(core)
	if c == "" || strings.EqualFold(c, "auto") {
		if st.CoreOverrides != nil {
			delete(st.CoreOverrides, k)
		}
	} else {
		if st.CoreOverrides == nil {
			st.CoreOverrides = make(map[string]string)
		}
		st.CoreOverrides[k] = c
	}
	_ = SaveAtomic(st, path)
	return st
}

// PersistBackup runs Tiny Core filetool.sh -b if available on the host system, waiting for it (60 s limit).
// Only one backup runs at a time. Settings changes should call RequestBackup instead.
func PersistBackup() bool {
	backupRun.Lock()
	defer backupRun.Unlock()
	tools := []string{"/usr/bin/filetool.sh", "/usr/local/bin/filetool.sh"}
	for _, tool := range tools {
		if _, err := os.Stat(tool); err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		var cmd *exec.Cmd
		if os.Geteuid() == 0 {
			cmd = exec.CommandContext(ctx, tool, "-b")
		} else {
			cmd = exec.CommandContext(ctx, "sudo", tool, "-b")
		}
		err := cmd.Run()
		cancel()
		if err == nil {
			return true
		}
		log.Printf("state: filetool -b: %v", err)
	}
	return false
}

var backupRun sync.Mutex

// backupDelay is how long RequestBackup waits without new requests before it runs one backup.
var backupDelay = 3 * time.Second

var backupPending atomic.Bool

var backupReq = make(chan struct{}, 1)
var backupOnce sync.Once

// RequestBackup asks for a backup without waiting. Requests that arrive close together become a single run,
// started after backupDelay with no new request.
func RequestBackup() {
	backupOnce.Do(func() { go backupLoop() })
	backupPending.Store(true)
	select {
	case backupReq <- struct{}{}:
	default:
	}
}

func backupLoop() {
	for range backupReq {
		t := time.NewTimer(backupDelay)
	wait:
		for {
			select {
			case <-backupReq:
				if !t.Stop() {
					select {
					case <-t.C:
					default:
					}
				}
				t.Reset(backupDelay)
			case <-t.C:
				break wait
			}
		}
		if backupPending.CompareAndSwap(true, false) {
			PersistBackup()
		}
	}
}

// FlushBackup runs the backup now if one is still waiting for its pause (call it on shutdown).
func FlushBackup() {
	if backupPending.CompareAndSwap(true, false) {
		PersistBackup()
	}
}

// ParseMeminfo parses /proc/meminfo text into kilobyte values.
func ParseMeminfo(content string) (totalMB int, freeMB int) {
	vals := make(map[string]int)
	for _, line := range strings.Split(content, "\n") {
		key, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		if n, err := strconv.Atoi(fields[0]); err == nil {
			vals[key] = n
		}
	}
	totalMB = vals["MemTotal"] / 1024
	if avail, ok := vals["MemAvailable"]; ok {
		freeMB = avail / 1024
	} else {
		freeMB = vals["MemFree"] / 1024
	}
	return totalMB, freeMB
}

// ReadSysInfo reads live /proc/meminfo and /proc/uptime.
func ReadSysInfo() SysInfo {
	info := SysInfo{Arch: runtime.GOARCH}
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		info.MemTotalMB, info.MemFreeMB = ParseMeminfo(string(b))
	}
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		fields := strings.Fields(string(b))
		if len(fields) > 0 {
			if f, err := strconv.ParseFloat(fields[0], 64); err == nil {
				info.UptimeSec = int64(f)
			}
		}
	}
	return info
}
