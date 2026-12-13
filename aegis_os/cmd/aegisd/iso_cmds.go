package main

// 0.9.1: update AegisOS with an ISO (design: docs/bigupdate/update_iso_091.md). The ISO carries aegis_update/manifest.json
// and manifest.sig (ed25519, same key as the .tar packages). Nothing is copied: update.ISOSrc maps the manifest paths to
// files inside the mounted ISO, and internal/update does the real work (SHA-256 of every file, free slot only, read back, trial in
// grubenv, automatic way back). User data (ROMs, BIOS, settings) is never written: update.dest() allows only the slots.
//
//	update_iso_probe {path}               is this file an AegisOS ISO? (reads 33 KB, mounts nothing)
//	update_iso_scan                       live only: installs found on the disks (+ the version this ISO carries)
//	update_iso_check {path}               installed system, path A: verify signature, version and every file (writes nothing)
//	update_iso_check {install_dev}        live system, path B: same for the live ISO and that install
//	update_iso_apply {path | install_dev, allow_unsigned}   write the free slot; then update_reboot
//	update_iso_status                     the job
//
// Errors (stable codes): not_aegis_iso, iso_unreadable, iso_mount_failed, iso_unsigned, iso_bad_signature,
// iso_file_mismatch, downgrade, same_version, no_space, legacy_install, no_install_found, update_busy, not_allowed.
// Installed system: signature is mandatory. Live system: unsigned only with allow_unsigned (a development ISO).

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"aegis/internal/installer"
	"aegis/internal/update"
	"aegis/internal/updatenet"
)

// Mount points (variables so tests can use folders).
var (
	isoMountDir = "/mnt/aegis_iso_upd"
	isoEFIDir   = "/mnt/aegis_iso_efi"
	isoTCEDir   = "/mnt/aegis_iso_tce"
)

// IsoProbe answers update_iso_probe.
type IsoProbe struct {
	IsAegisISO bool   `json:"is_aegis_iso"`
	Label      string `json:"label,omitempty"`
	SizeBytes  int64  `json:"size_bytes,omitempty"`
}

// IsoInstall is one installed AegisOS the live ISO could update.
type IsoInstall struct {
	Device    string `json:"device"` // the disk, e.g. /dev/sda
	Model     string `json:"model"`
	SizeLabel string `json:"size_label"`
	Layout    string `json:"layout"` // ab | legacy | unknown
	Version   string `json:"version,omitempty"`
	Active    string `json:"active_slot,omitempty"`
	Pending   bool   `json:"pending,omitempty"`
	CanUpdate bool   `json:"can_update"`
	Reason    string `json:"reason,omitempty"`
}

// IsoScan answers update_iso_scan.
type IsoScan struct {
	Live       bool         `json:"live"`
	ISOVersion string       `json:"iso_version,omitempty"`
	ISOSig     string       `json:"iso_sig,omitempty"` // valid | unsigned | bad_signature | none
	Installs   []IsoInstall `json:"installs"`
}

// IsoJob is the running (or last) check/apply.
type IsoJob struct {
	Kind        string `json:"kind"` // check | apply
	Mode        string `json:"mode"` // live | installed
	Running     bool   `json:"running"`
	Done        bool   `json:"done"`
	OK          bool   `json:"ok"`
	Step        string `json:"step,omitempty"` // mount | signature | verify | space | write | activate | unmount
	Percent     int    `json:"percent"`
	File        string `json:"file,omitempty"`
	From        string `json:"from_version,omitempty"`
	To          string `json:"to_version,omitempty"`
	Sig         string `json:"sig,omitempty"`
	Target      string `json:"target_slot,omitempty"`
	NeedsReboot bool   `json:"needs_reboot"`
	Code        string `json:"code,omitempty"`
	Detail      string `json:"detail,omitempty"`
}

// IsoResponse is the answer of the update_iso_* commands.
type IsoResponse struct {
	OK    bool      `json:"ok"`
	Cmd   string    `json:"cmd"`
	Error string    `json:"error,omitempty"`
	Probe *IsoProbe `json:"probe,omitempty"`
	Scan  *IsoScan  `json:"scan,omitempty"`
	Job   *IsoJob   `json:"job,omitempty"`
}

var isoSvc struct {
	mu  sync.Mutex
	job IsoJob
}

// Replaced by tests.
var (
	isoMount = func(iso, mnt string) error {
		_ = os.MkdirAll(mnt, 0o755)
		_, err := updRun(60*time.Second, "mount", "-t", "iso9660", "-o", "loop,ro,nosuid,nodev,noexec", iso, mnt)
		return err
	}
	isoUmount   = func(mnt string) { _, _ = updRun(60*time.Second, "umount", mnt) }
	isoMountDev = func(dev, mnt, fstype string) error {
		_ = os.MkdirAll(mnt, 0o755)
		_, err := updRun(60*time.Second, "mount", "-t", fstype, "-o", "rw,nosuid,nodev,noexec", dev, mnt)
		return err
	}
	isoLiveRoot = func() string { return installer.DetectLiveRoot() }
	isoDisks    = func() []installer.TargetDisk {
		if powerInst == nil {
			return nil
		}
		return powerInst.RefreshDisks().Disks
	}
	isoInstalled = installedSystem
	isoFreeBytes func(string) (uint64, error) // nil: real free space (tests only)
	isoPathOK    = func(p string) bool {      // an .iso that sits on a mounted drive or in the data folder
		p = filepath.Clean(p)
		if !strings.HasSuffix(strings.ToLower(p), ".iso") {
			return false
		}
		for _, r := range []string{"/mnt/", "/media/", "/tmp/mnt/", filepath.Clean(updConfig().TCERoot) + string(filepath.Separator)} {
			if strings.HasPrefix(p, r) {
				return true
			}
		}
		return false
	}
)

// isoProbe reads the ISO9660 volume descriptor (sector 16): "CD001" at 32769, volume id at 32808 (32 bytes).
func isoProbe(path string) (IsoProbe, error) {
	f, err := os.Open(path)
	if err != nil {
		return IsoProbe{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return IsoProbe{}, errors.New("not a file")
	}
	buf := make([]byte, 32808+32)
	if _, err := io.ReadFull(f, buf); err != nil {
		return IsoProbe{}, nil // too short to be an ISO
	}
	if string(buf[32769:32774]) != "CD001" {
		return IsoProbe{}, nil
	}
	label := strings.Trim(string(buf[32808:]), " \x00")
	return IsoProbe{IsAegisISO: label == "AEGIS_LIVE", Label: label, SizeBytes: fi.Size()}, nil
}

func isoErr(code, detail string) error { return &update.Error{Code: errors.New(code), Detail: detail} }

// isoCheckTree verifies a mounted ISO: signature, version rule and every file. Returns the view dir, version, signature state.
func isoCheckTree(mnt, installed string, mode string, allowUnsigned bool, set func(func(*IsoJob))) (string, string, error) {
	if _, err := os.Stat(filepath.Join(mnt, "aegis_update", "manifest.json")); err != nil {
		return "", "", isoErr("not_aegis_iso", "la ISO no trae aegis_update/manifest.json")
	}
	set(func(j *IsoJob) { j.Step, j.Percent = "signature", 5 })
	sig := updatenet.VerifyDir(filepath.Join(mnt, "aegis_update"), updKey())
	set(func(j *IsoJob) { j.Sig = sig })
	switch {
	case sig == updatenet.SigBad:
		return "", "", isoErr("iso_bad_signature", "la firma de la ISO no es valida")
	case sig == updatenet.SigUnsigned && (mode == "installed" || !allowUnsigned):
		return "", "", isoErr("iso_unsigned", "la ISO no esta firmada")
	}
	view := filepath.Join(mnt, "aegis_update")
	m, err := update.ReadManifest(view)
	if err != nil {
		return "", "", isoErr("iso_file_mismatch", err.Error())
	}
	set(func(j *IsoJob) { j.To = m.Version })
	if installed != "" {
		switch c := updatenet.CompareVersions(m.Version, installed); {
		case c < 0:
			return "", "", isoErr("downgrade", "la ISO ("+m.Version+") es mas vieja que lo instalado ("+installed+")")
		case c == 0 && mode == "installed":
			return "", "", isoErr("same_version", "la ISO es la misma version que la instalada")
		}
	}
	set(func(j *IsoJob) { j.Step, j.Percent = "verify", 10 })
	u := update.New(update.Config{SrcPath: update.ISOSrc(mnt), Progress: func(p update.Progress) {
		set(func(j *IsoJob) {
			j.File = p.File
			if p.Total > 0 && p.Step == "verify" {
				j.Percent = 10 + int(30*p.Done/p.Total)
			}
		})
	}})
	if _, err := u.VerifyPackage(view); err != nil {
		return "", "", isoErr("iso_file_mismatch", err.Error())
	}
	return view, m.Version, nil
}

func isoFixCode(err error) (string, string) {
	code, detail := updCode(err)
	if code == "bad_package" {
		code = "iso_file_mismatch"
	}
	return code, detail
}

// isoRunJob does check or apply. req: path (installed system: this ISO file) or install_dev (live system: the live ISO).
func isoRunJob(kind, path, installDev string, allowUnsigned bool, set func(func(*IsoJob))) (err error) {
	mode := "installed"
	if !isoInstalled() {
		mode = "live"
	}
	set(func(j *IsoJob) { j.Mode = mode })
	defer func() {
		if r := recover(); r != nil {
			err = isoErr("iso_unreadable", "error interno")
		}
	}()
	var mnt string
	if mode == "installed" {
		if !isoPathOK(path) {
			return isoErr("not_allowed", "esa ruta no es una ISO de un pendrive o de la carpeta de datos")
		}
		if p, perr := isoProbe(path); perr != nil || !p.IsAegisISO {
			return isoErr("not_aegis_iso", "el archivo no es una ISO de AegisOS")
		}
		netSvc.mu.Lock()
		netBusy := netSvc.job.Running
		netSvc.mu.Unlock()
		updSvc.mu.Lock()
		upBusy := updSvc.job.Running
		updSvc.mu.Unlock()
		if netBusy || upBusy {
			return isoErr("update_busy", "hay otra actualizacion en marcha")
		}
		st := refreshUpdateStatus(true)
		if !st.Supported {
			return isoErr(st.Reason, "este sistema no puede actualizarse asi")
		}
		if st.State != "idle" {
			return isoErr("update_pending", "hay una actualizacion sin confirmar")
		}
		set(func(j *IsoJob) { j.Step, j.Percent = "mount", 2 })
		if err := isoMount(path, isoMountDir); err != nil {
			return isoErr("iso_mount_failed", err.Error())
		}
		defer isoUmount(isoMountDir)
		mnt = isoMountDir
		installed := netCurrent()
		set(func(j *IsoJob) { j.From = installed })
		view, _, err := isoCheckTree(mnt, installed, mode, false, set)
		if err != nil {
			return err
		}
		if kind == "check" {
			return nil
		}
		updSvc.op.Lock()
		defer updSvc.op.Unlock()
		u, done, err := updOpen(func(p update.Progress) {
			set(func(j *IsoJob) {
				j.Step, j.File = p.Step, p.File
				if p.Total > 0 {
					j.Percent = 40 + int(55*p.Done/p.Total)
				}
			})
		}, true)
		if err != nil {
			return err
		}
		defer func() { _ = done() }()
		u.SetSrcPath(update.ISOSrc(mnt))
		target, err := u.Apply(view)
		if err != nil {
			return err
		}
		set(func(j *IsoJob) { j.Target, j.NeedsReboot, j.Percent = target, true, 100 })
		updSvc.mu.Lock()
		updSvc.at = time.Time{}
		updSvc.mu.Unlock()
		return nil
	}
	// live: the ISO we booted updates an install on a disk
	var ex *installer.Existing
	for _, d := range isoDisks() {
		if d.Device == installDev && d.Existing != nil {
			ex = d.Existing
		}
	}
	if ex == nil {
		return isoErr("no_install_found", "no hay AegisOS en "+installDev)
	}
	if ex.Layout != "ab" || ex.EFIDev == "" || ex.TCEDev == "" {
		return isoErr("legacy_install", "ese AegisOS no tiene espacios A/B")
	}
	root := isoLiveRoot()
	set(func(j *IsoJob) { j.From = ex.Version })
	view, _, err := isoCheckTree(root, ex.Version, mode, allowUnsigned, set)
	if err != nil {
		return err
	}
	if kind == "check" {
		return nil
	}
	set(func(j *IsoJob) { j.Step, j.Percent = "mount", 40 })
	if err := isoMountDev(ex.EFIDev, isoEFIDir, "vfat"); err != nil {
		return isoErr("iso_mount_failed", err.Error())
	}
	defer isoUmount(isoEFIDir)
	if err := isoMountDev(ex.TCEDev, isoTCEDir, "ext4"); err != nil {
		return isoErr("iso_mount_failed", err.Error())
	}
	defer isoUmount(isoTCEDir)
	u := update.New(update.Config{EFIRoot: isoEFIDir, TCERoot: isoTCEDir, SrcPath: update.ISOSrc(root), FreeBytes: isoFreeBytes, Progress: func(p update.Progress) {
		set(func(j *IsoJob) {
			j.Step, j.File = p.Step, p.File
			if p.Total > 0 {
				j.Percent = 40 + int(55*p.Done/p.Total)
			}
		})
	}})
	target, err := u.ApplyOffline(view)
	if err != nil {
		return err
	}
	_, _ = updRun(30*time.Second, "sync")
	set(func(j *IsoJob) { j.Target, j.NeedsReboot, j.Percent = target, true, 100 })
	return nil
}

func startIsoJob(kind, path, dev string, allowUnsigned bool) (IsoJob, bool) {
	isoSvc.mu.Lock()
	if isoSvc.job.Running {
		j := isoSvc.job
		isoSvc.mu.Unlock()
		return j, false
	}
	isoSvc.job = IsoJob{Kind: kind, Running: true, Step: "mount"}
	isoSvc.mu.Unlock()
	set := func(f func(*IsoJob)) {
		isoSvc.mu.Lock()
		f(&isoSvc.job)
		isoSvc.mu.Unlock()
	}
	go func() {
		err := isoRunJob(kind, path, dev, allowUnsigned, set)
		set(func(j *IsoJob) {
			j.Running, j.Done, j.OK = false, true, err == nil
			if err != nil {
				j.Code, j.Detail = isoFixCode(err)
			}
			if err == nil && kind == "check" {
				j.Percent = 100
			}
		})
	}()
	isoSvc.mu.Lock()
	defer isoSvc.mu.Unlock()
	return isoSvc.job, true
}

// isoScan lists the installs on the disks (live system only).
func isoScan() IsoScan {
	sc := IsoScan{Live: !isoInstalled(), Installs: []IsoInstall{}}
	if !sc.Live {
		return sc
	}
	sc.ISOSig = "none"
	if root := isoLiveRoot(); root != "" {
		dir := filepath.Join(root, "aegis_update")
		if m, err := update.ReadManifest(dir); err == nil {
			sc.ISOVersion, sc.ISOSig = m.Version, updatenet.VerifyDir(dir, updKey())
		}
	}
	for _, d := range isoDisks() {
		if d.Existing == nil {
			continue
		}
		in := IsoInstall{Device: d.Device, Model: d.Model, SizeLabel: d.SizeLabel, Layout: d.Existing.Layout,
			Version: d.Existing.Version, Active: d.Existing.Active, Pending: d.Existing.Pending, CanUpdate: true}
		switch {
		case sc.ISOVersion == "":
			in.CanUpdate, in.Reason = false, "not_aegis_iso"
		case d.Existing.Layout != "ab":
			in.CanUpdate, in.Reason = false, "legacy_install"
		case in.Version != "" && updatenet.CompareVersions(sc.ISOVersion, in.Version) < 0:
			in.CanUpdate, in.Reason = false, "downgrade"
		}
		sc.Installs = append(sc.Installs, in)
	}
	return sc
}

// isoCommand answers the update_iso_* socket commands.
func isoCommand(line string) []byte {
	var req struct {
		Cmd           string `json:"cmd"`
		Path          string `json:"path"`
		InstallDev    string `json:"install_dev"`
		AllowUnsigned bool   `json:"allow_unsigned"`
	}
	_ = json.Unmarshal([]byte(strings.TrimSpace(line)), &req)
	resp := IsoResponse{OK: true, Cmd: req.Cmd}
	switch req.Cmd {
	case "update_iso_probe":
		if !isoPathOK(req.Path) {
			resp.Probe = &IsoProbe{}
			break
		}
		p, err := isoProbe(filepath.Clean(req.Path))
		if err != nil {
			resp.OK, resp.Error = false, "iso_unreadable"
		}
		resp.Probe = &p
	case "update_iso_scan":
		sc := isoScan()
		resp.Scan = &sc
	case "update_iso_check", "update_iso_apply":
		j, ok := startIsoJob(strings.TrimPrefix(req.Cmd, "update_iso_"), req.Path, req.InstallDev, req.AllowUnsigned)
		resp.OK, resp.Job = ok, &j
		if !ok {
			resp.Error = "update_busy"
		}
	case "update_iso_status":
		isoSvc.mu.Lock()
		j := isoSvc.job
		isoSvc.mu.Unlock()
		if j.Kind != "" {
			resp.Job = &j
		}
	}
	return marshalLine(resp)
}
