package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aegis/internal/update"
)

func r3NetDirs(t *testing.T, names ...string) string {
	t.Helper()
	t.Setenv("AEGIS_DATA_DIR", t.TempDir())
	d := netDir()
	for _, n := range names {
		if err := os.MkdirAll(filepath.Join(d, n, "boot"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func r3Exists(p string) bool { _, err := os.Stat(p); return err == nil }

// U-M1: a package with a wrong signature is refused before anything is mounted or written.
func TestUpdateApplyRefusesBadSignature(t *testing.T) {
	d := r3NetDirs(t, "net-2.0.0")
	pkg := filepath.Join(d, "net-2.0.0")
	_ = os.WriteFile(filepath.Join(pkg, "manifest.json"), []byte(`{"version":"2.0.0","files":[]}`), 0o644)
	_ = os.WriteFile(filepath.Join(pkg, "manifest.sig"), []byte("AAAA"), 0o644)
	opened := false
	old := updOpen
	defer func() { updOpen = old }()
	updOpen = func(p func(update.Progress), rw bool) (*update.Updater, func() error, error) {
		opened = true
		return nil, nil, fmt.Errorf("no deberia abrirse")
	}
	err := runUpdateJob("apply", pkg, func(func(*UpdateJob)) {})
	if code, _ := updCode(err); code != "bad_signature" || opened {
		t.Fatalf("code=%q opened=%v err=%v", code, opened, err)
	}
	// "check" does not write, so it is not blocked by this rule
	if err := runUpdateJob("check", pkg, func(func(*UpdateJob)) {}); err == nil {
		t.Fatal("expected the opener error for check")
	}
}

// U-M2: downloaded copies go away after a good apply/confirm, except the one on trial.
func TestCleanNetDownloads(t *testing.T) {
	d := r3NetDirs(t, "net-1.0.0", "net-1.1.0", "usb")
	netSvc.mu.Lock()
	netSvc.job.Running = true
	netSvc.mu.Unlock()
	cleanNetDownloads("") // a download is running: touch nothing
	netSvc.mu.Lock()
	netSvc.job.Running = false
	netSvc.mu.Unlock()
	if !r3Exists(filepath.Join(d, "net-1.0.0")) {
		t.Fatal("cleaned while a download ran")
	}
	cleanNetDownloads(filepath.Join(d, "net-1.1.0"))
	if r3Exists(filepath.Join(d, "net-1.0.0")) || !r3Exists(filepath.Join(d, "net-1.1.0")) || !r3Exists(filepath.Join(d, "usb")) {
		t.Fatal("keep rule broken")
	}
	cleanNetDownloads("")
	if r3Exists(filepath.Join(d, "net-1.1.0")) || !r3Exists(filepath.Join(d, "usb")) {
		t.Fatal("confirm clean broken")
	}
}

// U-B2: no new download while an apply runs.
func TestNetDownloadRefusedWhileApplying(t *testing.T) {
	r3NetDirs(t)
	netSvc.mu.Lock()
	netSvc.job = NetJob{}
	netSvc.mu.Unlock()
	updSvc.mu.Lock()
	updSvc.job = UpdateJob{Kind: "apply", Running: true}
	updSvc.mu.Unlock()
	defer func() { updSvc.mu.Lock(); updSvc.job = UpdateJob{}; updSvc.mu.Unlock() }()
	r := netCall(t, `{"cmd":"update_net_download"}`)
	if r.OK || r.Error != "busy" || r.Job == nil || r.Job.Code != "busy" {
		t.Fatalf("%+v", r)
	}
}

// U-B3: update_net_cancel stops a stuck download; a panic does not leave Running set.
func TestNetCancelAndRecover(t *testing.T) {
	r3NetDirs(t)
	netSvc.mu.Lock()
	netSvc.job = NetJob{}
	netSvc.mu.Unlock()
	release := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/PiruloS/AegisOS/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"tag_name":"v9.0.0","assets":[{"name":"aegis.tar","size":100000,"browser_download_url":"http://%s/dl"}]}`, r.Host)
	})
	mux.HandleFunc("/dl", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100000")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	defer close(release)
	oa, oi, oc, ofb, oap := netAPIBase, netInsecure, netCurrent, netFreeBytes, netApply
	defer func() { netAPIBase, netInsecure, netCurrent, netFreeBytes, netApply = oa, oi, oc, ofb, oap }()
	netAPIBase, netInsecure = srv.URL, true
	netCurrent = func() string { return "1.0.0" }
	netFreeBytes = func(string) (uint64, error) { return 1 << 40, nil }

	if r := netCall(t, `{"cmd":"update_net_download"}`); !r.OK {
		t.Fatalf("%+v", r)
	}
	time.Sleep(300 * time.Millisecond)
	if r := netCall(t, `{"cmd":"update_net_cancel"}`); !r.OK {
		t.Fatalf("%+v", r)
	}
	j := waitJob2(t)
	if j.OK || j.Running || j.Code != "canceled" {
		t.Fatalf("after cancel: %+v", j)
	}
	if r := netCall(t, `{"cmd":"update_net_cancel"}`); !r.OK { // nothing running: harmless
		t.Fatalf("%+v", r)
	}
	// panic inside the job: Running goes false with an error code
	netSvc.mu.Lock()
	netSvc.job = NetJob{}
	netSvc.mu.Unlock()
	netFreeBytes = func(string) (uint64, error) { panic("boom") }
	netCall(t, `{"cmd":"update_net_download"}`)
	j = waitJob2(t)
	if j.Running || j.OK {
		t.Fatalf("after failure: %+v", j)
	}
}
