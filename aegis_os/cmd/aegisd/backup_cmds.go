package main

// Commands of wave 4a: back up to a USB drive, restore from it, and safe mode.
//
//	backup_usb      {path?}   start a backup to the first USB drive (or path, which must be a connected drive)
//	backup_list               list the backups on the connected drives and the undo copies (fast)
//	restore_plan    {path}    verify one backup and say what a restore would replace (a job)
//	restore_apply   {path}    restore the backup that restore_plan just checked (a job)
//	backup_status             the running or last job: stage, bytes done, result or the reason it failed
//	safe_mode_clear           leave safe mode (remove /tmp/aegis_safe_mode) and restart the interface
// The three jobs run in the background (copying a few GB to a USB drive takes minutes): the TV starts one and polls
// backup_status once a second. Safe mode: if /tmp/aegis_safe_mode exists (one line with the cause: crash_loop or
// boot_option), status carries "safe_mode": {"active": true, "reason": "..."}.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"aegis/internal/arcade"
	"aegis/internal/state"
)

const defaultSafeModeFile = "/tmp/aegis_safe_mode"

func safeModePath() string {
	if v := os.Getenv("AEGIS_SAFE_MODE_FILE"); v != "" {
		return v
	}
	return defaultSafeModeFile
}

// SafeModeInfo is the "safe_mode" object of status.
type SafeModeInfo struct {
	Active bool   `json:"active"`
	Reason string `json:"reason,omitempty"`
}

// readSafeMode reads the marker file. The reason is the first line, cut to plain lowercase letters, digits, "_" and
// "-" (at most 32); an empty or odd line is "unknown".
func readSafeMode() SafeModeInfo {
	raw, err := os.ReadFile(safeModePath())
	if err != nil {
		return SafeModeInfo{}
	}
	line, _, _ := strings.Cut(string(raw), "\n")
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(line)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		}
		if b.Len() >= 32 {
			break
		}
	}
	reason := b.String()
	if reason == "" {
		reason = "unknown"
	}
	return SafeModeInfo{Active: true, Reason: reason}
}

// BackupJob is the state of the running (or last) backup, verify or restore.
type BackupJob struct {
	Kind       string `json:"kind"` // backup | plan | restore
	Running    bool   `json:"running"`
	Done       bool   `json:"done"`
	OK         bool   `json:"ok"`
	DoneBytes  int64  `json:"done_bytes"`
	TotalBytes int64  `json:"total_bytes"`
	Code       string `json:"code,omitempty"` // why it failed: no_space, bad_checksum, no_usb, ...
	Detail     string `json:"detail,omitempty"`
	NeedMB     int64  `json:"need_mb,omitempty"`
	FreeMB     int64  `json:"free_mb,omitempty"`
	// Backup result.
	Dir     string   `json:"dir,omitempty"`
	Name    string   `json:"name,omitempty"`
	Files   int      `json:"files,omitempty"`
	Bytes   int64    `json:"bytes,omitempty"`
	Skipped []string `json:"skipped,omitempty"`
	// Plan and restore results.
	Plan    *state.RestorePlan   `json:"plan,omitempty"`
	Restore *state.RestoreResult `json:"restore,omitempty"`
}

var backupTracker = struct {
	mu       sync.Mutex
	job      BackupJob
	lastPlan *state.RestorePlan
}{}

// usbVolumes lists the connected drives. Tests replace it.
var usbVolumes = arcade.DefaultUSBVolumes

func backupSnapshot() BackupJob {
	backupTracker.mu.Lock()
	defer backupTracker.mu.Unlock()
	return backupTracker.job
}

// dataDirOf is the data folder of this state file: the system data folder for the real state file, else the folder
// beside it (tests and custom paths). Same rule as the apps package.
func dataDirOf(statePath string) string {
	if d := state.DataDir(); d != "" && statePath == state.StatePath() {
		return d
	}
	return filepath.Dir(statePath)
}

// backupConfig says where the user's data lives. Only these folders are ever written by a restore.
// The PIN file (remote.json) and the Wi-Fi passwords (wpa_supplicant.conf) are not in the list, so they are never saved.
func backupConfig(statePath string, l *arcade.Launcher) state.BackupConfig {
	sd := filepath.Dir(statePath)
	c := state.BackupConfig{
		StatePath: statePath,
		UndoDir:   filepath.Join(dataDirOf(statePath), "aegis_restore_undo"),
		Version:   Version,
		Roots: []state.BackupRoot{
			{Name: "config", Dir: sd, Only: []string{filepath.Base(statePath), "pads.json", "access.json", "gamecontrollerdb.txt", "retro_prefs.json", "system_prefs.json"}},
			{Name: "icons", Dir: filepath.Join(dataDirOf(statePath), "app_icons")},
			{Name: "wallpapers", Dir: filepath.Join(dataDirOf(statePath), "wallpapers")},
		},
	}
	// Icons of apps live in the data folder; older installs kept them beside state.json. Save both when they differ.
	if si := filepath.Join(sd, "app_icons"); si != c.Roots[1].Dir {
		c.Roots = append(c.Roots, state.BackupRoot{Name: "icons_state", Dir: si})
	}
	// Wave 7: button remaps per console and per game (retro_prefs.json is in the config list above).
	c.Roots = append(c.Roots, state.BackupRoot{Name: "remaps", Dir: remapsDir(statePath)})
	if l != nil && l.ConfigRoot != "" {
		c.Roots = append(c.Roots,
			state.BackupRoot{Name: "saves", Dir: filepath.Join(l.ConfigRoot, "saves")},
			state.BackupRoot{Name: "states", Dir: filepath.Join(l.ConfigRoot, "states")},
			state.BackupRoot{Name: "cores", Dir: filepath.Join(l.ConfigRoot, "config")}) // options of each core
	}
	return c
}

// startBackupJob runs fn in the background as the one current job. It returns false when another job still runs.
func startBackupJob(kind string, fn func(c *state.BackupConfig, set func(func(*BackupJob))) error, cfg state.BackupConfig) bool {
	backupTracker.mu.Lock()
	if backupTracker.job.Running {
		backupTracker.mu.Unlock()
		return false
	}
	backupTracker.job = BackupJob{Kind: kind, Running: true}
	backupTracker.mu.Unlock()
	set := func(f func(*BackupJob)) {
		backupTracker.mu.Lock()
		f(&backupTracker.job)
		backupTracker.mu.Unlock()
	}
	cfg.Progress = func(done, total int64) { set(func(j *BackupJob) { j.DoneBytes, j.TotalBytes = done, total }) }
	go func() {
		err := fn(&cfg, set)
		set(func(j *BackupJob) {
			j.Running, j.Done, j.OK = false, true, err == nil
			if err != nil {
				j.Code, j.Detail = "io_error", err.Error()
				if se, ok := err.(*state.StepError); ok {
					j.Code, j.Detail = se.Code, se.Detail
					j.NeedMB, j.FreeMB = (se.Need+(1<<20)-1)>>20, se.Free>>20
				}
			}
		})
	}()
	return true
}

func startBackup(statePath string, l *arcade.Launcher, wanted string) (BackupJob, bool) {
	cfg := backupConfig(statePath, l)
	ok := startBackupJob("backup", func(c *state.BackupConfig, set func(func(*BackupJob))) error {
		usb, err := state.PickUSB(usbVolumes(), wanted)
		if err != nil {
			return err
		}
		res, err := state.RunBackup(*c, usb)
		set(func(j *BackupJob) { j.Skipped = res.Skipped })
		if err != nil {
			return err
		}
		set(func(j *BackupJob) { j.Dir, j.Name, j.Files, j.Bytes = res.Dir, res.Name, res.Files, res.Bytes })
		return nil
	}, cfg)
	return backupSnapshot(), ok
}

// validBackupDir accepts only a backup folder that sits inside a connected drive's AegisBackup folder or in the undo folder.
func validBackupDir(cfg state.BackupConfig, p string) bool {
	p = filepath.Clean(strings.TrimSpace(p))
	if p == "" || p == "." {
		return false
	}
	parents := []string{cfg.UndoDir}
	for _, v := range usbVolumes() {
		parents = append(parents, filepath.Join(v, state.BackupDirName))
	}
	for _, par := range parents {
		if par != "" && filepath.Dir(p) == filepath.Clean(par) {
			return true
		}
	}
	return false
}

func startPlan(statePath string, l *arcade.Launcher, dir string) (BackupJob, bool) {
	cfg := backupConfig(statePath, l)
	if !validBackupDir(cfg, dir) {
		return BackupJob{Kind: "plan", Done: true, Code: "not_allowed", Detail: "ese respaldo no esta en un USB conectado"}, false
	}
	ok := startBackupJob("plan", func(c *state.BackupConfig, set func(func(*BackupJob))) error {
		p, err := state.PlanRestore(*c, filepath.Clean(dir))
		if err != nil {
			backupTracker.mu.Lock()
			backupTracker.lastPlan = nil
			backupTracker.mu.Unlock()
			return err
		}
		backupTracker.mu.Lock()
		backupTracker.lastPlan = p
		backupTracker.mu.Unlock()
		set(func(j *BackupJob) { j.Plan = p })
		return nil
	}, cfg)
	return backupSnapshot(), ok
}

func startRestore(statePath string, l *arcade.Launcher, dir string) (BackupJob, bool) {
	cfg := backupConfig(statePath, l)
	backupTracker.mu.Lock()
	plan := backupTracker.lastPlan
	backupTracker.mu.Unlock()
	if plan == nil || plan.Dir != filepath.Clean(strings.TrimSpace(dir)) || !validBackupDir(cfg, dir) {
		return BackupJob{Kind: "restore", Done: true, Code: "no_plan", Detail: "primero revisa el respaldo"}, false
	}
	ok := startBackupJob("restore", func(c *state.BackupConfig, set func(func(*BackupJob))) error {
		res, err := state.ApplyRestore(*c, plan)
		if err != nil {
			return err
		}
		backupTracker.mu.Lock()
		backupTracker.lastPlan = nil // a second restore needs a new check
		backupTracker.mu.Unlock()
		set(func(j *BackupJob) { j.Restore = &res })
		state.RequestBackup()
		return nil
	}, cfg)
	return backupSnapshot(), ok
}

// listBackups reads only the manifests (fast), so the TV may ask for it in the foreground.
func listBackups(statePath string, l *arcade.Launcher) []state.BackupInfo {
	cfg := backupConfig(statePath, l)
	return state.ListBackups(usbVolumes(), cfg.UndoDir)
}

// clearSafeMode removes the marker and restarts the interface, which then starts the normal way.
func clearSafeMode(restart bool) error {
	err := os.Remove(safeModePath())
	if err != nil && !os.IsNotExist(err) {
		// Seen when the marker belongs to root and aegisd runs as tc (sticky /tmp). Say it plainly.
		return fmt.Errorf("safe_mode_not_cleared: no se pudo borrar %s (%v)", safeModePath(), err)
	}
	if !restart {
		return nil
	}
	go func() {
		time.Sleep(180 * time.Millisecond)
		runWithTimeout(5*time.Second, "pkill", "-x", "aegis-ui")
	}()
	return nil
}
