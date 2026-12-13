package main

// 0.9.1: look for a newer AegisOS once at power-on (when there is internet). It only ASKS GitHub
// (/releases/latest, via updatenet.Check) and keeps the answer; it never downloads anything: the owner
// must accept on the TV (update_net_download). Commands:
//
//	update_auto_get                 -> {"auto": {...}}
//	update_auto_set {"enabled":b}   turn the automatic check on/off (default on); turning it on checks again now
//
// "auto" appears also in status as "update_auto". Versions are compared by number (0.10 is newer than 0.9).

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"aegis/internal/state"
	"aegis/internal/updatenet"
)

const autoFile = "update_auto.json"

// AutoView is what the TV shows ("Hay una version nueva: 0.9.2").
type AutoView struct {
	Enabled   bool   `json:"enabled"`
	Checking  bool   `json:"checking"`
	Checked   bool   `json:"checked"` // at least one answer since power-on
	CheckedAt string `json:"checked_at,omitempty"`
	Current   string `json:"current,omitempty"`
	Latest    string `json:"latest,omitempty"`
	Newer     bool   `json:"newer"` // true: a newer Release exists (nothing was downloaded)
	URL       string `json:"url,omitempty"`
	Error     string `json:"error,omitempty"` // stable code, e.g. no_network, rate_limited
}

var autoSvc struct {
	mu   sync.Mutex
	view AutoView
}

// Replaced by tests: seconds between retries while the network is not up yet, and how many tries.
var (
	autoRetryWait = 30 * time.Second
	autoTries     = 6
)

func autoPath() string { return filepath.Join(state.DataDir(), autoFile) }

// autoEnabled: on unless the owner turned it off.
func autoEnabled() bool {
	var f struct {
		Enabled *bool `json:"enabled"`
	}
	if b, err := os.ReadFile(autoPath()); err == nil && json.Unmarshal(b, &f) == nil && f.Enabled != nil {
		return *f.Enabled
	}
	return true
}

func autoSetEnabled(on bool) error {
	b, _ := json.Marshal(map[string]bool{"enabled": on})
	p := autoPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".new"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func autoUpdateView() *AutoView {
	autoSvc.mu.Lock()
	v := autoSvc.view
	autoSvc.mu.Unlock()
	v.Enabled = autoEnabled()
	return &v
}

// runAutoCheck asks GitHub up to autoTries times (the network may come up late) and stores the answer.
func runAutoCheck() {
	autoSvc.mu.Lock()
	if autoSvc.view.Checking {
		autoSvc.mu.Unlock()
		return
	}
	autoSvc.view.Checking = true
	autoSvc.mu.Unlock()
	defer func() {
		recover() // a failed check must never stop aegisd
		autoSvc.mu.Lock()
		autoSvc.view.Checking = false
		autoSvc.mu.Unlock()
	}()
	for i := 0; i < autoTries; i++ {
		if !autoEnabled() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		rel, err := updatenet.Check(ctx, netConfig(nil))
		cancel()
		code := ""
		if err != nil {
			code, _ = updatenet.CodeOf(err)
		}
		if err != nil && code == updatenet.CodeNoNetwork && i < autoTries-1 {
			time.Sleep(autoRetryWait)
			continue
		}
		autoSvc.mu.Lock()
		v := AutoView{Checking: true, Checked: true, CheckedAt: time.Now().UTC().Format(time.RFC3339), Error: code}
		if rel != nil {
			v.Current, v.Latest, v.Newer, v.URL = rel.Current, rel.Latest, rel.Newer, rel.URL
			// keep it for update_net_status too; this stores a description only, nothing is downloaded
			netSvc.mu.Lock()
			netSvc.last = rel
			netSvc.mu.Unlock()
		}
		if err != nil && code != "" && rel == nil {
			v.Newer = false
		}
		autoSvc.view = v
		autoSvc.mu.Unlock()
		return
	}
}

// startAutoUpdateCheck is called once at start: one check in the background, if enabled.
func startAutoUpdateCheck() {
	if autoEnabled() {
		go runAutoCheck()
	}
}

// updateAutoCommand answers update_auto_get and update_auto_set.
func updateAutoCommand(line string) []byte {
	var req struct {
		Cmd     string `json:"cmd"`
		Enabled *bool  `json:"enabled"`
	}
	_ = json.Unmarshal([]byte(strings.TrimSpace(line)), &req)
	resp := struct {
		OK    bool      `json:"ok"`
		Cmd   string    `json:"cmd"`
		Error string    `json:"error,omitempty"`
		Auto  *AutoView `json:"auto,omitempty"`
	}{OK: true, Cmd: req.Cmd}
	if req.Cmd == "update_auto_set" {
		if req.Enabled == nil {
			resp.OK, resp.Error = false, "missing_enabled"
		} else if err := autoSetEnabled(*req.Enabled); err != nil {
			resp.OK, resp.Error = false, "io_error"
		} else if *req.Enabled {
			go runAutoCheck()
		}
	}
	resp.Auto = autoUpdateView()
	b, _ := json.Marshal(resp)
	return append(b, '\n')
}
