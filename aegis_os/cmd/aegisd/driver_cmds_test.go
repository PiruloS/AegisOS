package main

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aegis/internal/drivers"
)

func drvCall(t *testing.T, line string) map[string]any {
	t.Helper()
	return call(t, driversCommand(line))
}

func TestDriversCommands(t *testing.T) {
	data := []byte("firmware-bytes")
	h := md5.Sum(data)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/firmware-i915.tcz":
			_, _ = w.Write(data)
		case "/firmware-i915.tcz.md5.txt":
			_, _ = w.Write([]byte(hex.EncodeToString(h[:]) + "  firmware-i915.tcz\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sys, tcedir := t.TempDir(), t.TempDir()
	dev := filepath.Join(sys, "bus/pci/devices/0000_00_02.0")
	_ = os.MkdirAll(dev, 0o755)
	for f, v := range map[string]string{"class": "0x030000", "vendor": "0x8086", "device": "0x3e92"} {
		_ = os.WriteFile(filepath.Join(dev, f), []byte(v), 0o644)
	}
	oldEnv, oldCfg := drvEnv, drvConfig
	defer func() { drvEnv, drvConfig = oldEnv, oldCfg }()
	drvEnv = func() drivers.Env {
		return drivers.Env{Sys: sys, TCEInstalled: t.TempDir(), Kernel: drivers.KernelTag}
	}
	drvConfig = func() drivers.Config {
		return drivers.Config{Env: drvEnv(), Repo: srv.URL + "/", OptionalDir: filepath.Join(tcedir, "optional"),
			FreeBytes: func(string) (uint64, error) { return 1 << 30, nil }, RetryWait: time.Millisecond,
			Run: func(context.Context, string, ...string) error { return nil }}
	}

	m := drvCall(t, `{"cmd":"drivers_scan"}`)
	scan, _ := m["scan"].(map[string]any)
	if m["ok"] != true || scan == nil || len(scan["devices"].([]any)) != 1 || len(scan["candidates"].([]any)) != 1 {
		t.Fatalf("scan: %v", m)
	}
	if m := drvCall(t, `{"cmd":"drivers_status"}`); m["job"] != nil {
		t.Fatalf("status before any job: %v", m)
	}
	if m := drvCall(t, `{"cmd":"drivers_install","ids":[]}`); m["error"] != "ids_vacios" {
		t.Fatalf("empty: %v", m)
	}
	if m := drvCall(t, `{"cmd":"drivers_install","ids":["gpu-amd"]}`); m["error"] != "id_desconocido" {
		t.Fatalf("unknown: %v", m)
	}
	if m := drvCall(t, `{"cmd":"drivers_install","ids":["gpu-intel"]}`); m["ok"] != true {
		t.Fatalf("install: %v", m)
	}
	var job map[string]any
	for i := 0; i < 200; i++ {
		job, _ = drvCall(t, `{"cmd":"drivers_status"}`)["job"].(map[string]any)
		if job != nil && job["done"] == true {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if job == nil || job["ok"] != true || job["reboot_needed"] != true {
		t.Fatalf("job: %v", job)
	}
	if _, err := os.Stat(filepath.Join(tcedir, "optional", "firmware-i915.tcz")); err != nil {
		t.Fatal(err)
	}
	if m := drvCall(t, `{"cmd":"drivers_nvidia_info"}`); m["ok"] != true || m["nvidia"].(map[string]any)["viable"] != false {
		t.Fatalf("nvidia info: %v", m)
	}
	if m := drvCall(t, `{"cmd":"drivers_nvidia_install","accept_license":true}`); m["ok"] != false || m["error"] != "nvidia_no_disponible" {
		t.Fatalf("nvidia install: %v", m)
	}
}
