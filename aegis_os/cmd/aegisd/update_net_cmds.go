package main

// Wave 7 D: look for and download updates from GitHub Releases (internal/updatenet). Each command is one JSON line in
// and one JSON line out (see docs/handover/w7d_update_github.md):
//
//	update_net_check                  ask GitHub (a few seconds) -> check {current, latest, newer, url, size, notes, signed}
//	update_net_download {apply?}      job: ask, download, unpack, check the signature, then (apply != false) Apply
//	update_net_status                 source, last check and the download job (the TV polls it)
//	update_net_cancel                 stop the download job that runs now (U-B3)
//	update_source_set {owner, repo}   change where updates come from (default PiruloS/AegisOS)
//	update_pkg_sig {path}             "valid" | "unsigned" | "bad_signature" for a package folder (USB packages: M-5)
//
// Errors are short codes in "error" (the TV translates them): source_private, no_network, rate_limited, bad_source,
// bad_response, no_asset, up_to_date, not_newer, too_big, no_space, download_failed, bad_package, bad_signature, busy.

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"aegis/internal/state"
	"aegis/internal/update"
	"aegis/internal/updatenet"
)

const (
	netDefaultOwner = "PiruloS"
	netDefaultRepo  = "AegisOS"
	netSourceFile   = "update_source.json"
)

// NetSource is where updates come from.
type NetSource struct {
	Owner string `json:"owner"`
	Repo  string `json:"repo"`
}

// NetJob is the running (or last) download.
type NetJob struct {
	Running    bool   `json:"running"`
	Done       bool   `json:"done"`
	OK         bool   `json:"ok"`
	Step       string `json:"step,omitempty"` // check | download | extract | verify | apply
	DoneBytes  int64  `json:"done_bytes"`
	TotalBytes int64  `json:"total_bytes"`
	Version    string `json:"version,omitempty"`
	Dir        string `json:"dir,omitempty"`
	Applying   bool   `json:"applying"`              // the Apply job of internal/update was started (follow update_status)
	Code       string `json:"code,omitempty"`        // stable error code
	Detail     string `json:"detail,omitempty"`      // simple Spanish text
	ApplyError string `json:"apply_error,omitempty"` // code if Apply could not start
}

// NetResponse is the answer of the update_net_* commands.
type NetResponse struct {
	OK        bool               `json:"ok"`
	Cmd       string             `json:"cmd"`
	Version   string             `json:"version"`
	Phase     int                `json:"phase"`
	Error     string             `json:"error,omitempty"`
	Detail    string             `json:"detail,omitempty"`
	Source    *NetSource         `json:"source,omitempty"`
	Check     *updatenet.Release `json:"check,omitempty"`
	Job       *NetJob            `json:"job,omitempty"`
	Signature string             `json:"signature,omitempty"`
}

var netSvc = struct {
	mu     sync.Mutex
	last   *updatenet.Release
	job    NetJob
	cancel context.CancelFunc // of the running job (nil when none)
}{}

// Replaced by tests.
var (
	netDir     = func() string { return filepath.Join(state.DataDir(), updPackageDirName) }
	netCurrent = func() string {
		st := refreshUpdateStatus(false)
		if st.Supported {
			slot := st.Running
			if slot == "" {
				slot = st.Active
			}
			if v := st.Slots[slot].Version; v != "" {
				return v
			}
		}
		return Version
	}
	netAPIBase   = "" // empty: https://api.github.com
	netInsecure  = false
	netPubKey    ed25519.PublicKey // tests only; nil = the embedded key
	netClient    *http.Client
	netApply     = func(dir string) (UpdateJob, bool) { return startUpdateJob("apply", dir) }
	netFreeBytes = func(dir string) (uint64, error) { return update.DiskFree(dir) }
)

func netSourcePath() string { return filepath.Join(state.DataDir(), netSourceFile) }

func loadNetSource() NetSource {
	s := NetSource{Owner: netDefaultOwner, Repo: netDefaultRepo}
	var f NetSource
	if b, err := os.ReadFile(netSourcePath()); err == nil && json.Unmarshal(b, &f) == nil && updatenet.ValidSource(f.Owner, f.Repo) {
		s = f
	}
	return s
}

func saveNetSource(s NetSource) error {
	b, _ := json.Marshal(s)
	p := netSourcePath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".new"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func netConfig(progress func(updatenet.Progress)) updatenet.Config {
	s := loadNetSource()
	c := updatenet.Config{Owner: s.Owner, Repo: s.Repo, APIBase: netAPIBase, Dir: netDir(), Current: netCurrent(),
		PubKey: netPubKey, AllowInsecure: netInsecure, FreeBytes: netFreeBytes, Progress: progress}
	if netClient != nil {
		c.Client = netClient
	}
	return c
}

func netFail(resp *NetResponse, err error) {
	resp.OK = false
	resp.Error, resp.Detail = updatenet.CodeOf(err)
}

func startNetDownload(apply bool) (NetJob, bool) {
	// U-B2: while internal/update writes a package, a new download could delete the folder it is reading.
	updSvc.mu.Lock()
	applying := updSvc.job.Running && updSvc.job.Kind == "apply"
	updSvc.mu.Unlock()
	netSvc.mu.Lock()
	if applying || netSvc.job.Running {
		j := netSvc.job
		netSvc.mu.Unlock()
		if applying && !j.Running {
			j = NetJob{Done: true, Code: "busy", Detail: "se esta instalando una actualizacion"}
		}
		return j, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	netSvc.cancel = cancel
	netSvc.job = NetJob{Running: true, Step: "check"}
	netSvc.mu.Unlock()
	set := func(f func(*NetJob)) {
		netSvc.mu.Lock()
		f(&netSvc.job)
		netSvc.mu.Unlock()
	}
	cfg := netConfig(func(p updatenet.Progress) {
		set(func(j *NetJob) { j.Step, j.DoneBytes, j.TotalBytes = p.Step, p.Done, p.Total })
	})
	go func() {
		var err error
		// U-B3: a panic must not leave Running fixed for ever.
		defer func() {
			if r := recover(); r != nil {
				err = &updatenet.Error{Code: updatenet.CodeDownload, Detail: fmt.Sprint("error interno: ", r)}
			}
			cancel()
			netSvc.mu.Lock()
			netSvc.cancel = nil
			netSvc.mu.Unlock()
			set(func(j *NetJob) {
				j.Running, j.Done, j.OK = false, true, err == nil
				if err != nil {
					j.Code, j.Detail = updatenet.CodeOf(err)
				}
			})
		}()
		err = runNetDownload(ctx, cfg, apply, set)
	}()
	netSvc.mu.Lock()
	j := netSvc.job
	netSvc.mu.Unlock()
	return j, true
}

func runNetDownload(ctx context.Context, cfg updatenet.Config, apply bool, set func(func(*NetJob))) error {
	rel, err := updatenet.Check(ctx, cfg)
	if rel != nil {
		netSvc.mu.Lock()
		netSvc.last = rel
		netSvc.mu.Unlock()
	}
	if err != nil {
		return err
	}
	set(func(j *NetJob) { j.Version, j.Step, j.TotalBytes = rel.Latest, "download", rel.Size })
	dir, err := updatenet.Download(ctx, cfg, rel)
	if err != nil {
		return err
	}
	set(func(j *NetJob) { j.Dir = dir })
	if !apply {
		return nil
	}
	// internal/update does the real work: it checks every SHA-256 and writes the idle space. It does not restart.
	set(func(j *NetJob) { j.Step = "apply" })
	aj, ok := netApply(dir)
	set(func(j *NetJob) {
		j.Applying = ok
		if !ok {
			j.ApplyError = aj.Code
			if j.ApplyError == "" {
				j.ApplyError = "update_busy"
			}
		}
	})
	return nil
}

// updateNetCommand answers the update_net_* commands, update_source_set and update_pkg_sig.
func updateNetCommand(line string) []byte {
	var req struct {
		Cmd   string `json:"cmd"`
		Owner string `json:"owner"`
		Repo  string `json:"repo"`
		Path  string `json:"path"`
		Apply *bool  `json:"apply"`
	}
	_ = json.Unmarshal([]byte(strings.TrimSpace(line)), &req)
	resp := NetResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase}
	src := loadNetSource()
	switch req.Cmd {
	case "update_net_check":
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		rel, err := updatenet.Check(ctx, netConfig(nil))
		if rel != nil {
			netSvc.mu.Lock()
			netSvc.last = rel
			netSvc.mu.Unlock()
			resp.Check = rel
		}
		if err != nil {
			netFail(&resp, err)
		}
		resp.Source = &src
	case "update_net_download":
		j, ok := startNetDownload(req.Apply == nil || *req.Apply)
		resp.OK, resp.Job, resp.Source = ok, &j, &src
		if !ok {
			resp.Error = "busy"
		}
	case "update_net_status":
		netSvc.mu.Lock()
		last, j := netSvc.last, netSvc.job
		netSvc.mu.Unlock()
		resp.Check, resp.Source = last, &src
		if j.Running || j.Done {
			resp.Job = &j
		}
	case "update_net_cancel":
		// U-B3: stop the running download (the job ends with code canceled). Nothing running: ok, nothing to do.
		netSvc.mu.Lock()
		cancel := netSvc.cancel
		netSvc.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	case "update_source_set":
		if !updatenet.ValidSource(req.Owner, req.Repo) {
			resp.OK, resp.Error = false, updatenet.CodeBadSource
			resp.Detail = "owner y repo solo pueden tener letras, numeros, punto, guion y guion bajo"
			break
		}
		if err := saveNetSource(NetSource{Owner: req.Owner, Repo: req.Repo}); err != nil {
			resp.OK, resp.Error, resp.Detail = false, "io_error", err.Error()
			break
		}
		netSvc.mu.Lock()
		netSvc.last = nil // the old answer was about another repository
		netSvc.mu.Unlock()
		src = loadNetSource()
		resp.Source = &src
	case "update_pkg_sig":
		p := filepath.Clean(strings.TrimSpace(req.Path))
		if !validUpdatePath(updatePackageRoots(), p) {
			resp.OK, resp.Error = false, "not_allowed"
			break
		}
		resp.Signature = updatenet.VerifyDir(p, updatenet.PublicKey())
	}
	return marshalLine(resp)
}
