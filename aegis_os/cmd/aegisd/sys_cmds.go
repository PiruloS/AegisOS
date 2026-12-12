package main

// Wave 7 C commands, system side (see docs/handover/w7c_go.md). One JSON line in, one JSON line out.
// Every answer has ok, cmd, version, phase and, on failure, error (a short code).
//
//	hw_bt_forget   {mac}                  remove a Bluetooth device          -> hardware (same block as hw_status)
//	hw_wifi_saved                         remembered networks                -> networks:[{ssid,id,current}]
//	hw_wifi_forget {ssid}                 forget a network                   -> hardware
//	hw_net_info                           iface, ip, mask, gateway, dns[], mac, kind
//	hw_net_test                           steps:[{name,ok,ms}], verdict
//	hw_audio_mute  {mute}                 silence / restore                  -> hardware (audio.muted)
//	hw_audio_test                         short beep on the active output    -> hardware
//	sys_about                             version, build, space, arch, cpu, gpu, ram_mb, uptime_s, hostname, ip, mac, live_media
//	sys_storage                           volumes:[{mount,label,total_mb,free_mb,removable}], usage:{...}
//	sys_usb_eject  {mount}
//	sys_logs       {source, lines}        lines:[...]  (source aegisd | ui | kernel; secrets are hidden)
//	sys_reset_settings {confirm:"RESET"}  backup_dir, restart
//	sys_time_get / sys_time_set {tz?, format?} / sys_time_sync
//
// "hw_wifi_connect" (old command) also reads "hidden" in main.go.
// A tool the ISO lacks gives the error "not_available".

import (
	"encoding/json"
	"log"
	"path/filepath"
	"strings"
	"sync"

	"aegis/internal/arcade"
	"aegis/internal/hardware"
	"aegis/internal/state"
	"aegis/internal/system"
)

// persistNow saves the state folder to Tiny Core's own copy and waits (a variable so tests can watch it).
var persistNow = func() { state.PersistBackup() }

var (
	sysEnvMu  sync.Mutex
	sysEnvCur *system.Sys
)

// sysFor builds (once) the system helper wired to the real machine.
func sysFor(statePath string, hw *hardware.Service) *system.Sys {
	sysEnvMu.Lock()
	defer sysEnvMu.Unlock()
	if sysEnvCur != nil && sysEnvCur.StatePath == statePath {
		return sysEnvCur
	}
	s := system.New(hardware.OSRunner{}, statePath, Version)
	if hw != nil {
		s.Net = func() (string, string, string) {
			n := hw.NetInfo()
			return n.IP, n.MAC, n.Gateway
		}
		s.GPU = func() string {
			if snap := hw.CachedSnapshot(statePath, 60e9); snap != nil {
				return snap.GPUDriver
			}
			return ""
		}
	}
	sysEnvCur = s
	return s
}

// initSys applies the saved time zone at start and tries to set the clock once the network is up.
func initSys(statePath string, hw *hardware.Service) {
	s := sysFor(statePath, hw)
	if err := s.ApplyTZ(); err != nil {
		log.Printf("aegisd: time zone: %v", err)
	}
	s.AutoSync(nil)
}

type sysReq struct {
	Cmd     string `json:"cmd"`
	MAC     string `json:"mac"`
	SSID    string `json:"ssid"`
	Mount   string `json:"mount"`
	Source  string `json:"source"`
	Lines   int    `json:"lines"`
	Confirm string `json:"confirm"`
	TZ      string `json:"tz"`
	Format  string `json:"format"`
	Mute    *bool  `json:"mute"`
}

// sysBusy says why a USB drive must stay: a backup or a ROM import is running.
func sysBusy() string {
	if j := backupSnapshot(); j.Running {
		return "backup"
	}
	importTracker.mu.Lock()
	imp := importTracker.state.Importing
	importTracker.mu.Unlock()
	if imp {
		return "import"
	}
	return ""
}

func sysVolumes(repo *arcade.Repository) []system.VolumeIn {
	var in []system.VolumeIn
	for _, v := range arcade.ListStorageVolumes(repo) {
		in = append(in, system.VolumeIn{Mount: v.MountPoint, Label: v.Label, Removable: v.Removable})
	}
	return in
}

// sysCommand answers the 16 commands. hw may be nil (then hw_* answer hw_disabled).
func sysCommand(line, statePath string, hw *hardware.Service, repo *arcade.Repository, l *arcade.Launcher) []byte {
	var req sysReq
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &req); err != nil {
		return marshalLine(map[string]any{"ok": false, "error": "invalid json"})
	}
	resp := map[string]any{"cmd": req.Cmd, "version": Version, "phase": Phase}
	fail := func(code string) []byte {
		resp["ok"], resp["error"] = false, code
		return marshalLine(resp)
	}
	done := func() []byte { resp["ok"] = true; return marshalLine(resp) }
	if strings.HasPrefix(req.Cmd, "hw_") && hw == nil {
		return fail("hw_disabled")
	}
	s := sysFor(statePath, hw)
	// withHW answers like the old hw_* commands: the whole hardware block, so the TV refreshes with one reader.
	withHW := func(err error) []byte {
		resp["hardware"] = hw.Snapshot(statePath)
		if err != nil {
			return fail(err.Error())
		}
		return done()
	}
	switch req.Cmd {
	case "hw_bt_forget":
		_, err := hw.ForgetBT(req.MAC)
		return withHW(err)
	case "hw_wifi_saved":
		nets, err := hw.SavedWiFiList()
		resp["networks"] = nets
		if err != nil {
			return fail(err.Error())
		}
		return done()
	case "hw_wifi_forget":
		_, err := hw.ForgetWiFi(req.SSID)
		if err == nil {
			state.RequestBackup()
		}
		return withHW(err)
	case "hw_net_info":
		n := hw.NetInfo()
		resp["iface"], resp["ip"], resp["mask"], resp["gateway"] = n.Iface, n.IP, n.Mask, n.Gateway
		resp["dns"], resp["mac"], resp["kind"] = n.DNS, n.MAC, n.Kind
		return done()
	case "hw_net_test":
		r, err := hw.NetTest()
		resp["steps"], resp["verdict"] = r.Steps, r.Verdict
		if err != nil {
			return fail(err.Error())
		}
		return done()
	case "hw_audio_mute":
		if req.Mute == nil {
			return fail("mute_required")
		}
		_, err := hw.SetMute(*req.Mute, statePath)
		return withHW(err)
	case "hw_audio_test":
		_, err := hw.TestSound(statePath)
		return withHW(err)
	case "sys_about":
		a := s.About()
		resp["build"], resp["space"], resp["arch"], resp["cpu"], resp["gpu"] = a.Build, a.Space, a.Arch, a.CPU, a.GPU
		resp["ram_mb"], resp["uptime_s"], resp["hostname"], resp["ip"], resp["mac"] = a.RAMMB, a.UptimeS, a.Hostname, a.IP, a.MAC
		resp["live_media"] = a.LiveMedia
		return done()
	case "sys_storage":
		dd := dataDirOf(statePath)
		dirs := system.UsageDirs{Backups: filepath.Join(dd, "aegis_restore_undo"), Apps: filepath.Join(filepath.Dir(statePath), "browser")}
		if repo != nil {
			dirs.Games = repo.RomsDir()
		}
		if l != nil && l.ConfigRoot != "" {
			dirs.Saves = filepath.Join(l.ConfigRoot, "saves")
		}
		vols, usage := s.Storage(sysVolumes(repo), dirs)
		resp["volumes"], resp["usage"] = vols, usage
		return done()
	case "sys_usb_eject":
		if err := s.Eject(req.Mount, sysVolumes(repo), sysBusy); err != nil {
			return fail(err.Error())
		}
		return done()
	case "sys_logs":
		lines, err := s.Logs(req.Source, req.Lines)
		resp["lines"] = lines
		if err != nil {
			return fail(err.Error())
		}
		return done()
	case "sys_reset_settings":
		r, err := s.ResetSettings(req.Confirm)
		if err != nil {
			return fail(err.Error())
		}
		resp["backup_dir"], resp["restart"] = r.BackupDir, r.Restart
		// Save now, not after a pause: if the TV restarts first, Tiny Core would restore the old
		// choices (zone, 12/24 h) from its last saved copy.
		persistNow()
		return done()
	case "sys_time_get":
		return withTime(resp, s.TimeGet(), nil, fail, done)
	case "sys_time_set":
		ti, err := s.TimeSet(req.TZ, req.Format)
		if err == nil {
			state.RequestBackup()
		}
		return withTime(resp, ti, err, fail, done)
	case "sys_time_sync":
		err := s.SyncTime()
		return withTime(resp, s.TimeGet(), err, fail, done)
	}
	return fail("unknown_cmd")
}

// withTime copies the clock settings into the answer (top level, as the other commands do).
func withTime(resp map[string]any, ti system.TimeInfo, err error, fail func(string) []byte, done func() []byte) []byte {
	resp["tz"], resp["tz_label"], resp["tz_posix"], resp["format"] = ti.TZ, ti.TZLabel, ti.TZPOSIX, ti.Format
	resp["now"], resp["ntp"], resp["zones"] = ti.Now, ti.NTP, ti.Zones
	if err != nil {
		return fail(err.Error())
	}
	return done()
}
