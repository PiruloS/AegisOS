package main

// 0.8.3: install drivers from the internet (internal/drivers). One JSON line in, one JSON line out
// (contract for the TV: docs/handover/drivers_net_083.md):
//
//	drivers_scan                       hardware, firmware the kernel asked for, what can be installed
//	drivers_install {ids:[...]}        job (poll drivers_status): download from the Tiny Core repo, check md5, tce-load -i
//	drivers_status                     the job
//	drivers_nvidia_info                always viable:false (nvidia_no_disponible) and why
//	drivers_nvidia_install {accept_license}   always error nvidia_no_disponible
//
// Errors: sin_red, sin_espacio, no_disponible, md5_malo, demasiado_grande, cancelado, error_instalar, id_desconocido,
// ocupado, ids_vacios, nvidia_no_disponible.

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"aegis/internal/drivers"
	"aegis/internal/state"
	"aegis/internal/update"
)

// DrvStep is the outcome of one requested id.
type DrvStep struct {
	ID     string   `json:"id"`
	OK     bool     `json:"ok"`
	Code   string   `json:"code,omitempty"`
	Detail string   `json:"detail,omitempty"`
	Loaded []string `json:"installed,omitempty"`
}

// DrvJob is the running (or last) install.
type DrvJob struct {
	Running      bool      `json:"running"`
	Done         bool      `json:"done"`
	OK           bool      `json:"ok"`
	Step         string    `json:"step,omitempty"` // resolve | download | install | persist
	ID           string    `json:"id,omitempty"`   // candidate being worked on
	Pkg          string    `json:"pkg,omitempty"`
	Index        int       `json:"index"`
	Count        int       `json:"count"`
	DoneBytes    int64     `json:"done_bytes"`
	TotalBytes   int64     `json:"total_bytes"`
	Results      []DrvStep `json:"results"`
	Persisted    bool      `json:"persisted"`
	RebootNeeded bool      `json:"reboot_needed"`
	Code         string    `json:"code,omitempty"`
	Detail       string    `json:"detail,omitempty"`
}

// DrvResponse is the answer of the drivers_* commands.
type DrvResponse struct {
	OK        bool                `json:"ok"`
	Cmd       string              `json:"cmd"`
	Version   string              `json:"version"`
	Phase     int                 `json:"phase"`
	Error     string              `json:"error,omitempty"`
	Detail    string              `json:"detail,omitempty"`
	Scan      *drivers.Scan       `json:"scan,omitempty"`
	Installed *bool               `json:"installed_system,omitempty"` // true: the choice stays after a restart
	Job       *DrvJob             `json:"job,omitempty"`
	Nvidia    *drivers.NvidiaInfo `json:"nvidia,omitempty"`
}

var drvSvc = struct {
	mu  sync.Mutex
	job DrvJob
}{}

// Replaced by tests.
var (
	drvEnv = func() drivers.Env {
		return drivers.Env{Dmesg: func() string {
			out, _ := exec.Command("dmesg").CombinedOutput()
			return string(out)
		}}
	}
	drvConfig = func() drivers.Config {
		opt, onboot := filepath.Join(state.DataDir(), "drivers", "optional"), ""
		if l, err := filepath.EvalSymlinks("/etc/sysconfig/tcedir"); err == nil {
			opt = filepath.Join(l, "optional")
			if installedSystem() {
				onboot = filepath.Join(l, "onboot.lst")
			}
		}
		return drivers.Config{Env: drvEnv(), OptionalDir: opt, OnBootList: onboot,
			FreeBytes: func(d string) (uint64, error) { return update.DiskFree(d) }}
	}
)

func startDriversJob(ids []string) (DrvJob, string, bool) {
	cfg := drvConfig()
	cands := make([]drivers.Candidate, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		c, ok := drivers.Lookup(cfg.Env, id)
		if !ok {
			return DrvJob{}, id, false
		}
		cands = append(cands, c)
	}
	drvSvc.mu.Lock()
	if drvSvc.job.Running {
		j := drvSvc.job
		drvSvc.mu.Unlock()
		return j, "", false
	}
	drvSvc.job = DrvJob{Running: true, Step: "resolve", Results: []DrvStep{}}
	drvSvc.mu.Unlock()
	set := func(f func(*DrvJob)) {
		drvSvc.mu.Lock()
		f(&drvSvc.job)
		drvSvc.mu.Unlock()
	}
	var cur string
	cfg.Progress = func(p drivers.Progress) {
		set(func(j *DrvJob) {
			j.Step, j.ID, j.Pkg, j.Index, j.Count, j.DoneBytes, j.TotalBytes = p.Step, cur, p.Pkg, p.Index, p.Count, p.Done, p.Total
		})
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Minute)
		defer cancel()
		var failErr error
		for _, c := range cands {
			cur = c.ID
			res, err := drivers.Install(ctx, cfg, c)
			st := DrvStep{ID: c.ID, OK: err == nil, Loaded: res.Installed}
			if err != nil {
				st.Code, st.Detail = drivers.CodeOf(err)
				failErr = err
			}
			set(func(j *DrvJob) {
				j.Results = append(j.Results, st)
				j.Persisted = j.Persisted || res.Persisted
				j.RebootNeeded = j.RebootNeeded || res.RebootNeeded
			})
			if err != nil {
				break
			}
		}
		set(func(j *DrvJob) {
			j.Running, j.Done, j.OK = false, true, failErr == nil
			if failErr != nil {
				j.Code, j.Detail = drivers.CodeOf(failErr)
			}
		})
	}()
	drvSvc.mu.Lock()
	j := drvSvc.job
	drvSvc.mu.Unlock()
	return j, "", true
}

func driversCommand(line string) []byte {
	var req struct {
		Cmd           string   `json:"cmd"`
		IDs           []string `json:"ids"`
		AcceptLicense bool     `json:"accept_license"`
	}
	_ = json.Unmarshal([]byte(strings.TrimSpace(line)), &req)
	resp := DrvResponse{OK: true, Cmd: req.Cmd, Version: Version, Phase: Phase}
	switch req.Cmd {
	case "drivers_scan":
		s := drivers.DoScan(drvEnv())
		inst := installedSystem()
		resp.Scan, resp.Installed = &s, &inst
	case "drivers_install":
		if len(req.IDs) == 0 || len(req.IDs) > 8 {
			resp.OK, resp.Error, resp.Detail = false, "ids_vacios", "dime que drivers instalar (de 1 a 8)"
			break
		}
		j, bad, ok := startDriversJob(req.IDs)
		switch {
		case bad != "":
			resp.OK, resp.Error, resp.Detail = false, drivers.CodeUnknownID, "ese id no existe o su hardware no esta: "+bad
		case !ok:
			resp.OK, resp.Error, resp.Job = false, drivers.CodeBusy, &j
		default:
			resp.Job = &j
		}
	case "drivers_status":
		drvSvc.mu.Lock()
		j := drvSvc.job
		drvSvc.mu.Unlock()
		if j.Running || j.Done {
			resp.Job = &j
		}
	case "drivers_nvidia_info":
		n := drivers.Nvidia()
		resp.Nvidia = &n
	case "drivers_nvidia_install":
		n := drivers.Nvidia()
		resp.OK, resp.Error, resp.Detail, resp.Nvidia = false, drivers.CodeNvidiaNone, n.Reason, &n
	}
	return marshalLine(resp)
}
