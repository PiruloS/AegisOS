// Package apps manages single-instance commercial web apps (Brave/Firefox), mpv + yt-dlp playback, and optional xrandr 720p switching.
package apps

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"aegis/internal/state"
)

// AppEntry describes an installable Web App, native Linux app, or system tool launchable from Aegis OS.
type AppEntry struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Short        string `json:"short"`
	Tag          string `json:"tag"`
	ColorHex     string `json:"color"`
	Kind         string `json:"kind"` // webapp, native, browser, app_store, arcade_web
	URL          string `json:"url"`
	ExecPath     string `json:"exec_path,omitempty"`
	IconPath     string `json:"icon_path,omitempty"`
	Custom       bool   `json:"custom,omitempty"`
	Hidden       bool   `json:"hidden,omitempty"`
	Widevine720p bool   `json:"widevine_720p"`
}

// SessionInfo reports any active browser/player session.
type SessionInfo struct {
	Active         bool   `json:"active"`
	Kind           string `json:"kind,omitempty"`
	ID             string `json:"id,omitempty"`
	Name           string `json:"name,omitempty"`
	HDMI720pActive bool   `json:"hdmi_720p_active,omitempty"`
}

// DefaultCatalog returns the built-in open-source system tools (no third-party brands bundled).
func DefaultCatalog() []AppEntry {
	return []AppEntry{
		{ID: "app_store", Name: "Instalar Apps", Short: "APP", Tag: "Universal", ColorHex: "#E07A5F", Kind: "app_store", URL: "http://127.0.0.1:8765/apps"},
		{ID: "browser", Name: "Navegador", Short: "WEB", Tag: "Browser", ColorHex: "#6CA6D9", Kind: "browser", URL: "https://duckduckgo.com"},
		{ID: "arcade_web", Name: "Gestor ROMs", Short: "ROM", Tag: "Wi-Fi :8765", ColorHex: "#6CA6D9", Kind: "arcade_web", URL: "http://127.0.0.1:8765/arcade"},
	}
}

// FindApp looks up an AppEntry by ID (case-insensitive).
func FindApp(id string) (AppEntry, bool) {
	want := strings.ToLower(strings.TrimSpace(id))
	for _, a := range DefaultCatalog() {
		if a.ID == want {
			return a, true
		}
	}
	return AppEntry{}, false
}

// Catalog returns DefaultCatalog merged with state.CustomApps and sorted by state.AppOrder.
func Catalog(statePath string) []AppEntry {
	base := DefaultCatalog()
	for i := range base {
		if base[i].IconPath == "" {
			base[i].IconPath = resolveBuiltInIcon(base[i].ID, statePath)
		}
	}
	st := state.Load(statePath)
	hiddenSet := make(map[string]bool, len(st.HiddenApps))
	for _, hid := range st.HiddenApps {
		hiddenSet[strings.ToLower(strings.TrimSpace(hid))] = true
	}
	for i := range base {
		if hiddenSet[strings.ToLower(base[i].ID)] {
			base[i].Hidden = true
		}
	}
	for _, c := range st.CustomApps {
		short := c.Short
		if short == "" && len(c.Name) > 0 {
			short = strings.ToUpper(c.Name[:min(3, len(c.Name))])
		}
		col := c.ColorHex
		if col == "" {
			col = "#E07A5F"
		}
		tag := c.Tag
		if tag == "" {
			tag = "Web App"
		}
		kind := strings.TrimSpace(c.Kind)
		if kind == "" {
			kind = "webapp"
		}
		base = append(base, AppEntry{
			ID:           c.ID,
			Name:         c.Name,
			Short:        short,
			Tag:          tag,
			ColorHex:     col,
			Kind:         kind,
			URL:          c.URL,
			ExecPath:     c.ExecPath,
			IconPath:     c.IconPath,
			Widevine720p: c.Widevine720p,
			Custom:       true,
			Hidden:       hiddenSet[strings.ToLower(c.ID)],
		})
	}
	if len(st.AppOrder) == 0 {
		return base
	}
	byID := make(map[string]AppEntry, len(base))
	for _, a := range base {
		byID[a.ID] = a
	}
	out := make([]AppEntry, 0, len(base))
	seen := make(map[string]bool, len(base))
	for _, id := range st.AppOrder {
		if a, ok := byID[id]; ok && !seen[id] {
			seen[id] = true
			out = append(out, a)
		}
	}
	for _, a := range base {
		if !seen[a.ID] {
			out = append(out, a)
		}
	}
	return out
}

func resolveBuiltInIcon(id, statePath string) string {
	cands := []string{
		filepath.Join(state.DataDir(), "app_icons", id+".png"),
		filepath.Join("/usr/local/share/aegis/assets/app_icons", id+".png"),
		filepath.Join("assets", "app_icons", id+".png"),
	}
	if statePath != "" {
		cands = append(cands, filepath.Join(filepath.Dir(statePath), "app_icons", id+".png"))
	}
	for _, p := range cands {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// FindAppInState resolves built-in or user custom Web Apps from state.json.
func FindAppInState(id, statePath string) (AppEntry, bool) {
	want := strings.ToLower(strings.TrimSpace(id))
	for _, a := range Catalog(statePath) {
		if strings.ToLower(a.ID) == want {
			return a, true
		}
	}
	return AppEntry{}, false
}

// ProcessHandle represents a running child process (mockable in tests).
type ProcessHandle interface {
	Stop() error
	Wait() error
}

type osProc struct {
	cmd *exec.Cmd
}

func (p *osProc) Stop() error {
	return killChildCmd(p.cmd)
}

func (p *osProc) Wait() error {
	if p.cmd != nil {
		return p.cmd.Wait()
	}
	return nil
}

// Runner abstracts external command execution for unit tests.
type Runner interface {
	LookPath(name string) (string, error)
	Start(bin string, args []string, env []string) (ProcessHandle, error)
	Output(bin string, args []string) (string, error)
	HasDRM() bool
}

type osRunner struct{}

func (osRunner) LookPath(name string) (string, error) {
	return exec.LookPath(name)
}

func (osRunner) Start(bin string, args []string, env []string) (ProcessHandle, error) {
	cmd := exec.Command(bin, args...)
	prepareChildCmd(cmd)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	} else {
		cmd.Env = os.Environ()
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &osProc{cmd: cmd}, nil
}

func (osRunner) Output(bin string, args []string) (string, error) {
	cmd := exec.Command(bin, args...)
	env := os.Environ()
	if os.Getenv("DISPLAY") == "" {
		env = append(env, "DISPLAY=:0")
	}
	cmd.Env = env
	b, err := cmd.CombinedOutput()
	return string(b), err
}

func (osRunner) HasDRM() bool {
	_, err := os.Stat("/dev/dri/card0")
	return err == nil
}

// Launcher manages a single active Web App or media playback process.
type Launcher struct {
	ProfileDir string
	Runner     Runner

	mu             sync.Mutex
	active         ProcessHandle
	embedProc      ProcessHandle
	activeApp      AppEntry
	savedOutput    string
	savedMode      string
	hdmi720pActive bool
	lastErr        *LaunchError
	errSeq         int64
	crashRetried   bool // the automatic reopen after a crash was already used for this user launch (R2 P1-06)
}

// NewLauncher creates a Launcher with persistent Chromium profile under stateDir/browser.
func NewLauncher(stateDir string) *Launcher {
	if stateDir == "" {
		stateDir = "/home/tc/.aegis"
	}
	return &Launcher{
		ProfileDir: filepath.Join(stateDir, "browser"),
		Runner:     osRunner{},
	}
}

// FindBrowser locates brave-browser (preferred), google-chrome, or firefox fallback.
func (l *Launcher) FindBrowser() (bin string, isFirefox bool, err error) {
	for _, cand := range []string{"brave-browser", "brave", "google-chrome", "chromium"} {
		if p, e := l.Runner.LookPath(cand); e == nil && p != "" {
			return p, false, nil
		}
	}
	for _, cand := range []string{"firefox-esr", "firefox"} {
		if p, e := l.Runner.LookPath(cand); e == nil && p != "" {
			return p, true, nil
		}
	}
	return "", false, errors.New("browser_not_installed")
}

// Session returns the currently active app/player session info.
func (l *Launcher) Session() SessionInfo {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active == nil {
		return SessionInfo{}
	}
	return SessionInfo{
		Active:         true,
		Kind:           l.activeApp.Kind,
		ID:             l.activeApp.ID,
		Name:           l.activeApp.Name,
		HDMI720pActive: l.hdmi720pActive,
	}
}

// LaunchApp enforces single-instance execution, optionally switches HDMI to 720p for Widevine L3 apps, and starts the browser/player.
func (l *Launcher) LaunchApp(id, overrideURL string, switchHDMI720p bool) (AppEntry, error) {
	return l.LaunchAppWithState(id, overrideURL, "", switchHDMI720p)
}

// LaunchAppWithState resolves built-in or custom web apps from statePath, ensures Brave extensions policy, and launches single-instance.
func (l *Launcher) LaunchAppWithState(id, overrideURL, statePath string, switchHDMI720p bool) (AppEntry, error) {
	l.mu.Lock()
	l.crashRetried = false
	l.mu.Unlock()
	return l.launchApp(id, overrideURL, statePath, switchHDMI720p)
}

// launchApp does the launch. It is also used for the single automatic reopen after a crash.
func (l *Launcher) launchApp(id, overrideURL, statePath string, switchHDMI720p bool) (AppEntry, error) {
	var app AppEntry
	var ok bool
	if statePath != "" {
		app, ok = FindAppInState(id, statePath)
	} else {
		app, ok = FindApp(id)
	}
	if !ok {
		return AppEntry{}, fmt.Errorf("unknown_app: %s", id)
	}
	targetURL := strings.TrimSpace(overrideURL)
	if targetURL == "" {
		targetURL = app.URL
	}
	EnsureBravePoliciesFor(targetURL, app.Kind != "browser") // 0.9.1: microphone only for installed web apps

	// Youtube URL directo -> intentar yt-dlp + mpv nativo
	if app.Kind == "youtube" && overrideURL != "" && strings.Contains(strings.ToLower(overrideURL), "watch") {
		if err := l.PlayVideoURL(targetURL, app.Name); err == nil {
			return app, nil
		}
	}

	l.Stop()

	if app.Kind == "native" && strings.TrimSpace(app.ExecPath) != "" {
		proc, serr := l.Runner.Start(app.ExecPath, nil, []string{"DISPLAY=:0"})
		if serr != nil {
			return AppEntry{}, serr
		}
		l.mu.Lock()
		l.active = proc
		l.activeApp = app
		l.mu.Unlock()
		go func(ph ProcessHandle) {
			_ = ph.Wait()
			l.mu.Lock()
			if l.active == ph {
				if ep := l.embedProc; ep != nil {
					_ = ep.Stop()
					l.embedProc = nil
				}
				l.active = nil
				l.activeApp = AppEntry{}
			}
			l.mu.Unlock()
		}(proc)
		return app, nil
	}

	bin, isFF, err := l.FindBrowser()
	if err != nil {
		return AppEntry{}, err
	}
	var savedOut, savedMode string
	var switched bool
	if app.Widevine720p && switchHDMI720p {
		out, prev, ok, failed := l.trySwitchHDMI720p()
		if ok {
			savedOut, savedMode, switched = out, prev, true
		} else if failed {
			// R2 P2-12: the TV stays in its own resolution; tell the user instead of ignoring it.
			l.mu.Lock()
			l.setNoticeLocked(&LaunchError{
				Code:    LaunchHDMI720Failed,
				Title:   "No se pudo cambiar a 720p",
				Msg:     "La TV no aceptó 720p. La app se abre igual, con la resolución actual.",
				TitleEN: "Could not switch to 720p",
				MsgEN:   "The TV did not accept 720p. The app opens anyway, at the current resolution.",
			}, app)
			l.mu.Unlock()
		}
	}

	winW, winH := l.detectScreenSize()
	if !isFF {
		ensureBraveProfileClean(l.ProfileDir, winW, winH)
		if needsWidevine(app) && !CheckWidevine(l.ProfileDir).Present {
			// R2 P1-08: never packaged; Brave downloads it once. Say so instead of a generic site error.
			w := CheckWidevine("")
			l.mu.Lock()
			l.setNoticeLocked(&LaunchError{
				Code:    LaunchWidevineMiss,
				Title:   "Falta la reproducción protegida",
				Msg:     w.Msg,
				TitleEN: "Protected playback is missing",
				MsgEN:   w.MsgEN,
			}, app)
			l.mu.Unlock()
		}
	}

	if isStremioWeb(targetURL) && !stremioServerUp() {
		// R4: say it up front instead of a silent "no streaming services" page.
		l.mu.Lock()
		l.setNoticeLocked(stremioNotice(), app)
		l.mu.Unlock()
	}

	var args []string
	if isFF {
		args = []string{"--profile", l.ProfileDir, "--kiosk", targetURL}
	} else {
		args = []string{
			"--user-data-dir=" + l.ProfileDir,
			"--no-first-run",
			"--no-default-browser-check",
			"--noerrdialogs",
			"--disable-infobars",
			"--hide-scrollbars",
			"--enable-spatial-navigation",
			"--disable-features=Translate,BraveP3A,BraveStatsUpdater",
			"--disable-session-crashed-bubble",
			"--disable-background-networking",
			"--disable-pinch",
			"--overscroll-history-navigation=0",
			"--process-per-site",
			"--renderer-process-limit=3",
			"--disk-cache-size=104857600",
			"--media-cache-size=52428800",
			"--force-device-scale-factor=1",
			"--window-position=0,0",
			fmt.Sprintf("--window-size=%d,%d", winW, winH),
		}
		if hasRealHardwareGPU(l.Runner.HasDRM()) {
			args = append(args, hwDecodeArgs(gpuVendor("/sys/class/drm/card*/device/vendor"))...)
		}
		if app.Kind == "youtube" {
			// Fuerza interfaz Smart TV Leanback (D-Pad nativo oscuro, cero pagina web de escritorio)
			args = append(args, "--user-agent=Mozilla/5.0 (SMART-TV; LINUX; Tizen 7.0) AppleWebKit/537.36 (KHTML, like Gecko) 94.0.4606.31/7.0 TV Safari/537.36")
		}
		if app.Kind != "browser" {
			if extDir := resolveTVExtensionDir(statePath); extDir != "" {
				args = append(args, "--load-extension="+extDir)
			}
			args = append(args, "--kiosk", "--start-fullscreen", "--app="+targetURL)
		} else {
			args = append(args, "--start-maximized", targetURL)
		}
	}

	env := []string{"DISPLAY=:0"}
	proc, err := l.Runner.Start(bin, args, env)
	if err != nil {
		if switched {
			l.restoreHDMI(savedOut, savedMode)
		}
		return AppEntry{}, err
	}

	l.mu.Lock()
	l.active = proc
	l.activeApp = app
	l.savedOutput = savedOut
	l.savedMode = savedMode
	l.hdmi720pActive = switched
	l.mu.Unlock()

	startedAt := time.Now()
	go func(ph ProcessHandle) {
		_ = ph.Wait()
		l.mu.Lock()
		same := l.active == ph
		out, mode, sw := l.savedOutput, l.savedMode, l.hdmi720pActive
		reopen := false
		if same {
			// Still the active process: nobody called Stop, so the browser ended by itself.
			if app.Kind != "browser" {
				if time.Since(startedAt) < earlyExitWindow {
					l.setLaunchErrorLocked(app)
				} else if !l.crashRetried {
					// R2 P1-06: crash in the middle of use. Reopen once; a second crash shows the notice.
					l.crashRetried = true
					reopen = true
				} else {
					l.setAppClosedLocked(app)
				}
			}
			l.active = nil
			l.activeApp = AppEntry{}
			l.savedOutput = ""
			l.savedMode = ""
			l.hdmi720pActive = false
		}
		l.mu.Unlock()
		if same && sw {
			l.restoreHDMI(out, mode)
		}
		if reopen {
			if _, err := l.launchApp(id, overrideURL, statePath, switchHDMI720p); err != nil {
				l.mu.Lock()
				l.setAppClosedLocked(app)
				l.mu.Unlock()
			}
		}
	}(proc)

	return app, nil
}

// PlayVideoURL resolves YouTube links via yt-dlp when present and delegates playback to PlayStream.
func (l *Launcher) PlayVideoURL(rawURL, title string) error {
	if strings.TrimSpace(rawURL) == "" {
		return errors.New("empty_url")
	}
	target := rawURL
	if ytdlp, e := l.Runner.LookPath("yt-dlp"); e == nil && (strings.Contains(rawURL, "youtube.com") || strings.Contains(rawURL, "youtu.be")) {
		if out, err := l.Runner.Output(ytdlp, []string{"-f", "best[height<=1080]/best", "-g", rawURL}); err == nil {
			lines := strings.Fields(strings.TrimSpace(out))
			if len(lines) > 0 && strings.HasPrefix(lines[0], "http") {
				target = lines[0]
			}
		}
	}
	return l.PlayStream(target, nil, title)
}

// PlayStream stops any active app/player and launches mpv fullscreen.
func (l *Launcher) PlayStream(rawURL string, headers map[string]string, title string) error {
	return l.startMPV(rawURL, headers, title, false)
}

// PlayStreamEmbedded launches mpv fullscreen over an active standalone app without killing it.
func (l *Launcher) PlayStreamEmbedded(rawURL string, headers map[string]string, title string) error {
	return l.startMPV(rawURL, headers, title, true)
}

func (l *Launcher) startMPV(rawURL string, headers map[string]string, title string, keepApp bool) error {
	if strings.TrimSpace(rawURL) == "" {
		return errors.New("empty_url")
	}
	if keepApp {
		l.mu.Lock()
		ep := l.embedProc
		l.embedProc = nil
		l.mu.Unlock()
		if ep != nil {
			_ = ep.Stop()
		}
	} else {
		l.Stop()
	}

	mpvBin, err := l.Runner.LookPath("mpv")
	if err != nil {
		return errors.New("mpv_not_installed")
	}

	mergedHdrs := make(map[string]string, len(headers)+3)
	for k, v := range headers {
		mergedHdrs[k] = v
	}
	if u, perr := url.Parse(rawURL); perr == nil && strings.Contains(u.Host, "pluto.tv") {
		if jwt := u.Query().Get("jwt"); jwt != "" && mergedHdrs["Authorization"] == "" {
			mergedHdrs["Authorization"] = "Bearer " + jwt
		}
		if mergedHdrs["Referer"] == "" {
			mergedHdrs["Referer"] = "https://pluto.tv/"
		}
		if mergedHdrs["Origin"] == "" {
			mergedHdrs["Origin"] = "https://pluto.tv"
		}
	}

	realGPU := hasRealHardwareGPU(l.Runner.HasDRM())
	args := []string{"--force-window=immediate", "--fs", "--really-quiet", "--no-terminal"}
	if realGPU {
		args = append(args, "--hwdec=vaapi", "--vo=gpu")
	} else {
		args = append(args, "--vo=x11")
	}
	if hasPulseAudioSocket() {
		args = append(args, "--ao=pulse,alsa")
	} else if !realGPU {
		args = append(args, "--ao=alsa")
	}
	if title != "" {
		args = append(args, "--force-media-title="+title)
	}
	if ua := mergedHdrs["User-Agent"]; ua != "" {
		args = append(args, "--user-agent="+ua)
	}
	if ref := mergedHdrs["Referer"]; ref != "" {
		args = append(args, "--referrer="+ref)
	}
	var keys []string
	for k, v := range mergedHdrs {
		if k == "User-Agent" || k == "Referer" || v == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var extraHdrs []string
	for _, k := range keys {
		extraHdrs = append(extraHdrs, k+": "+mergedHdrs[k])
	}
	if len(extraHdrs) > 0 {
		args = append(args, "--http-header-fields="+strings.Join(extraHdrs, ","))
	}
	args = append(args, rawURL)

	proc, err := l.Runner.Start(mpvBin, args, []string{"DISPLAY=:0"})
	if err != nil {
		return err
	}
	if title == "" {
		title = "Reproductor mpv"
	}

	if keepApp {
		l.mu.Lock()
		l.embedProc = proc
		l.mu.Unlock()
		go func(ph ProcessHandle) {
			_ = ph.Wait()
			l.mu.Lock()
			if l.embedProc == ph {
				l.embedProc = nil
			}
			l.mu.Unlock()
		}(proc)
		return nil
	}

	l.mu.Lock()
	l.active = proc
	l.activeApp = AppEntry{ID: "mpv", Name: title, Kind: "mpv", URL: rawURL}
	l.mu.Unlock()

	go func(ph ProcessHandle) {
		_ = ph.Wait()
		l.mu.Lock()
		if l.active == ph {
			l.active = nil
			l.activeApp = AppEntry{}
		}
		l.mu.Unlock()
	}(proc)
	return nil
}

// Stop terminates any running browser/mpv/embedded process and restores HDMI resolution if switched.
func (l *Launcher) Stop() bool {
	l.mu.Lock()
	ph := l.active
	ep := l.embedProc
	out := l.savedOutput
	mode := l.savedMode
	sw := l.hdmi720pActive
	l.active = nil
	l.embedProc = nil
	l.activeApp = AppEntry{}
	l.savedOutput = ""
	l.savedMode = ""
	l.hdmi720pActive = false
	l.mu.Unlock()

	stopped := false
	if ep != nil {
		_ = ep.Stop()
		stopped = true
	}
	if ph != nil {
		_ = ph.Stop()
		stopped = true
	}
	if sw {
		l.restoreHDMI(out, mode)
	}
	return stopped
}

var (
	reConnectedOut = regexp.MustCompile(`^([A-Za-z0-9._-]+)\s+connected\b`)
	reModeActive   = regexp.MustCompile(`^\s*(\d+x\d+)\s+.*\*`)
	reHas720p      = regexp.MustCompile(`^\s*1280x720\s+`)
)

// ParseXrandrActive detects the primary/first connected output, current active mode, and whether 1280x720 is advertised.
func ParseXrandrActive(xrandrText string) (output string, currentMode string, has720p bool) {
	curOut := ""
	curMode := ""
	has720 := false
	for _, line := range strings.Split(xrandrText, "\n") {
		if m := reConnectedOut.FindStringSubmatch(line); len(m) == 2 {
			if curOut != "" && curMode != "" {
				break
			}
			curOut = m[1]
			curMode = ""
			has720 = false
			continue
		}
		if curOut != "" && strings.Contains(line, " disconnected ") {
			if curMode != "" {
				break
			}
			curOut = ""
			continue
		}
		if curOut != "" {
			if m := reModeActive.FindStringSubmatch(line); len(m) == 2 && curMode == "" {
				curMode = m[1]
			}
			if reHas720p.MatchString(line) {
				has720 = true
			}
		}
	}
	return curOut, curMode, has720
}

func (l *Launcher) detectScreenSize() (int, int) {
	xr, err := l.Runner.LookPath("xrandr")
	if err == nil {
		if raw, err := l.Runner.Output(xr, []string{"--query"}); err == nil {
			_, cur, _ := ParseXrandrActive(raw)
			if w, h, ok := parseWxH(cur); ok {
				return w, h
			}
		}
	}
	if raw, err := os.ReadFile("/sys/class/graphics/fb0/virtual_size"); err == nil {
		parts := strings.Split(strings.TrimSpace(string(raw)), ",")
		if len(parts) == 2 {
			if w, e1 := strconv.Atoi(strings.TrimSpace(parts[0])); e1 == nil {
				if h, e2 := strconv.Atoi(strings.TrimSpace(parts[1])); e2 == nil && w > 0 && h > 0 {
					return w, h
				}
			}
		}
	}
	return 1280, 720
}

func parseWxH(mode string) (int, int, bool) {
	parts := strings.Split(strings.TrimSpace(mode), "x")
	if len(parts) != 2 {
		return 0, 0, false
	}
	w, err1 := strconv.Atoi(parts[0])
	h, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

// trySwitchHDMI720p returns ok=true when it switched. failed=true when a switch was wanted and could not be done
// (no 1280x720 mode, or xrandr refused it). Already at 720p or no xrandr is neither ok nor failed.
func (l *Launcher) trySwitchHDMI720p() (output, prev string, ok, failed bool) {
	xr, err := l.Runner.LookPath("xrandr")
	if err != nil {
		return "", "", false, false
	}
	raw, err := l.Runner.Output(xr, []string{"--query"})
	if err != nil {
		return "", "", false, true
	}
	out, cur, has720 := ParseXrandrActive(raw)
	if out == "" || cur == "" || cur == "1280x720" {
		return "", "", false, false
	}
	if !has720 {
		return "", "", false, true
	}
	if _, err := l.Runner.Output(xr, []string{"--output", out, "--mode", "1280x720"}); err != nil {
		return "", "", false, true
	}
	return out, cur, true, false
}

func (l *Launcher) restoreHDMI(output, mode string) {
	if output == "" || mode == "" {
		return
	}
	xr, err := l.Runner.LookPath("xrandr")
	if err != nil {
		return
	}
	_, _ = l.Runner.Output(xr, []string{"--output", output, "--mode", mode})
}

func hasRealHardwareGPU(hasDRM bool) bool {
	if !hasDRM {
		return false
	}
	matches, _ := filepath.Glob("/sys/class/drm/card*/device/uevent")
	for _, p := range matches {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		low := strings.ToLower(string(raw))
		for _, v := range []string{"bochs", "virtio", "qxl", "vmwgfx", "simpledrm", "cirrus"} {
			if strings.Contains(low, v) {
				return false
			}
		}
	}
	return true
}

func hasPulseAudioSocket() bool {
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

func resolveTVExtensionDir(statePath string) string {
	cands := []string{
		"/usr/local/share/aegis/assets/brave_aegis_tv",
		filepath.Join(state.DataDir(), "assets", "brave_aegis_tv"),
		filepath.Join("assets", "brave_aegis_tv"),
	}
	if statePath != "" {
		cands = append(cands, filepath.Join(filepath.Dir(statePath), "brave_aegis_tv"))
	}
	for _, d := range cands {
		if st, err := os.Stat(filepath.Join(d, "manifest.json")); err == nil && !st.IsDir() {
			return d
		}
	}
	return ""
}

func ensureBraveProfileClean(profileDir string, winW, winH int) {
	if profileDir == "" {
		return
	}
	_ = os.MkdirAll(profileDir, 0o755)
	lsPath := filepath.Join(profileDir, "Local State")
	ls := map[string]any{}
	readProfileJSON(lsPath, &ls)
	brave, _ := ls["brave"].(map[string]any)
	if brave == nil {
		brave = map[string]any{}
	}
	bp3a, _ := brave["p3a"].(map[string]any)
	if bp3a == nil {
		bp3a = map[string]any{}
	}
	bp3a["enabled"] = false
	bp3a["notice_acknowledged"] = true
	brave["p3a"] = bp3a
	brave["widevine_opted_in"] = true
	bstats, _ := brave["stats"].(map[string]any)
	if bstats == nil {
		bstats = map[string]any{}
	}
	bstats["reporting_enabled"] = false
	brave["stats"] = bstats
	ls["brave"] = brave
	ls["p3a"] = map[string]any{"enabled": false, "notice_acknowledged": true}
	uem, _ := ls["user_experience_metrics"].(map[string]any)
	if uem == nil {
		uem = map[string]any{}
	}
	uem["reporting_enabled"] = false
	ls["user_experience_metrics"] = uem
	saveProfileJSON(lsPath, ls)

	defDir := filepath.Join(profileDir, "Default")
	_ = os.MkdirAll(defDir, 0o755)
	prefPath := filepath.Join(defDir, "Preferences")
	prefs := map[string]any{}
	readProfileJSON(prefPath, &prefs)
	br, _ := prefs["browser"].(map[string]any)
	if br == nil {
		br = map[string]any{}
	}
	br["check_default_browser"] = false
	if winW > 0 && winH > 0 {
		br["window_placement"] = map[string]any{
			"bottom":           winH,
			"left":             0,
			"maximized":        true,
			"right":            winW,
			"top":              0,
			"work_area_bottom": winH,
			"work_area_left":   0,
			"work_area_right":  winW,
			"work_area_top":    0,
		}
	}
	prefs["browser"] = br
	prof, _ := prefs["profile"].(map[string]any)
	if prof == nil {
		prof = map[string]any{}
	}
	prof["exit_type"] = "Normal"
	prof["exited_cleanly"] = true
	prefs["profile"] = prof
	saveProfileJSON(prefPath, prefs)
}
