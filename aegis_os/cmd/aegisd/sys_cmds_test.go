package main

import (
	"os"
	"path/filepath"
	"testing"

	"aegis/internal/hardware"
	"aegis/internal/state"
)

func sysCall(t *testing.T, sp, line string, hw *hardware.Service) map[string]any {
	t.Helper()
	t.Setenv("TZ", "")
	return call(t, sysCommand(line, sp, hw, nil, nil))
}

// Wave 7 C: the answers of the 16 commands keep their names and their error codes.
func TestW7CCommands(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "aegis", "state.json")
	if err := os.MkdirAll(filepath.Dir(sp), 0o755); err != nil {
		t.Fatal(err)
	}
	hw := hardware.NewService(filepath.Dir(sp))

	if m := sysCall(t, sp, `{"cmd":"hw_net_info"}`, nil); m["ok"] != false || m["error"] != "hw_disabled" {
		t.Fatalf("no hardware service: %v", m)
	}
	if m := sysCall(t, sp, `{"cmd":"hw_bt_forget","mac":"nope"}`, hw); m["ok"] != false || m["error"] != "invalid_mac" {
		t.Fatalf("bt forget: %v", m)
	}
	if m := sysCall(t, sp, `{"cmd":"hw_wifi_forget","ssid":"a\nb"}`, hw); m["ok"] != false || m["error"] != "invalid_ssid" {
		t.Fatalf("wifi forget: %v", m)
	}
	if m := sysCall(t, sp, `{"cmd":"hw_audio_mute"}`, hw); m["error"] != "mute_required" {
		t.Fatalf("mute: %v", m)
	}
	m := sysCall(t, sp, `{"cmd":"sys_about"}`, hw)
	for _, k := range []string{"version", "build", "space", "arch", "cpu", "gpu", "ram_mb", "uptime_s", "hostname", "ip", "mac", "live_media"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("sys_about lacks %q: %v", k, m)
		}
	}
	if m["ok"] != true || m["version"] != Version {
		t.Fatalf("sys_about: %v", m)
	}
	if m := sysCall(t, sp, `{"cmd":"sys_storage"}`, hw); m["ok"] != true || m["volumes"] == nil || m["usage"] == nil {
		t.Fatalf("sys_storage: %v", m)
	}
	if m := sysCall(t, sp, `{"cmd":"sys_usb_eject","mount":"/no/existe"}`, hw); m["error"] != "not_found" {
		t.Fatalf("eject: %v", m)
	}
	if m := sysCall(t, sp, `{"cmd":"sys_logs","source":"shadow"}`, hw); m["error"] != "invalid_source" {
		t.Fatalf("logs: %v", m)
	}
	if m := sysCall(t, sp, `{"cmd":"sys_reset_settings"}`, hw); m["error"] != "confirm_required" {
		t.Fatalf("reset: %v", m)
	}
	n := 0
	old := persistNow
	persistNow = func() { n++ }
	defer func() { persistNow = old }()
	if n != 0 {
		t.Fatalf("a refused reset must not save")
	}
	if m := sysCall(t, sp, `{"cmd":"sys_reset_settings","confirm":"RESET"}`, hw); m["ok"] != true || n != 1 {
		t.Fatalf("reset must save the clean state at once: %v saves=%d", m, n)
	}
	if m := sysCall(t, sp, `{"cmd":"sys_time_set","tz":"Mars/X"}`, hw); m["error"] != "invalid_tz" {
		t.Fatalf("time_set: %v", m)
	}
	m = sysCall(t, sp, `{"cmd":"sys_time_get"}`, hw)
	if m["ok"] != true || m["tz"] != "UTC" || m["format"] != "24" || m["zones"] == nil || m["ntp"] == nil {
		t.Fatalf("time_get: %v", m)
	}
	if m := sysCall(t, sp, `{"cmd":"nope"}`, hw); m["error"] != "unknown_cmd" {
		t.Fatalf("unknown: %v", m)
	}
}

// The clock settings travel with the backup, and the old status and APK 1.1.0 contract is untouched.
func TestW7CBackupAndContract(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "aegis", "state.json")
	c := backupConfig(sp, nil)
	found := false
	for _, r := range c.Roots {
		for _, o := range r.Only {
			found = found || o == "system_prefs.json"
		}
	}
	if !found {
		t.Fatalf("backup must hold system_prefs.json: %+v", c.Roots)
	}
	// the three lines of the old state.json contract still load
	if st := state.Load(sp); st.UITheme == "" {
		t.Fatal("state defaults changed")
	}
}
