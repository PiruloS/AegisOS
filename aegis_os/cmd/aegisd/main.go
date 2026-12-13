// Command aegisd runs Aegis OS background state, remote control, and uinput service.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"hash/fnv"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"aegis/internal/apps"
	"aegis/internal/arcade"
	"aegis/internal/diag"
	"aegis/internal/hardware"
	"aegis/internal/installer"
	"aegis/internal/remote"
	"aegis/internal/state"
	"aegis/internal/uinput"
)

const (
	Version = "0.9.1"
	Phase   = 7
)

type ArcadeScrapeState struct {
	Scraping   bool   `json:"scraping"`
	Done       int    `json:"done"`
	Total      int    `json:"total"`
	Downloaded int    `json:"downloaded"`
	Current    string `json:"current,omitempty"`
}

var scrapeTracker = struct {
	mu    sync.Mutex
	state ArcadeScrapeState
}{}

type ArcadeImportState struct {
	Importing    bool   `json:"importing"`
	Done         bool   `json:"done"`
	ImportedRoms int    `json:"imported_roms"`
	Extracted    int    `json:"extracted_packs"`
	CopiedBios   int    `json:"copied_bios"`
	TargetRoot   string `json:"target_root,omitempty"`
	Error        string `json:"error,omitempty"`
}

var importTracker = struct {
	mu    sync.Mutex
	state ArcadeImportState
}{}

type ArcadeSnapshot struct {
	Games []arcade.GameEntry `json:"games,omitempty"`
	// GamesRev changes whenever the game list changes. status with since_rev == games_rev leaves Games out.
	GamesRev int64                `json:"games_rev"`
	Session  arcade.SessionInfo   `json:"session"`
	USB      arcade.USBScanResult `json:"usb"`
	Count    int                  `json:"count"`
	Scrape   *ArcadeScrapeState   `json:"scrape,omitempty"`
	Import   *ArcadeImportState   `json:"import,omitempty"`
	// LaunchError is the last game that did not start (see docs/handover/emu_go.md). Absent until the first error.
	LaunchError *arcade.LaunchError `json:"launch_error,omitempty"`
	// NeedsGPUSystems lists the consoles that need a real GPU, only when this machine has none.
	NeedsGPUSystems []string `json:"needs_gpu_systems,omitempty"`
	// Systems is what the TV reads: [{"key":"n64","needs_gpu":true}, ...] for every console.
	Systems []arcade.SystemFlag `json:"systems,omitempty"`
	// ImportProgress is the progress bar of any import (USB, explorer, BIOS folder); 0.8.7, see docs/handover/import_088_go.md.
	ImportProgress arcade.ImportProgress `json:"import_progress"`
}

type StatusResponse struct {
	OK         bool                    `json:"ok"`
	Cmd        string                  `json:"cmd"`
	Version    string                  `json:"version"`
	Phase      int                     `json:"phase"`
	UInputOK   bool                    `json:"uinput_ok"`
	State      state.State             `json:"state"`
	Sys        state.SysInfo           `json:"sys"`
	Remote     remote.RemoteSnapshot   `json:"remote,omitempty"`
	Events     []remote.RemoteEvent    `json:"events,omitempty"`
	Arcade     *ArcadeSnapshot         `json:"arcade,omitempty"`
	Apps       []apps.AppEntry         `json:"apps,omitempty"`
	Pending    []apps.PendingInstall   `json:"pending,omitempty"`
	Display    *hardware.DisplayStatus `json:"display,omitempty"`
	Export     *apps.ExportReport      `json:"export,omitempty"`
	ExportFile string                  `json:"export_file,omitempty"`
	ActiveApp  apps.SessionInfo        `json:"active_app"`
	// AppLaunchError is the last web app that closed by itself (wave 6). It is a top-level key because "apps" is the
	// catalog list. The TV shows a notice when its seq changes. Absent until the first error.
	AppLaunchError *apps.LaunchError `json:"app_launch_error,omitempty"`
	// Added lists the ids apps_add_streaming installed (empty when all were there already).
	Added        []string                   `json:"added,omitempty"`
	Hardware     *hardware.Snapshot         `json:"hardware,omitempty"`
	AutoDetect   *hardware.AutoDetectReport `json:"autodetect,omitempty"`
	Install      *installer.InstallStatus   `json:"install,omitempty"`
	ExplorerPath string                     `json:"explorer_path,omitempty"`
	Volumes      []arcade.StorageVolume     `json:"explorer_volumes,omitempty"`
	Entries      []arcade.BrowserEntry      `json:"explorer_entries,omitempty"`
	ImportReport *arcade.ImportReport       `json:"import_report,omitempty"`
	// SystemAccents: console key -> "#RRGGBB"; SystemBackdrops: console key -> image path (only consoles with one).
	SystemAccents      map[string]string `json:"system_accents,omitempty"`
	SystemBackdrops    map[string]string `json:"system_backdrops,omitempty"`
	SystemBackdropsRev int64             `json:"system_backdrops_rev,omitempty"`
	Error              string            `json:"error,omitempty"`
	// Pads is the pad screens' data (pads_report and every pad_* command); see docs/handover/w3_ui.md.
	Pads *arcade.PadsReport `json:"pads,omitempty"`
	// SafeMode (status only): {"active": true, "reason": "crash_loop"} while /tmp/aegis_safe_mode exists. Wave 4a.
	SafeMode *SafeModeInfo `json:"safe_mode,omitempty"`
	// Access is the accessibility choices of wave 5 (safe margin, high contrast, thick focus).
	Access *AccessPrefs `json:"access,omitempty"`
	// Backup is the job of backup_usb / restore_plan / restore_apply / backup_status; Backups answers backup_list.
	Backup  *BackupJob         `json:"backup,omitempty"`
	Backups []state.BackupInfo `json:"backups,omitempty"`
	// Update (wave 4b): the update_* commands carry an UpdateView; status carries a small updateSummary.
	Update any `json:"update,omitempty"`
	// UpdateAuto (0.9.1): result of the check at power-on (newer Release?) and whether the automatic check is on.
	UpdateAuto *AutoView `json:"update_auto,omitempty"`
	// USBSummary is the one line of arcade_usb_import: how many BIOS and ROMs the scan found, and where (0.8.4).
	USBSummary string `json:"usb_summary,omitempty"`
}

// padCommand runs the pad commands of wave 3. Every answer carries the fresh pads report, so the TV redraws at once.
func padCommand(cmd string, l *arcade.Launcher, guid, name, mapping string, guids []string, idx []int, a, b *int, enabled *bool) []byte {
	if l == nil {
		return marshalLine(StatusResponse{OK: false, Cmd: cmd, Error: "launcher_disabled"})
	}
	var err error
	switch cmd {
	case "pad_save_mapping":
		err = l.SaveCustomMapping(guid, name, mapping)
	case "pad_clear_mapping":
		err = l.ClearCustomMapping(guid)
	case "pad_swap_ab_global":
		if enabled == nil {
			err = errors.New("enabled_required")
		} else {
			err = l.SetGlobalSwapAB(*enabled)
		}
	case "pad_swap_ab":
		err = l.SetPadSwapAB(guid, enabled) // enabled null or missing: follow the global switch
	case "set_player_order":
		if idx != nil && guids == nil {
			err = l.SetPlayerOrderByIndex(idx)
		} else {
			err = l.SetPlayerOrder(guids)
		}
	case "swap_players":
		if a == nil || b == nil {
			err = errors.New("invalid_player")
		} else {
			err = l.SwapPlayersOrder(*a, *b)
		}
	case "clear_player_order":
		err = l.ClearPlayerOrder()
	}
	if err == nil && cmd != "pads_report" {
		state.RequestBackup()
	}
	rep := l.PadsReport()
	resp := StatusResponse{OK: err == nil, Cmd: cmd, Version: Version, Phase: Phase, Pads: &rep}
	if err != nil {
		resp.Error = err.Error()
	}
	return marshalLine(resp)
}

// pinRequiredCache reads the require_pin switch from state.json, at most once per second (every web request asks).
func pinRequiredCache(statePath string) func() bool {
	var mu sync.Mutex
	var at time.Time
	var val bool
	return func() bool {
		mu.Lock()
		defer mu.Unlock()
		if time.Since(at) > time.Second {
			val = state.Load(statePath).RequirePIN
			at = time.Now()
		}
		return val
	}
}

func findAssetsDir() string {
	if v := os.Getenv("AEGIS_ASSETS_DIR"); v != "" {
		return v
	}
	for _, d := range []string{"/usr/local/share/aegis/assets", "/mnt/sda1/aegis/assets", "assets"} {
		if info, err := os.Stat(d); err == nil && info.IsDir() {
			return d
		}
	}
	return filepath.Join(".", "assets")
}

func marshalLine(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return buf.Bytes()
}

func handleLine(line string, statePath string, rSrv *remote.Server, uinputOK bool, arcRepo *arcade.Repository, arcLauncher *arcade.Launcher, appLauncher *apps.Launcher, hwSvc *hardware.Service, instSvc *installer.Service) []byte {
	var req struct {
		Cmd          string   `json:"cmd"`
		System       string   `json:"system"`
		File         string   `json:"file"`
		Base         string   `json:"base"`
		ID           string   `json:"id"`
		Type         string   `json:"type"`
		SeriesID     string   `json:"series_id"`
		SeasonID     string   `json:"season_id"`
		Title        string   `json:"title"`
		Subtitle     string   `json:"subtitle"`
		Poster       string   `json:"poster"`
		Tab          string   `json:"tab"`
		Query        string   `json:"query"`
		Refresh      bool     `json:"refresh"`
		SourceIdx    int      `json:"source_idx"`
		Email        string   `json:"email"`
		Password     string   `json:"password"`
		Bearer       string   `json:"bearer"`
		SSID         string   `json:"ssid"`
		Hidden       bool     `json:"hidden"` // wave 7 C: hw_wifi_connect to a network that hides its name
		MAC          string   `json:"mac"`
		Percent      int      `json:"percent"`
		Delta        int      `json:"delta"`
		URL          string   `json:"url"`
		Action       string   `json:"action"`
		Enabled      *bool    `json:"enabled"`
		Device       string   `json:"device"`
		CopyArcade   *bool    `json:"copy_arcade"`
		ConfirmWipe  string   `json:"confirm_wipe"`
		Visible      *bool    `json:"visible"` // cursor_state (R4-c M-3)
		CursorMode   string   `json:"cursor_mode"`
		CursorSpeed  int      `json:"cursor_speed"`
		Theme        string   `json:"theme"`
		ShowQR       *bool    `json:"show_qr_home"`
		ShowClock    *bool    `json:"show_top_clock"`
		ShowTags     *bool    `json:"show_app_tags"`
		ScalePct     int      `json:"ui_scale_pct"`
		Resolution   string   `json:"resolution"`
		Target       string   `json:"target"`
		Preset       string   `json:"preset"`
		Path         string   `json:"path"`
		Dir          string   `json:"dir"` // arcade_import_bios_dir (0.8.7)
		AutoScrape   *bool    `json:"auto_scrape"`
		Async        bool     `json:"async"`
		DryRun       bool     `json:"dry_run"`
		Core         string   `json:"core"`
		OSKMode      string   `json:"osk_mode"`
		SetupDone    *bool    `json:"setup_done"`
		SafePct      *int     `json:"safe_pct"`
		HighContrast *bool    `json:"high_contrast"`
		ThickFocus   *bool    `json:"thick_focus"`
		SinceRev     *int64   `json:"since_rev"`
		GUID         string   `json:"guid"`
		Name         string   `json:"name"`
		Mapping      string   `json:"mapping"`
		GUIDs        []string `json:"guids"`
		Indexes      []int    `json:"indexes"`
		PlayerA      *int     `json:"a"`
		PlayerB      *int     `json:"b"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &req); err != nil {
		resp := StatusResponse{OK: false, Error: "invalid json"}
		return marshalLine(resp)
	}

	var rSnap remote.RemoteSnapshot
	if rSrv != nil {
		rSnap = rSrv.Snapshot()
	}

	var appSess apps.SessionInfo
	var appErr *apps.LaunchError
	if appLauncher != nil {
		appSess = appLauncher.Session()
		appErr = appLauncher.LastLaunchError()
	}

	arcadeSnap := func() *ArcadeSnapshot {
		if arcRepo == nil {
			return nil
		}
		games := arcRepo.AnnotateMissingBios(arcRepo.ScanGames())
		rev := gamesRevision(games)
		count := len(games)
		if req.Cmd == "status" && req.SinceRev != nil && *req.SinceRev == rev {
			games = nil
		}
		var sess arcade.SessionInfo
		var launchErr *arcade.LaunchError
		if arcLauncher != nil {
			sess = arcLauncher.Session()
			launchErr = arcLauncher.LastLaunchError()
		}
		scrapeTracker.mu.Lock()
		scCopy := scrapeTracker.state
		scrapeTracker.mu.Unlock()
		importTracker.mu.Lock()
		impCopy := importTracker.state
		importTracker.mu.Unlock()
		return &ArcadeSnapshot{
			Games:          games,
			GamesRev:       rev,
			Session:        sess,
			USB:            arcade.CachedScanUSB(5 * time.Second),
			Count:          count,
			Scrape:         &scCopy,
			Import:         &impCopy,
			ImportProgress: arcade.ImportProgressNow(),

			LaunchError:     launchErr,
			NeedsGPUSystems: arcade.NeedsGPUSystems(),
			Systems:         arcade.SystemFlags(),
		}
	}

	switch req.Cmd {
	case "ping":
		resp := StatusResponse{OK: true, Cmd: "ping", Version: Version, Phase: Phase, UInputOK: uinputOK}
		return marshalLine(resp)
	case "status":
		var hwSnap *hardware.Snapshot
		if hwSvc != nil {
			hwSnap = hwSvc.CachedSnapshot(statePath, 15*time.Second)
		}
		var instSnap *installer.InstallStatus
		if instSvc != nil {
			is := instSvc.Status()
			instSnap = &is
		}
		st := state.Load(statePath)
		rs := rSnap // rSnap is taken once at start; the PIN switch and the IP can change later, so read them live
		if rSrv != nil {
			rs = rSrv.Snapshot()
		}
		rs.PINEnabled = st.RequirePIN
		sm := readSafeMode()
		acc := LoadAccess(statePath)
		resp := StatusResponse{
			SafeMode:       &sm,
			Update:         updSummary(),
			UpdateAuto:     autoUpdateView(),
			Access:         &acc,
			OK:             true,
			Cmd:            "status",
			Version:        Version,
			Phase:          Phase,
			UInputOK:       uinputOK,
			State:          st,
			Sys:            state.ReadSysInfo(),
			Remote:         rs,
			Arcade:         arcadeSnap(),
			Apps:           apps.Catalog(statePath),
			ActiveApp:      appSess,
			AppLaunchError: appErr,
			Hardware:       hwSnap,
			Install:        instSnap,
			// Installs and settings that came from a USB drive or a link wait here until the TV screen accepts them.
			Pending: apps.ListPending(),
			// Per-console arcade backgrounds: each console's color and, when the user chose one, its image.
			SystemAccents:      apps.SystemAccents(),
			SystemBackdrops:    apps.ListSystemBackdrops(statePath),
			SystemBackdropsRev: apps.SystemBackdropsRev(statePath),
		}
		return marshalLine(resp)
	case "arcade_status":
		resp := StatusResponse{OK: arcRepo != nil, Cmd: "arcade_status", Version: Version, Phase: Phase, Arcade: arcadeSnap(), ActiveApp: appSess}
		if arcRepo == nil {
			resp.Error = "arcade_disabled"
		}
		return marshalLine(resp)
	case "arcade_launch":
		if appLauncher != nil {
			appLauncher.Stop()
		}
		if arcLauncher == nil {
			resp := StatusResponse{OK: false, Cmd: "arcade_launch", Error: "launcher_disabled"}
			return marshalLine(resp)
		}
		game, err := arcLauncher.Launch(req.System, req.File)
		if err != nil {
			resp := StatusResponse{OK: false, Cmd: "arcade_launch", Error: err.Error(), Arcade: arcadeSnap()}
			return marshalLine(resp)
		}
		st := state.RecordRecentGame(statePath, game.SystemKey, game.FileName, game.Title)
		resp := StatusResponse{OK: true, Cmd: "arcade_launch", Version: Version, Phase: Phase, State: st, Arcade: arcadeSnap()}
		return marshalLine(resp)
	case "arcade_toggle_fav":
		_, st := state.ToggleFavorite(statePath, req.System, req.File)
		resp := StatusResponse{OK: true, Cmd: "arcade_toggle_fav", Version: Version, Phase: Phase, State: st}
		return marshalLine(resp)
	case "launch_app":
		if arcLauncher != nil {
			arcLauncher.Stop()
		}
		if appLauncher == nil {
			resp := StatusResponse{OK: false, Cmd: "launch_app", Error: "app_launcher_disabled"}
			return marshalLine(resp)
		}
		st := state.Load(statePath)
		if _, err := appLauncher.LaunchAppWithState(req.ID, req.URL, statePath, st.SwitchHDMI720p); err != nil {
			resp := StatusResponse{OK: false, Cmd: "launch_app", Error: err.Error(), ActiveApp: appLauncher.Session()}
			return marshalLine(resp)
		}
		resp := StatusResponse{OK: true, Cmd: "launch_app", Version: Version, Phase: Phase, ActiveApp: appLauncher.Session()}
		return marshalLine(resp)
	case "play_youtube":
		if arcLauncher != nil {
			arcLauncher.Stop()
		}
		if appLauncher == nil {
			resp := StatusResponse{OK: false, Cmd: "play_youtube", Error: "app_launcher_disabled"}
			return marshalLine(resp)
		}
		if err := appLauncher.PlayVideoURL(req.URL, "YouTube Video"); err != nil {
			resp := StatusResponse{OK: false, Cmd: "play_youtube", Error: err.Error()}
			return marshalLine(resp)
		}
		resp := StatusResponse{OK: true, Cmd: "play_youtube", Version: Version, Phase: Phase, ActiveApp: appLauncher.Session()}
		return marshalLine(resp)
	case "stop_active":
		if arcLauncher != nil {
			arcLauncher.Stop()
		}
		if appLauncher != nil {
			appLauncher.Stop()
		}
		resp := StatusResponse{OK: true, Cmd: "stop_active", Version: Version, Phase: Phase, Arcade: arcadeSnap(), ActiveApp: apps.SessionInfo{}}
		return marshalLine(resp)
	case "set_hdmi_720p":
		en := true
		if req.Enabled != nil {
			en = *req.Enabled
		}
		st := state.SetHDMI720p(statePath, en)
		state.RequestBackup()
		resp := StatusResponse{OK: true, Cmd: "set_hdmi_720p", Version: Version, Phase: Phase, State: st}
		return marshalLine(resp)
	case "set_limit_retro_fps":
		en := true
		if req.Enabled != nil {
			en = *req.Enabled
		}
		st := state.SetLimitRetroFPS(statePath, en)
		state.RequestBackup()
		resp := StatusResponse{OK: true, Cmd: "set_limit_retro_fps", Version: Version, Phase: Phase, State: st}
		return marshalLine(resp)
	case "set_cursor_prefs":
		st := state.SetCursorPrefs(statePath, req.CursorMode, req.CursorSpeed)
		if rSrv != nil && st.CursorSpeed > 0 {
			rSrv.SetCursorSpeed(st.CursorSpeed)
		}
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: "set_cursor_prefs", Version: Version, Phase: Phase, State: st})
	case "set_require_pin":
		// enabled: true asks for the PIN on the web pages and the phone remote; false (the default) does not.
		on := req.Enabled != nil && *req.Enabled
		st := state.SetRequirePIN(statePath, on)
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: st})
	case "diag_export":
		// path: a folder or .zip file; empty = the first USB drive, else the data folder.
		file, err := diag.Export(diagDest(req.Path, statePath), diag.DefaultOptions(statePath, Version))
		if err != nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: err.Error()})
		}
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, ExportFile: file})
	case "set_bg_per_system":
		// enabled: true (default) gives each console its own arcade background.
		on := req.Enabled == nil || *req.Enabled
		st := state.SetBgPerSystem(statePath, on)
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: st})
	case "set_access":
		// safe_pct (0, 3, 5, 7, 10), high_contrast, thick_focus: every field is optional.
		a, e := SetAccess(statePath, req.SafePct, req.HighContrast, req.ThickFocus)
		if e != "" {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: e, Access: &a})
		}
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, Access: &a})
	case "set_lang":
		// action: "es" or "en".
		st, ok := state.SetLang(statePath, req.Action)
		if !ok {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: "idioma no valido (es, en)", State: st})
		}
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: st})
	case "set_screen_off":
		// delta = minutes of no input before the screen turns off (0 = never; 5, 10, 15, 30, 60).
		st, ok := state.SetScreenOffMin(statePath, req.Delta)
		if !ok {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: "minutos no validos (0, 5, 10, 15, 30, 60)", State: st})
		}
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: st})
	case "set_pad_map":
		// action: accept|back|mode|menu with delta = SDL button number, or action "reset" for the defaults.
		var st state.State
		if strings.ToLower(strings.TrimSpace(req.Action)) == "reset" {
			st = state.ResetPadMap(statePath)
		} else {
			var err error
			st, err = state.SetPadMapButton(statePath, req.Action, req.Delta)
			if err != nil {
				return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: err.Error(), State: st})
			}
		}
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: st})
	case "pads_report", "pad_save_mapping", "pad_clear_mapping", "pad_swap_ab_global", "pad_swap_ab", "set_player_order", "swap_players", "clear_player_order":
		return padCommand(req.Cmd, arcLauncher, strings.TrimSpace(req.GUID), req.Name, req.Mapping, req.GUIDs, req.Indexes, req.PlayerA, req.PlayerB, req.Enabled)
	case "set_ui_prefs":
		st := state.SetUIPrefs(statePath, req.Theme, req.ShowQR, req.ShowClock, req.ShowTags, req.ScalePct, req.Resolution)
		if strings.TrimSpace(req.OSKMode) != "" {
			st = state.SetOSKMode(statePath, req.OSKMode)
		}
		if req.SetupDone != nil {
			st = state.SetSetupDone(statePath, *req.SetupDone)
		}
		res := strings.TrimSpace(req.Resolution)
		if !req.DryRun && (res == "auto") {
			// 0.8.5: "Automatico" = the panel's own mode (the one marked preferred), not a fixed size.
			if _, err := exec.LookPath("xrandr"); err == nil {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				q := exec.CommandContext(ctx, "xrandr", "--query")
				q.Env = append(os.Environ(), "DISPLAY=:0")
				raw, _ := q.Output()
				for _, o := range hardware.ParseXrandr(string(raw)) {
					if !o.Connected || !o.Active {
						continue
					}
					cmd := exec.CommandContext(ctx, "xrandr", "--output", o.Name, "--auto")
					cmd.Env = append(os.Environ(), "DISPLAY=:0")
					if err := cmd.Run(); err != nil {
						log.Printf("aegisd: xrandr --output %s --auto: %v", o.Name, err)
					}
				}
				cancel()
			}
		} else if !req.DryRun && (res == "1280x720" || res == "1280x800" || res == "1920x1080" || res == "1024x768") {
			if _, err := exec.LookPath("xrandr"); err == nil {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				cmd := exec.CommandContext(ctx, "xrandr", "-s", res)
				cmd.Env = append(os.Environ(), "DISPLAY=:0")
				if err := cmd.Run(); err != nil {
					log.Printf("aegisd: xrandr -s %s: %v", res, err)
				}
				cancel()
			}
		}
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: "set_ui_prefs", Version: Version, Phase: Phase, State: st})
	case "apps_add_streaming":
		// The "Agregar apps de streaming" button: installs the seven templates (no network). Safe to repeat.
		added, st := apps.AddStreamingApps(statePath)
		if len(added) > 0 {
			state.RequestBackup()
		}
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: st, Apps: apps.Catalog(statePath), Added: added})
	case "app_toggle_hidden":
		_, st := state.ToggleHiddenApp(statePath, req.ID)
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: "app_toggle_hidden", Version: Version, Phase: Phase, State: st, Apps: apps.Catalog(statePath)})
	case "set_wallpaper_preset":
		st := state.SetWallpaperPreset(statePath, req.Target, req.Preset)
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: "set_wallpaper_preset", Version: Version, Phase: Phase, State: st})
	case "power_action":
		act := strings.ToLower(strings.TrimSpace(req.Action))
		if act != "restart_ui" && act != "reboot" && act != "poweroff" {
			return marshalLine(StatusResponse{OK: false, Cmd: "power_action", Error: "invalid power action"})
		}
		if !req.DryRun {
			go func(action string) {
				defer recoverTo("power_action")
				time.Sleep(180 * time.Millisecond)
				switch action {
				case "restart_ui":
					runWithTimeout(5*time.Second, "pkill", "-x", "aegis-ui")
				case "reboot":
					systemPowerAction("reboot")
				case "poweroff":
					systemPowerAction("poweroff") // see shutdown.go
				}
			}(act)
		}
		return marshalLine(StatusResponse{OK: true, Cmd: "power_action", Version: Version, Phase: Phase, State: state.Load(statePath)})
	case "install_disks":
		if instSvc == nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: "installer_disabled"})
		}
		is := instSvc.RefreshDisks()
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, Install: &is})
	case "install_status":
		if instSvc == nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: "installer_disabled"})
		}
		is := instSvc.Status()
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, Install: &is})
	case "install_start":
		if instSvc == nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: "installer_disabled"})
		}
		if installedSystem() {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: "ya_instalado"})
		}
		copyArc := true
		if req.CopyArcade != nil {
			copyArc = *req.CopyArcade
		}
		is, err := instSvc.StartInstallConfirmed(req.Device, copyArc, req.ConfirmWipe)
		resp := StatusResponse{OK: err == nil, Cmd: req.Cmd, Version: Version, Phase: Phase, Install: &is}
		if err != nil {
			resp.Error = err.Error()
		}
		return marshalLine(resp)
	case "retro_cmd":
		ok := false
		if rSrv != nil {
			ok = rSrv.SendRetroCommand(req.Action)
		}
		if ok && req.Action == "QUIT" && arcLauncher != nil {
			arcLauncher.Stop()
		}
		resp := StatusResponse{OK: ok, Cmd: "retro_cmd", Version: Version, Phase: Phase, Arcade: arcadeSnap()}
		if !ok {
			resp.Error = "invalid retro action"
		}
		return marshalLine(resp)
	case "arcade_stop":
		arcade.CancelImport() // 0.8.7: also stops an import that is running
		if arcLauncher != nil {
			arcLauncher.Stop()
		}
		resp := StatusResponse{OK: true, Cmd: "arcade_stop", Version: Version, Phase: Phase, Arcade: arcadeSnap()}
		return marshalLine(resp)
	case "setup_complete":
		done := true
		if req.SetupDone != nil {
			done = *req.SetupDone
		}
		st := state.SetSetupDone(statePath, done)
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: "setup_complete", Version: Version, Phase: Phase, State: st})
	case "arcade_set_core":
		if arcRepo == nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: "arcade_disabled"})
		}
		st := state.SetCoreOverride(statePath, req.System, req.File, req.Core)
		invalidateGames(arcRepo)
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: st, Arcade: arcadeSnap()})
	case "arcade_delete_rom":
		if arcRepo == nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: "arcade_disabled"})
		}
		ok := arcRepo.DeleteRom(req.System, req.File)
		resp := StatusResponse{OK: ok, Cmd: req.Cmd, Version: Version, Phase: Phase, Arcade: arcadeSnap()}
		if !ok {
			resp.Error = "delete_failed"
		}
		return marshalLine(resp)
	case "arcade_scrape":
		if arcRepo == nil {
			resp := StatusResponse{OK: false, Cmd: "arcade_scrape", Error: "arcade_disabled"}
			return marshalLine(resp)
		}
		startScrape(arcRepo, req.Base)
		resp := StatusResponse{OK: true, Cmd: "arcade_scrape", Version: Version, Phase: Phase, Arcade: arcadeSnap()}
		return marshalLine(resp)
	case "arcade_scrape_cancel":
		// The TV asks to stop the cover search; progress shows "Cancelado" once it stops.
		cancelScrape()
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, Arcade: arcadeSnap()})
	case "arcade_import_bios_dir":
		if arcRepo == nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: "arcade_disabled"})
		}
		if err := arcade.StartImportBiosDir(arcRepo, req.Dir); err != nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: err.Error(), Arcade: arcadeSnap()})
		}
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, Arcade: arcadeSnap()})
	case "arcade_usb_import":
		if arcRepo == nil {
			resp := StatusResponse{OK: false, Cmd: "arcade_usb_import", Error: "arcade_disabled"}
			return marshalLine(resp)
		}
		impRep := arcade.ImportFromUSBReport(arcRepo, arcade.DefaultUSBVolumes())
		invalidateGames(arcRepo)
		resp := StatusResponse{OK: impRep.Failed == 0, Cmd: "arcade_usb_import", Version: Version, Phase: Phase, Arcade: arcadeSnap(), USBSummary: impRep.Summary}
		if impRep.Failed > 0 {
			resp.Error = strings.Join(impRep.Errors, "; ")
			if resp.Error == "" {
				resp.Error = "usb_import_failed"
			}
			log.Printf("aegisd: arcade_usb_import: %d failed: %s", impRep.Failed, resp.Error)
		}
		return marshalLine(resp)
	case "explorer_volumes":
		vols := arcade.ListStorageVolumes(arcRepo)
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, Volumes: vols})
	case "explorer_browse":
		p := strings.TrimSpace(req.Path)
		if p == "" {
			vols := arcade.ListStorageVolumes(arcRepo)
			for _, v := range vols {
				if !v.IsPrimary {
					p = v.MountPoint
					break
				}
			}
			if p == "" && len(vols) > 0 {
				p = vols[0].MountPoint
			}
		}
		entries, err := arcade.BrowsePath(p)
		resp := StatusResponse{OK: err == nil, Cmd: req.Cmd, Version: Version, Phase: Phase, ExplorerPath: p, Entries: entries}
		if err != nil {
			resp.Error = err.Error()
		}
		return marshalLine(resp)
	case "arcade_classify":
		// R3 (e): the person picked the console of a file the import left unclassified.
		if arcRepo == nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: "arcade_disabled"})
		}
		rep, err := arcade.ClassifyInto(arcRepo, statePath, req.Path, req.System, req.Target)
		if err != nil && rep.ImportedRoms == 0 && rep.Failed == 0 {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: err.Error()})
		}
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: err == nil, Cmd: req.Cmd, Version: Version, Phase: Phase, Arcade: arcadeSnap(), ImportReport: &rep})
	case "apps_add_media_server":
		// R3 (a): Jellyfin or Plex shortcut. type = jellyfin|plex, url = what the person typed.
		capp, err := apps.AddMediaServerApp(req.Type, req.URL, statePath)
		if err != nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: err.Error()})
		}
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: state.Load(statePath), Apps: apps.Catalog(statePath), Added: []string{capp.ID}})
	case "explorer_import":
		if arcRepo == nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: "arcade_disabled"})
		}
		autoSc := true
		if req.AutoScrape != nil {
			autoSc = *req.AutoScrape
		}
		if req.Async {
			importTracker.mu.Lock()
			if importTracker.state.Importing {
				importTracker.mu.Unlock()
				return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: "import_already_running"})
			}
			importTracker.state = ArcadeImportState{Importing: true}
			importTracker.mu.Unlock()
			go func(srcP, tgtDisk string, doScrape bool) {
				defer recoverTo("arcade_import")
				rep, err := arcade.SmartImport(arcRepo, statePath, srcP, tgtDisk, false)
				if err == nil {
					state.RequestBackup()
				}
				errMsg := ""
				if err != nil {
					errMsg = err.Error()
				} else if len(rep.Errors) > 0 {
					errMsg = rep.Errors[0]
				}
				importTracker.mu.Lock()
				importTracker.state = ArcadeImportState{
					Importing:    false,
					Done:         true,
					ImportedRoms: rep.ImportedRoms,
					Extracted:    rep.ExtractedPacks,
					CopiedBios:   rep.CopiedBios,
					TargetRoot:   rep.TargetRoot,
					Error:        errMsg,
				}
				importTracker.mu.Unlock()
				if err == nil && doScrape && rep.ImportedRoms > 0 {
					if ctx := claimScrape(); ctx != nil {
						scrapeWith(ctx, arcRepo, "")
					}
				}
			}(req.Path, req.Target, autoSc)
			return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, Arcade: arcadeSnap()})
		}
		rep, err := arcade.SmartImport(arcRepo, statePath, req.Path, req.Target, autoSc)
		if err != nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: err.Error()})
		}
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: state.Load(statePath), Arcade: arcadeSnap(), ImportReport: &rep})
	case "events":
		var evs []remote.RemoteEvent
		if rSrv != nil {
			evs = rSrv.PopEvents()
		}
		resp := StatusResponse{OK: true, Cmd: "events", Version: Version, Phase: Phase, Events: evs}
		return marshalLine(resp)
	case "regen_pin":
		if rSrv != nil {
			rSrv.RegeneratePIN()
			rSnap = rSrv.Snapshot()
		}
		state.RequestBackup()
		resp := StatusResponse{OK: true, Cmd: "regen_pin", Version: Version, Phase: Phase, UInputOK: uinputOK, Remote: rSnap}
		return marshalLine(resp)
	case "notify_console":
		if rSrv != nil {
			rSrv.NotifyConsole(req.System)
		}
		resp := StatusResponse{OK: true, Cmd: "notify_console", Version: Version, Phase: Phase}
		return marshalLine(resp)
	case "backup":
		ok := state.PersistBackup()
		resp := StatusResponse{OK: ok, Cmd: "backup", Version: Version, Phase: Phase}
		if !ok {
			resp.Error = "filetool failed or missing"
		}
		return marshalLine(resp)
	case "hw_status", "hw_wifi_scan", "hw_wifi_connect", "hw_wifi_disconnect", "hw_bt_power", "hw_bt_scan", "hw_bt_connect", "hw_bt_disconnect", "hw_audio_select", "hw_audio_volume":
		if hwSvc == nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: "hw_disabled"})
		}
		var err error
		switch req.Cmd {
		case "hw_wifi_scan":
			_, err = hwSvc.ScanWiFi()
		case "hw_wifi_connect":
			_, err = hwSvc.ConnectWiFiOpt(req.SSID, req.Password, req.Hidden)
		case "hw_wifi_disconnect":
			_, err = hwSvc.DisconnectWiFi()
		case "hw_bt_power":
			en := true
			if req.Enabled != nil {
				en = *req.Enabled
			}
			_, err = hwSvc.SetBTPower(en)
		case "hw_bt_scan":
			_, err = hwSvc.ScanBT(5)
		case "hw_bt_connect":
			_, err = hwSvc.ConnectBT(req.MAC)
		case "hw_bt_disconnect":
			_, err = hwSvc.DisconnectBT(req.MAC)
		case "hw_audio_select":
			_, err = hwSvc.SelectAudioSink(req.ID, statePath)
		case "hw_audio_volume":
			_, err = hwSvc.SetVolume(req.Percent, statePath)
		}
		if err == nil && (req.Cmd == "hw_wifi_connect" || req.Cmd == "hw_audio_select") {
			state.RequestBackup()
		}
		snap := hwSvc.Snapshot(statePath)
		resp := StatusResponse{OK: err == nil, Cmd: req.Cmd, Version: Version, Phase: Phase, State: state.Load(statePath), Hardware: snap}
		if err != nil {
			resp.Error = err.Error()
		}
		return marshalLine(resp)
	case "display_info", "display_set_mode", "display_set_resolution", "display_confirm", "display_revert":
		// Screens: action = mode name (primary_only, duplicate, extend, secondary_only); device = output name;
		// resolution = "1920x1080" or "1920x1080@60". Changes revert by themselves unless display_confirm follows.
		if hwSvc == nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: "hw_disabled"})
		}
		var st hardware.DisplayStatus
		var derr error
		switch req.Cmd {
		case "display_set_mode":
			st, derr = hwSvc.SetDisplayMode(strings.TrimSpace(req.Action), statePath)
		case "display_set_resolution":
			size, rateText, _ := strings.Cut(strings.TrimSpace(req.Resolution), "@")
			rate, _ := strconv.ParseFloat(rateText, 64)
			st, derr = hwSvc.SetResolution(strings.TrimSpace(req.Device), size, rate, statePath)
		case "display_confirm":
			st, derr = hwSvc.ConfirmDisplay()
			if derr == nil {
				state.RequestBackup()
			}
		case "display_revert":
			derr = hwSvc.RevertDisplay()
			st = hwSvc.DisplayInfo()
		default:
			st = hwSvc.DisplayInfo()
		}
		resp := StatusResponse{OK: derr == nil, Cmd: req.Cmd, Version: Version, Phase: Phase, State: state.Load(statePath), Display: &st}
		if derr != nil {
			resp.Error = derr.Error()
		}
		return marshalLine(resp)
	case "hw_autodetect":
		if hwSvc == nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: "hw_disabled"})
		}
		rep := hwSvc.AutoDetectAndInstall()
		snap := hwSvc.Snapshot(statePath)
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, Hardware: snap, AutoDetect: &rep})
	case "app_add_custom":
		if _, st, err := apps.CreateCustomApp(req.URL, req.Title, "", statePath); err != nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: err.Error()})
		} else {
			state.RequestBackup()
			return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: st, Apps: apps.Catalog(statePath)})
		}
	case "app_install_native":
		pkg := strings.TrimSpace(req.Path)
		if pkg == "" {
			pkg = strings.TrimSpace(req.ID)
		}
		if _, st, err := apps.InstallNativeApp(pkg, req.Title, "", statePath); err != nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: err.Error()})
		} else {
			state.RequestBackup()
			return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: st, Apps: apps.Catalog(statePath)})
		}
	case "app_import_manifest":
		if _, st, err := apps.ImportManifestURL(req.URL, statePath, nil); err != nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: err.Error()})
		} else {
			state.RequestBackup()
			return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: st, Apps: apps.Catalog(statePath)})
		}
	case "bundle_import":
		if _, err := apps.ImportBundle(req.Path, statePath, arcRepo, true); err != nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: err.Error()})
		}
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: state.Load(statePath), Apps: apps.Catalog(statePath), Arcade: arcadeSnap()})
	case "bundle_usb_scan":
		n := apps.AutoImportUSBBundles(arcade.DefaultUSBVolumes(), statePath, arcRepo)
		if n > 0 {
			state.RequestBackup()
		}
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: state.Load(statePath), Apps: apps.Catalog(statePath), Arcade: arcadeSnap(), Pending: apps.ListPending()})
	case "pending_list":
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, Pending: apps.ListPending()})
	case "pending_approve":
		// The confirmation screen sends the request id in "id". Apps and settings are applied only now.
		rep, err := apps.ApprovePending(strings.TrimSpace(req.ID), statePath, arcRepo)
		if err != nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: err.Error(), Pending: apps.ListPending()})
		}
		state.RequestBackup()
		resp := StatusResponse{OK: rep.Failed == 0, Cmd: req.Cmd, Version: Version, Phase: Phase, State: state.Load(statePath), Apps: apps.Catalog(statePath), Pending: apps.ListPending()}
		if rep.Failed > 0 {
			resp.Error = strings.Join(rep.Errors, " | ")
		}
		return marshalLine(resp)
	case "bundle_export":
		// path: folder or .zip file (for example a USB drive). action: "bios,roms,covers,wifi_names,wifi_full".
		// This is the only channel that may include Wi-Fi passwords (wifi_full): the socket is local to the device.
		opts := apps.ParseExportFlags(req.Action, apps.ExportOptions{StatePath: statePath, Repo: arcRepo, Name: req.Title}, true)
		rep, file, err := apps.ExportBundleToPath(req.Path, opts)
		if err != nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: err.Error(), Export: &rep})
		}
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, Export: &rep, ExportFile: file})
	case "bundle_config_undo":
		// Puts back the settings an accepted bundle replaced (theme, size, cursor, keyboard, app order, cores).
		if err := apps.UndoBundleConfig(statePath); err != nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: err.Error()})
		}
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: state.Load(statePath), Apps: apps.Catalog(statePath)})
	case "pending_reject":
		if err := apps.RejectPending(strings.TrimSpace(req.ID)); err != nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: err.Error(), Pending: apps.ListPending()})
		}
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, Pending: apps.ListPending()})
	case "app_remove_custom":
		st := state.RemoveCustomApp(statePath, req.ID)
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: st, Apps: apps.Catalog(statePath)})
	case "app_reorder":
		cur := apps.Catalog(statePath)
		order := make([]string, 0, len(cur))
		for _, a := range cur {
			order = append(order, a.ID)
		}
		if req.Delta != 0 && req.ID != "" {
			for i, oid := range order {
				if oid == req.ID {
					j := i + req.Delta
					if j >= 0 && j < len(order) {
						order[i], order[j] = order[j], order[i]
					}
					break
				}
			}
		}
		st := state.SaveAppOrder(statePath, order)
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: st, Apps: apps.Catalog(statePath)})
	case "set_wallpaper":
		st := state.SetWallpapers(statePath, "", "", req.Type == "streaming", req.Type == "arcade")
		state.RequestBackup()
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, State: st})
	case "backup_usb", "restore_plan", "restore_apply", "backup_status", "backup_list":
		// Wave 4a. The three jobs start in the background and answer at once; backup_status shows how far they are.
		var job BackupJob
		started := true
		switch req.Cmd {
		case "backup_usb":
			job, started = startBackup(statePath, arcLauncher, req.Path)
		case "restore_plan":
			job, started = startPlan(statePath, arcLauncher, req.Path)
		case "restore_apply":
			job, started = startRestore(statePath, arcLauncher, req.Path)
		case "backup_list":
			return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase, Backups: listBackups(statePath, arcLauncher), Backup: func() *BackupJob { j := backupSnapshot(); return &j }()})
		default:
			job = backupSnapshot()
		}
		resp := StatusResponse{OK: started, Cmd: req.Cmd, Version: Version, Phase: Phase, Backup: &job}
		if !started {
			resp.Error = job.Code
			if resp.Error == "" {
				resp.Error = "backup_busy"
			}
		}
		return marshalLine(resp)
	case "update_status", "update_list", "update_check", "update_apply", "update_confirm", "update_rollback", "update_ack_failed", "update_reboot":
		return updateCommand(req.Cmd, req.Path, req.DryRun)
	case "retro_prefs_get", "retro_pref_set", "retro_prefs_reset", "retro_caps", "remap_save", "remap_clear":
		return retroCommand(line, statePath, arcLauncher) // wave 7, retro_cmds.go
	case "audio_sources", "audio_source_set", "audio_input_volume", "audio_input_mute", "audio_input_test":
		return audioCommand(line, statePath, hwSvc) // 0.9.1, audio_cmds.go
	case "hw_bt_forget", "hw_wifi_saved", "hw_wifi_forget", "hw_net_info", "hw_net_test", "hw_audio_mute", "hw_audio_test",
		"sys_about", "sys_storage", "sys_usb_eject", "sys_logs", "sys_reset_settings", "sys_time_get", "sys_time_set", "sys_time_sync":
		return sysCommand(line, statePath, hwSvc, arcRepo, arcLauncher) // wave 7 C, sys_cmds.go
	case "cursor_state":
		// R4-c M-3: the TV says when it shows or hides its cursor, so the phone's OK never clicks on an invisible one.
		if rSrv != nil && req.Visible != nil {
			rSrv.SetTVCursor(*req.Visible)
		}
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase})
	case "power_key", "power_key_ack", "power_key_cancel":
		return powerKeyCommand(line) // 0.8.1, powerkey.go
	case "power_caps", "power_set", "power_pending", "power_cancel":
		return powerCommand(line, statePath) // wave 7, power_cmds.go
	case "ui_pref_set":
		return uiPrefCommand(line, statePath) // wave 7, retro_cmds.go
	case "safe_mode_clear":
		if err := clearSafeMode(!req.DryRun); err != nil {
			return marshalLine(StatusResponse{OK: false, Cmd: req.Cmd, Error: err.Error()})
		}
		return marshalLine(StatusResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase})
	case "update_auto_get", "update_auto_set":
		return updateAutoCommand(line) // 0.9.1, update_auto.go
	case "update_iso_probe", "update_iso_scan", "update_iso_check", "update_iso_apply", "update_iso_status":
		return isoCommand(line) // 0.9.1, iso_cmds.go
	case "update_net_check", "update_net_download", "update_net_cancel", "update_net_status", "update_source_set", "update_pkg_sig":
		return updateNetCommand(line) // wave 7 D, update_net_cmds.go
	case "drivers_scan", "drivers_install", "drivers_status", "drivers_nvidia_info", "drivers_nvidia_install":
		return driversCommand(line) // 0.8.3, driver_cmds.go
	default:
		resp := StatusResponse{OK: false, Cmd: req.Cmd, Error: "unknown cmd"}
		return marshalLine(resp)
	}
}

func serveConn(c net.Conn, statePath string, rSrv *remote.Server, uinputOK bool, arcRepo *arcade.Repository, arcLauncher *arcade.Launcher, appLauncher *apps.Launcher, hwSvc *hardware.Service, instSvc *installer.Service) {
	defer c.Close()
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 8192), 1048576)
	for {
		// One line may take up to 60 s to arrive; the TV sends a request right after it connects.
		_ = c.SetReadDeadline(time.Now().Add(60 * time.Second))
		if !sc.Scan() {
			return
		}
		_ = c.SetWriteDeadline(time.Now().Add(60 * time.Second))
		out := safeHandleLine(sc.Text(), func(l string) []byte {
			return handleLine(l, statePath, rSrv, uinputOK, arcRepo, arcLauncher, appLauncher, hwSvc, instSvc)
		})
		if _, err := c.Write(out); err != nil {
			return
		}
	}
}

func runServe(sockPath, statePath string) error {
	if os.Getenv("XDG_RUNTIME_DIR") == "" {
		cand := fmt.Sprintf("/run/user/%d", os.Getuid())
		if info, err := os.Stat(cand); err == nil && info.IsDir() {
			_ = os.Setenv("XDG_RUNTIME_DIR", cand)
		}
	}
	var sink uinput.Sink
	uinputOK := false
	if ls, err := uinput.OpenLinux(); err != nil {
		fmt.Fprintf(os.Stderr, "uinput disabled: %v\n", err)
	} else {
		sink = ls
		uinputOK = true
		defer ls.Close()
	}

	savedExtra := state.Load(statePath).ExtraArcadeDirs
	arcade.EnsureExtraDisksMounted(savedExtra)
	arcRepo := arcade.NewRepository("", "")
	arcRepo.ExtraRoots = func() []string { return state.Load(statePath).ExtraArcadeDirs }
	go func() { // P2-5: *.part older than 1 h are leftovers of a cut copy
		defer recoverTo("clean_parts")
		if n := arcRepo.CleanOrphanParts(time.Hour); n > 0 {
			log.Printf("aegisd: removed %d orphan .part files", n)
		}
	}()
	arcRepo.CoreOverrideFn = func(sys, file string) string { return state.CoreOverrideFor(state.Load(statePath), sys, file) }
	_ = os.MkdirAll(arcRepo.RomsDir(), 0o755)
	_ = os.MkdirAll(arcRepo.BiosDir(), 0o755)
	_ = os.MkdirAll(arcRepo.CoversDir(), 0o755)

	var rSrv *remote.Server
	arcLauncher := arcade.NewLauncher(arcRepo, func(sys string) {
		if rSrv != nil {
			rSrv.NotifyConsole(sys)
		}
	})
	// Any physical pad plays any emulator: phones keep their player number, physical pads take the free ones,
	// and RetroArch gets the same controller list the TV uses (plus the user's own file).
	arcLauncher.PhoneSlots = func() []int {
		if rSrv == nil {
			return nil
		}
		return rSrv.ConnectedSlots()
	}
	if ad := findAssetsDir(); ad != "" {
		arcLauncher.PadDBFiles = append(arcLauncher.PadDBFiles, filepath.Join(ad, "gamecontrollerdb.txt"))
	}
	arcLauncher.PadDBFiles = append(arcLauncher.PadDBFiles, filepath.Join(filepath.Dir(statePath), "gamecontrollerdb.txt"))
	// Pad settings (own mappings, swap A/B, player order) travel with the state backup.
	arcLauncher.PadStorePath = filepath.Join(filepath.Dir(statePath), "pads.json")
	migratePads(filepath.Join(arcLauncher.ConfigRoot, "aegis_pads.json"), arcLauncher.PadStorePath)
	initPowerKey()                 // 0.8.1: power button
	initW7(statePath, arcLauncher) // wave 7: game settings, remaps, energy (w7 files)
	appLauncher := apps.NewLauncher(filepath.Dir(statePath))
	powerArc, powerApp = arcLauncher, appLauncher
	hwSvc := hardware.NewService(filepath.Dir(statePath))
	apps.BundleRepo = arcRepo
	apps.ListSavedWiFi = func() ([]apps.BundleWiFi, error) {
		return apps.ReadSavedWiFi(filepath.Join(filepath.Dir(statePath), "wpa_supplicant.conf"))
	}
	// Lets an accepted bundle join the Wi-Fi networks it lists.
	apps.ApplyWiFi = func(ssid, psk string) error {
		_, err := hwSvc.ConnectWiFi(ssid, psk)
		return err
	}
	instSvc := installer.NewService()
	powerInst = instSvc
	instSvc.Version = Version
	stopUpdate := startUpdateWatcher()
	defer close(stopUpdate)
	startAutoUpdateCheck() // 0.9.1: ask GitHub once (no download)
	go hwSvc.AutoDetectAndInstall()
	go hwSvc.ApplySavedAudio(statePath)
	go hwSvc.ApplySavedDisplay(statePath)
	go initSys(statePath, hwSvc) // wave 7 C: time zone at start, clock from the network
	go apps.AutoImportUSBBundles(arcade.DefaultUSBVolumes(), statePath, arcRepo)

	var wm *arcade.WebManager
	wm = arcade.NewWebManager(arcRepo, arcLauncher, func() (string, string) {
		if rSrv == nil {
			return remote.LocalIP().String(), "----"
		}
		snap := rSrv.Snapshot()
		return snap.IP, snap.PIN
	})
	wm.StatePath = statePath

	var err error
	rSrv, err = remote.NewServer(remote.Config{
		StateDir:    filepath.Dir(statePath),
		AssetsDir:   findAssetsDir(),
		EnableMDNS:  true,
		CursorSpeed: state.Load(statePath).CursorSpeed,
		Sink:        sink,
		// The PIN is optional and off by default; the choice lives in state.json (require_pin).
		PINRequired:    pinRequiredCache(statePath),
		SetPINRequired: func(on bool) { state.SetRequirePIN(statePath, on); state.RequestBackup() },
		PowerStatus:    w7PowerStatus, // wave 7: the "power" block of /api/status (Wake-on-LAN)
		CursorMode:     func() string { return state.Load(statePath).CursorMode },
		ListApps: func() []remote.AppInfo { // the phone's Apps tab (cmd "apps"): the TV's real, visible apps
			var out []remote.AppInfo
			for _, a := range apps.Catalog(statePath) {
				if !a.Hidden {
					out = append(out, remote.AppInfo{ID: a.ID, Name: a.Name, Kind: a.Kind, Color: a.ColorHex})
				}
			}
			return out
		},
		RegisterHTTPRoutes: func(mux *http.ServeMux) {
			wm.RegisterRoutes(mux)
			appLauncher.RegisterRoutes(mux, func() { arcLauncher.Stop() }, func() bool {
				return state.Load(statePath).SwitchHDMI720p
			}, statePath)
			hwSvc.RegisterRoutes(mux, statePath)
			instSvc.RegisterRoutes(mux)
			registerUpdateRoutes(mux, pinRequiredCache(statePath))
			apps.RegisterThemeRoutes(mux, statePath, func() { state.RequestBackup() })
		},
		OnEvent: func(ev remote.RemoteEvent) {
			switch ev.Type {
			case "home":
				arcLauncher.Stop()
				appLauncher.Stop()
			case "launch":
				if ev.Value == "retroarch" {
					appLauncher.Stop()
					if rSrv != nil {
						rSrv.NotifyConsole("tv")
					}
				} else if ev.Value != "settings" {
					// R4-c M-1/M-2: an id that does not exist or is hidden must not stop the running game.
					if !launchTargetOK(ev.Value, statePath) {
						return
					}
					arcLauncher.Stop()
					st := state.Load(statePath)
					_, _ = appLauncher.LaunchAppWithState(ev.Value, "", statePath, st.SwitchHDMI720p)
				}
			}
		},
	})
	if err != nil {
		return err
	}
	if err := rSrv.Start(); err != nil {
		return err
	}
	defer rSrv.Close()
	defer arcLauncher.Stop()
	defer appLauncher.Stop()
	fmt.Printf("aegisd serve ready: uinput=%v pin=%s arcade=%s\n", uinputOK, rSrv.GetPIN(), arcRepo.BaseDir)

	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return err
	}
	if err := os.Chmod(sockPath, 0o666); err != nil {
		log.Printf("aegisd: chmod socket: %v", err)
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		defer recoverTo("signal")
		<-sigCh
		cancelScrape()
		ln.Close()
		_ = os.Remove(sockPath)
		flushed := make(chan struct{})
		go func() {
			state.FlushBackup() // a backup still waiting for its 3 s pause runs now
			close(flushed)
		}()
		select {
		case <-flushed:
		case <-time.After(10 * time.Second):
			log.Printf("aegisd: backup flush still running after 10 s, leaving")
		}
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			return nil
		}
		if !connSem.tryAcquire() {
			conn.Close()
			continue
		}
		go func(conn net.Conn) {
			defer connSem.release()
			defer recoverTo("serveConn")
			serveConn(conn, statePath, rSrv, uinputOK, arcRepo, arcLauncher, appLauncher, hwSvc, instSvc)
		}(conn)
	}
}

// diagDest picks where the diagnostic zip goes: the path asked for, else the first USB drive, else the data folder.
func diagDest(asked, statePath string) string {
	if strings.TrimSpace(asked) != "" {
		return strings.TrimSpace(asked)
	}
	if vols := arcade.DefaultUSBVolumes(); len(vols) > 0 {
		return vols[0]
	}
	return filepath.Dir(statePath)
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "uso: aegisd [bump|show|serve|safe|diag [carpeta]]")
		os.Exit(2)
	}
	sub := os.Args[1]
	statePath := state.StatePath()

	switch sub {
	case "bump":
		fs := flag.NewFlagSet("bump", flag.ExitOnError)
		noBackup := fs.Bool("no-backup", false, "skip filetool.sh -b")
		_ = fs.Parse(os.Args[2:])
		st, err := state.BumpBootCounter(statePath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "bump error: %v\n", err)
			os.Exit(1)
		}
		b, _ := json.Marshal(st)
		fmt.Println(string(b))
		if !*noBackup {
			state.PersistBackup()
		}
	case "gpu-detect":
		runGPUDetect(os.Args[2:])
	case "safe":
		// Called by the boot supervisor after the interface crashed several times in a row.
		if err := state.ApplySafeMode(statePath); err != nil {
			fmt.Fprintf(os.Stderr, "safe mode error: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("safe mode: default look applied; old settings in", state.SafeModeBackupPath(statePath))
	case "diag":
		dest := ""
		if len(os.Args) > 2 {
			dest = os.Args[2]
		}
		file, err := diag.Export(diagDest(dest, statePath), diag.DefaultOptions(statePath, Version))
		if err != nil {
			fmt.Fprintf(os.Stderr, "diag error: %v\n", err)
			os.Exit(1)
		}
		fmt.Println(file)
	case "show":
		b, _ := json.Marshal(StatusResponse{
			OK:      true,
			Cmd:     "show",
			Version: Version,
			Phase:   Phase,
			State:   state.Load(statePath),
			Sys:     state.ReadSysInfo(),
		})
		fmt.Println(string(b))
	case "serve":
		fs := flag.NewFlagSet("serve", flag.ExitOnError)
		sock := fs.String("socket", "/tmp/aegisd.sock", "unix socket path")
		_ = fs.Parse(os.Args[2:])
		if err := runServe(*sock, statePath); err != nil {
			fmt.Fprintf(os.Stderr, "serve error: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "subcomando desconocido: %s\n", sub)
		os.Exit(2)
	}
}

// Games revision: bumps when main.go invalidates the cache or when the list content changes
// (other packages invalidate the arcade cache too, so a cheap fingerprint of the list is also checked).
var gamesRevState = struct {
	mu   sync.Mutex
	rev  int64
	hash uint64
}{rev: time.Now().UnixMilli()} // per-start base: a restarted aegisd never repeats a revision the TV holds

func invalidateGames(r *arcade.Repository) {
	if r != nil {
		r.InvalidateCache()
	}
	gamesRevState.mu.Lock()
	gamesRevState.rev++
	gamesRevState.mu.Unlock()
}

func gamesRevision(games []arcade.GameEntry) int64 {
	h := fnv.New64a()
	for i := range games {
		g := &games[i]
		for _, s := range [...]string{g.Title, g.SystemKey, g.CoreName, g.RomPath, g.CoverPath, g.BackdropPath} {
			h.Write([]byte(s))
			h.Write([]byte{0})
		}
		var b [3]byte
		if g.HasCover {
			b[0] = 1
		}
		b[1] = byte(g.Players)
		if g.PlayersKnown {
			b[2] = 1
		}
		h.Write(b[:])
	}
	sum := h.Sum64()
	gamesRevState.mu.Lock()
	defer gamesRevState.mu.Unlock()
	if sum != gamesRevState.hash {
		gamesRevState.hash = sum
		gamesRevState.rev++
	}
	return gamesRevState.rev
}

// connSem caps simultaneous clients of the Unix socket.
type connLimit chan struct{}

var connSem = make(connLimit, 16)

func (l connLimit) tryAcquire() bool {
	select {
	case l <- struct{}{}:
		return true
	default:
		return false
	}
}

func (l connLimit) release() { <-l }

// runWithTimeout runs a command and logs a failure; the command is killed after d.
func runWithTimeout(d time.Duration, name string, args ...string) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	if err := exec.CommandContext(ctx, name, args...).Run(); err != nil {
		log.Printf("aegisd: %s: %v", name, err)
	}
}

// Cover search: one at a time, cancelable from the TV (arcade_scrape_cancel) and on shutdown.
var scrapeCancel context.CancelFunc // guarded by scrapeTracker.mu
var scrapeLastCurrent string        // last progress text of the running search; guarded by scrapeTracker.mu

// claimScrape marks a search as started and returns its context, or nil when one is already running.
func claimScrape() context.Context {
	scrapeTracker.mu.Lock()
	defer scrapeTracker.mu.Unlock()
	if scrapeTracker.state.Scraping {
		return nil
	}
	scrapeTracker.state = ArcadeScrapeState{Scraping: true, Current: "Iniciando..."}
	scrapeLastCurrent = ""
	ctx, cancel := context.WithCancel(context.Background())
	scrapeCancel = cancel
	return ctx
}

func cancelScrape() {
	scrapeTracker.mu.Lock()
	if scrapeCancel != nil {
		scrapeCancel()
	}
	scrapeTracker.mu.Unlock()
}

// startScrape begins a search in the background unless one is running.
func startScrape(repo *arcade.Repository, base string) {
	if ctx := claimScrape(); ctx != nil {
		go scrapeWith(ctx, repo, base)
	}
}

// scrapeWith runs the search claimed by claimScrape and records the result.
func scrapeWith(ctx context.Context, repo *arcade.Repository, base string) {
	dl := arcade.RunScraperContext(ctx, repo, base, nil, func(p arcade.ScrapeProgress) {
		scrapeTracker.mu.Lock()
		scrapeLastCurrent = p.Current
		scrapeTracker.state = ArcadeScrapeState{
			Scraping:   true,
			Done:       p.Done,
			Total:      p.Total,
			Downloaded: p.Downloaded,
			Current:    p.Current,
		}
		scrapeTracker.mu.Unlock()
	})
	scrapeTracker.mu.Lock()
	scrapeTracker.state.Scraping = false
	scrapeTracker.state.Downloaded = dl
	if ctx.Err() != nil {
		scrapeTracker.state.Current = "Cancelado"
	} else if scrapeLastCurrent == "Sin Internet" {
		scrapeTracker.state.Current = scrapeLastCurrent
	} else {
		scrapeTracker.state.Current = "Completado"
	}
	if scrapeCancel != nil {
		scrapeCancel()
		scrapeCancel = nil
	}
	scrapeTracker.mu.Unlock()
	invalidateGames(repo)
}

// migratePads moves the pad settings of the old place (ConfigRoot/aegis_pads.json) to the new one when the new file
// does not exist yet, so settings saved before wave 3 are not lost. Failures only go to the log.
func migratePads(oldPath, newPath string) {
	if _, err := os.Stat(newPath); err == nil {
		return
	}
	raw, err := os.ReadFile(oldPath)
	if err != nil || len(raw) == 0 || len(raw) > 1<<20 {
		return
	}
	if err := arcade.ReplacePadsFile(newPath, raw); err != nil {
		log.Printf("aegisd: pads.json migration: %v", err)
		return
	}
	_ = os.Rename(oldPath, oldPath+".migrated")
}
