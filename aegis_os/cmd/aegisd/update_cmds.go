package main

// Wave 4b: update the installed system and go back if the new version does not boot.
// The logic lives in internal/update (two spaces A and B, one grubenv block that GRUB reads). Here:
//
//	update_status      the cached state (cheap; the TV polls it)
//	update_list        the update packages found (folder AEGIS_UPDATE on a USB drive or in the data folder)
//	update_check {path}   verify one package without writing (a job)
//	update_apply {path}   verify and write the package to the idle space (a job); it does NOT restart
//	update_confirm     mark the running trial space as good (aegisd does it alone after 60 s of good health)
//	update_rollback    ask GRUB to start the previous version at the next boot
//	update_ack_failed  clear the "the update failed, we went back" notice
//	update_reboot      restart now (after apply or rollback)
//
// The same actions exist as HTTP: GET /api/update/status, /api/update/list and POST /api/update/{check,apply,confirm,
// rollback,ack,reboot} (JSON {"path": "..."}). The live system (ISO, USB, Ventoy) answers supported=false, reason=live_media.
// AEGIS_EFI is not mounted at boot: it is mounted read-write only during a call and unmounted after it.

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"aegis/internal/arcade"
	"aegis/internal/installer"
	"aegis/internal/state"
	"aegis/internal/update"
	"aegis/internal/updatenet"
)

const (
	updEFIMount       = "/mnt/aegis_efi"
	updPackageDirName = "AEGIS_UPDATE"
	updHealthyFor     = 60 * time.Second // the trial space must be healthy this long before it is confirmed
	updStatusTTL      = 30 * time.Second
)

// UpdateJob is the running (or last) check or apply.
type UpdateJob struct {
	Kind       string `json:"kind"` // check | apply
	Running    bool   `json:"running"`
	Done       bool   `json:"done"`
	OK         bool   `json:"ok"`
	Step       string `json:"step,omitempty"` // verify | space | write | activate
	File       string `json:"file,omitempty"`
	DoneBytes  int64  `json:"done_bytes"`
	TotalBytes int64  `json:"total_bytes"`
	Path       string `json:"path,omitempty"`
	Version    string `json:"version,omitempty"` // version in the package
	Target     string `json:"target,omitempty"`  // space that was written
	Code       string `json:"code,omitempty"`    // stable error code (the TV translates it)
	Detail     string `json:"detail,omitempty"`
}

// UpdatePackage is one package found on a drive.
type UpdatePackage struct {
	Path    string `json:"path"`
	Version string `json:"version"`
}

// UpdateView is the "update" object: the state plus the job and the packages.
type UpdateView struct {
	update.Status
	Job      *UpdateJob      `json:"job,omitempty"`
	Packages []UpdatePackage `json:"packages,omitempty"`
}

var updSvc = struct {
	mu     sync.Mutex // guards the fields below
	status update.Status
	at     time.Time
	job    UpdateJob
	op     sync.Mutex // one mount session at a time
}{}

// Replaced by tests: gives an Updater and the function that releases it (unmount).
var updOpen = openUpdater // (progress, rw): rw=false mounts read-only (status reads)

// updRun runs a command as root (sudo when aegisd runs as tc). Replaced by tests.
var updRun = func(d time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	if os.Geteuid() != 0 {
		args = append([]string{name}, args...)
		name = "sudo"
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 3 * time.Second
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func updConfig() update.Config {
	return update.Config{EFIRoot: updEFIMount, TCERoot: state.DataDir()}
}

// efiDevice finds the AEGIS_EFI partition: partition 2 of the disk that holds the data partition, else by label.
func efiDevice() string {
	raw, _ := os.ReadFile("/proc/mounts")
	if dev := mountDeviceOf(string(raw), state.DataDir()); strings.HasPrefix(dev, "/dev/") {
		if base := installer.BaseDiskOf(dev); base != "" && base != dev {
			return installer.PartitionPath(base, 2)
		}
	}
	return ""
}

func mountDeviceOf(mounts, dir string) string {
	dir = filepath.Clean(dir)
	dev := ""
	for _, ln := range strings.Split(mounts, "\n") {
		f := strings.Fields(ln)
		if len(f) >= 2 && filepath.Clean(f[1]) == dir {
			dev = f[0]
		}
	}
	return dev
}

// openUpdater mounts AEGIS_EFI (read-write, owned by the current user) and returns an Updater. done() unmounts it.
// When the system is the live one it returns an Updater without mounting: Status then answers live_media at once.
func openUpdater(p func(update.Progress), rw bool) (*update.Updater, func() error, error) {
	cfg := updConfig()
	cfg.Progress = p
	u := update.New(cfg)
	if st := u.Status(); !st.Supported && st.Reason == update.ErrLive.Error() {
		return u, func() error { return nil }, nil
	}
	_ = os.MkdirAll(updEFIMount, 0o755)
	// L-2: a mount left over from an earlier call would make every new mount fail with "already mounted".
	if raw, _ := os.ReadFile("/proc/mounts"); mountDeviceOf(string(raw), updEFIMount) != "" {
		if _, err := updRun(60*time.Second, "umount", updEFIMount); err != nil {
			log.Printf("aegisd: umount %s: %v", updEFIMount, err)
		}
	}
	opts := "uid=" + itoa(os.Getuid()) + ",gid=" + itoa(os.Getgid()) + ",umask=0022"
	if !rw {
		opts += ",ro" // L-1: reading the state must not mark the FAT as dirty
	}
	dev := efiDevice()
	var err error
	if dev != "" {
		_, err = updRun(60*time.Second, "mount", "-t", "vfat", "-o", opts, dev, updEFIMount)
	}
	if dev == "" || err != nil {
		if _, err2 := updRun(60*time.Second, "mount", "-t", "vfat", "-o", opts, "-L", "AEGIS_EFI", updEFIMount); err2 != nil {
			return nil, nil, errors.New("no_efi: no se pudo montar la particion AEGIS_EFI")
		}
	}
	done := func() error {
		if rw {
			_, _ = updRun(30*time.Second, "sync")
		}
		_, err := updRun(60*time.Second, "umount", updEFIMount)
		if err != nil {
			log.Printf("aegisd: umount %s: %v", updEFIMount, err)
		}
		return err
	}
	return u, done, nil
}

func itoa(n int) string { return strconv.Itoa(n) }

// updCode turns an error into a stable code and a text for the TV.
func updCode(err error) (string, string) {
	var ue *update.Error
	if errors.As(err, &ue) {
		return ue.Code.Error(), ue.Detail
	}
	msg := err.Error()
	if i := strings.Index(msg, ":"); i > 0 && i < 20 && !strings.Contains(msg[:i], " ") {
		return msg[:i], strings.TrimSpace(msg[i+1:])
	}
	return "io_error", msg
}

// refreshUpdateStatus reads the state from the disk (mounts EFI briefly) and caches it.
// While a job holds the mount it returns the cached value.
func refreshUpdateStatus(force bool) update.Status {
	updSvc.mu.Lock()
	st, at := updSvc.status, updSvc.at
	updSvc.mu.Unlock()
	if !force && !at.IsZero() && time.Since(at) < updStatusTTL {
		return st
	}
	if !updSvc.op.TryLock() {
		return st
	}
	defer updSvc.op.Unlock()
	u, done, err := updOpen(nil, false)
	if err != nil {
		st = update.Status{State: "idle", Reason: "no_efi"}
	} else {
		st = u.Status()
		_ = done()
	}
	updSvc.mu.Lock()
	updSvc.status, updSvc.at = st, time.Now()
	updSvc.mu.Unlock()
	return st
}

func updSnapshot() UpdateView {
	st := refreshUpdateStatus(false)
	updSvc.mu.Lock()
	j := updSvc.job
	updSvc.mu.Unlock()
	v := UpdateView{Status: st}
	if j.Kind != "" {
		v.Job = &j
	}
	return v
}

// updateSummary is the small "update" object of /api/status (it never mounts anything).
type updateSummary struct {
	State     string `json:"state"`
	Supported bool   `json:"supported"`
	Active    string `json:"active,omitempty"`
	Running   string `json:"running,omitempty"`
	Trial     string `json:"trial,omitempty"`
	Failed    string `json:"failed,omitempty"`
}

func updSummary() *updateSummary {
	updSvc.mu.Lock()
	st := updSvc.status
	updSvc.mu.Unlock()
	if st.State == "" {
		st.State = "idle"
	}
	return &updateSummary{State: st.State, Supported: st.Supported, Active: st.Active, Running: st.Running, Trial: st.Trial, Failed: st.Failed}
}

// updatePackageRoots are the folders AEGIS_UPDATE that may hold a package.
func updatePackageRoots() []string {
	var roots []string
	for _, v := range arcade.DefaultUSBVolumes() {
		roots = append(roots, filepath.Join(v, updPackageDirName))
	}
	if d := state.DataDir(); d != "" {
		roots = append(roots, filepath.Join(d, updPackageDirName))
	}
	return roots
}

// listUpdatePackages finds packages: AEGIS_UPDATE itself, or each folder inside it, that has a manifest.json.
func listUpdatePackages(roots []string) []UpdatePackage {
	var out []UpdatePackage
	add := func(dir string) {
		if m, err := update.ReadManifest(dir); err == nil {
			out = append(out, UpdatePackage{Path: dir, Version: m.Version})
		}
	}
	for _, r := range roots {
		add(r)
		ents, _ := os.ReadDir(r)
		for _, e := range ents {
			if e.IsDir() {
				add(filepath.Join(r, e.Name()))
			}
		}
	}
	return out
}

// validUpdatePath accepts only a folder that is an AEGIS_UPDATE folder or sits directly inside one.
func validUpdatePath(roots []string, p string) bool {
	p = filepath.Clean(strings.TrimSpace(p))
	if p == "" || p == "." {
		return false
	}
	for _, r := range roots {
		r = filepath.Clean(r)
		if p == r || filepath.Dir(p) == r {
			return true
		}
	}
	return false
}

// startUpdateJob runs a check or an apply in the background. false: another job runs or the path is not allowed.
func startUpdateJob(kind, path string) (UpdateJob, bool) {
	if !validUpdatePath(updatePackageRoots(), path) {
		return UpdateJob{Kind: kind, Done: true, Path: path, Code: "not_allowed", Detail: "esa carpeta no es una carpeta AEGIS_UPDATE"}, false
	}
	updSvc.mu.Lock()
	if updSvc.job.Running {
		j := updSvc.job
		updSvc.mu.Unlock()
		return j, false
	}
	updSvc.job = UpdateJob{Kind: kind, Running: true, Path: path, Step: "verify"}
	updSvc.mu.Unlock()
	set := func(f func(*UpdateJob)) {
		updSvc.mu.Lock()
		f(&updSvc.job)
		updSvc.mu.Unlock()
	}
	go func() {
		updSvc.op.Lock()
		defer updSvc.op.Unlock()
		err := runUpdateJob(kind, filepath.Clean(path), set)
		set(func(j *UpdateJob) {
			j.Running, j.Done, j.OK = false, true, err == nil
			if err != nil {
				j.Code, j.Detail = updCode(err)
			}
		})
		// The state changed (trial written): read it again on the next poll.
		updSvc.mu.Lock()
		updSvc.at = time.Time{}
		updSvc.mu.Unlock()
	}()
	updSvc.mu.Lock()
	j := updSvc.job
	updSvc.mu.Unlock()
	return j, true
}

// updKey is the public key that packages must be signed with (tests replace netPubKey).
func updKey() ed25519.PublicKey {
	if netPubKey != nil {
		return netPubKey
	}
	return updatenet.PublicKey()
}

// cleanNetDownloads deletes the packages that the download made (net-*) except keep, and only when no download runs.
func cleanNetDownloads(keep string) {
	netSvc.mu.Lock()
	busy := netSvc.job.Running
	netSvc.mu.Unlock()
	if !busy {
		updatenet.RemoveDownloaded(netDir(), keep)
	}
}

func runUpdateJob(kind, path string, set func(func(*UpdateJob))) error {
	// U-M1: a package with a wrong signature is never applied, whoever asks. No manifest.sig (a USB package) is allowed.
	if kind == "apply" && updatenet.VerifyDir(path, updKey()) == updatenet.SigBad {
		return errors.New(updatenet.CodeBadSignature + ": la firma del paquete no es valida")
	}
	u, done, err := updOpen(func(p update.Progress) {
		set(func(j *UpdateJob) { j.Step, j.File, j.DoneBytes, j.TotalBytes = p.Step, p.File, p.Done, p.Total })
	}, kind == "apply")
	if err != nil {
		return err
	}
	defer func() { _ = done() }()
	if kind == "check" {
		m, err := u.VerifyPackage(path)
		if err == nil {
			set(func(j *UpdateJob) { j.Version = m.Version })
		}
		return err
	}
	m, err := update.ReadManifest(path)
	if err == nil {
		set(func(j *UpdateJob) { j.Version = m.Version })
	}
	target, err := u.Apply(path)
	if err == nil {
		set(func(j *UpdateJob) { j.Target = target })
		cleanNetDownloads(path) // U-M2: older downloaded copies are not needed; the one on trial stays
	}
	return err
}

// updateQuick runs confirm, rollback or ack (short: mount, one call, unmount).
func updateQuick(cmd string) (string, error) {
	updSvc.op.Lock()
	defer updSvc.op.Unlock()
	u, done, err := updOpen(nil, true)
	if err != nil {
		return "", err
	}
	defer func() { _ = done() }()
	target := ""
	switch cmd {
	case "update_confirm":
		err = u.Confirm()
		if err == nil {
			cleanNetDownloads("") // U-M2: the new version is good: the downloaded copy is not needed any more
		}
	case "update_rollback":
		target, err = u.Rollback()
	case "update_ack_failed":
		err = u.AckFailed()
	}
	updSvc.mu.Lock()
	updSvc.at = time.Time{}
	updSvc.mu.Unlock()
	return target, err
}

// updateCommand answers the update_* socket commands.
func updateCommand(cmd, path string, dryRun bool) []byte {
	resp := StatusResponse{OK: true, Cmd: cmd, Version: Version, Phase: Phase}
	switch cmd {
	case "update_status":
		v := updSnapshot()
		resp.Update = v
	case "update_list":
		v := updSnapshot()
		v.Packages = listUpdatePackages(updatePackageRoots())
		resp.Update = v
	case "update_check", "update_apply":
		j, ok := startUpdateJob(strings.TrimPrefix(cmd, "update_"), path)
		resp.OK = ok
		if !ok {
			resp.Error = j.Code
			if resp.Error == "" {
				resp.Error = "update_busy"
			}
		}
		v := updSnapshot()
		v.Job = &j
		resp.Update = v
	case "update_confirm", "update_rollback", "update_ack_failed":
		if _, err := updateQuick(cmd); err != nil {
			resp.OK = false
			resp.Error, _ = updCode(err)
		}
		v := updSnapshot()
		resp.Update = v
	case "update_reboot":
		updSvc.mu.Lock()
		busy := updSvc.job.Running
		updSvc.mu.Unlock()
		if busy {
			resp.OK, resp.Error = false, "update_busy" // a restart in the middle of a copy would lose the previous version
			break
		}
		if !dryRun {
			go func() {
				time.Sleep(300 * time.Millisecond)
				_, _ = updRun(15*time.Second, "/sbin/reboot")
			}()
		}
	}
	return marshalLine(resp)
}

// registerUpdateRoutes: the HTTP form of the same commands (the phone app and the e2e tests use it).
func registerUpdateRoutes(mux *http.ServeMux, pinOn func() bool) {
	// M-2: apply, rollback, reboot and confirm change which system starts. They need the TV itself (loopback) or a
	// phone that passed the PIN (the server already asks for the login when the PIN is on). With the PIN off, only loopback.
	allowed := func(r *http.Request) bool {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err == nil {
			if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
				return true
			}
		}
		return pinOn != nil && pinOn()
	}
	reply := func(w http.ResponseWriter, cmd, path string) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(updateCommand(cmd, path, false))
	}
	mux.HandleFunc("/api/update/status", func(w http.ResponseWriter, r *http.Request) { reply(w, "update_status", "") })
	mux.HandleFunc("/api/update/list", func(w http.ResponseWriter, r *http.Request) { reply(w, "update_list", "") })
	for _, name := range []string{"check", "apply", "confirm", "rollback", "ack", "reboot"} {
		cmd := "update_" + name
		if name == "ack" {
			cmd = "update_ack_failed"
		}
		name := name
		mux.HandleFunc("/api/update/"+name, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				http.Error(w, `{"ok":false,"error":"method_not_allowed"}`, http.StatusMethodNotAllowed)
				return
			}
			if name != "check" && name != "ack" && !allowed(r) {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"ok":false,"error":"pin_required"}`))
				return
			}
			var req struct {
				Path string `json:"path"`
			}
			_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req)
			reply(w, cmd, req.Path)
		})
	}
}

// ---- background watcher: clean up, notice a failed update, confirm a good trial, give up on a bad one ----

var updProcessRunning = func(name string) bool {
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		if err == nil && strings.TrimSpace(string(b)) == name {
			return true
		}
	}
	return false
}

// updUIFresh: aegis-ui touches /tmp/aegis_ui_ok once a second after it drew 10 frames. A black screen with the
// process alive leaves the file old (M-1). Replaced by tests.
var updUIFresh = func() bool {
	fi, err := os.Stat("/tmp/aegis_ui_ok")
	return err == nil && time.Since(fi.ModTime()) < 10*time.Second
}

// updateWatcher runs for the life of aegisd. Poll is the pause between checks (tests use a short one).
func updateWatcher(stop <-chan struct{}, poll time.Duration) {
	// U-M2: partial downloads left by a power cut or a restart.
	netSvc.mu.Lock()
	busyNet := netSvc.job.Running
	netSvc.mu.Unlock()
	if !busyNet {
		updatenet.CleanWork(netDir())
	}
	wait := func(d time.Duration) bool {
		select {
		case <-stop:
			return false
		case <-time.After(d):
			return true
		}
	}
	if !wait(poll) {
		return
	}
	cleanup := func() {
		// Leftover .new files from a power cut, and a grubenv that was renamed away (needs a read-write mount).
		updSvc.op.Lock()
		defer updSvc.op.Unlock()
		if u, done, err := updOpen(nil, true); err == nil {
			u.CleanupStale()
			_ = done()
		}
	}
	// M-4: only a live medium or an old install end the watcher. A failed mount is tried again (about 20 times).
	var st update.Status
	for try := 0; try < 20; try++ {
		st = refreshUpdateStatus(true)
		if st.Supported || st.Reason == update.ErrLive.Error() {
			break
		}
		if try == 0 || st.Reason == "no_efi" || st.Reason == "boot_state" {
			cleanup()
			st = refreshUpdateStatus(true)
			if st.Supported {
				break
			}
		}
		if st.Reason == update.ErrLegacy.Error() {
			break
		}
		if !wait(poll) {
			return
		}
	}
	if !st.Supported {
		return
	}
	cleanup()
	healthy := time.Duration(0)
	rebooted := false
	for {
		st = refreshUpdateStatus(false)
		switch {
		case st.State == "testing" && !rebooted:
			if readSafeMode().Active {
				// The interface crashed over and over (the boot supervisor chose safe mode). GRUB already used its one
				// trial (tries=1), so one restart returns to the good space. Do it once.
				rebooted = true
				_, _ = updRun(15*time.Second, "/sbin/reboot")
				return
			}
			if updProcessRunning("aegis-ui") && updUIFresh() {
				healthy += poll
			} else {
				healthy = 0
			}
			if healthy >= updHealthyFor {
				if _, err := updateQuick("update_confirm"); err != nil {
					code, _ := updCode(err)
					if code == update.ErrSafeMode.Error() || code == update.ErrNotHealthy.Error() {
						return // do not insist
					}
					healthy = 0
				}
			}
		case st.State != "testing":
			healthy = 0
		}
		if !wait(poll) {
			return
		}
	}
}

func startUpdateWatcher() chan struct{} {
	stop := make(chan struct{})
	go updateWatcher(stop, 5*time.Second)
	return stop
}
