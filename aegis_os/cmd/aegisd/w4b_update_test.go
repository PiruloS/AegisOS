package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aegis/internal/update"
)

func w4bEntry(p, c string) update.FileEntry {
	h := sha256.Sum256([]byte(c))
	return update.FileEntry{Path: p, SHA256: hex.EncodeToString(h[:]), Size: int64(len(c))}
}

// Wave 4b: apply a package through the command, see pending_reboot, refuse a path outside AEGIS_UPDATE, and
// refuse to confirm a space that is not running.
func TestUpdateApplyCommand(t *testing.T) {
	d := t.TempDir()
	efi, tce := filepath.Join(d, "efi"), filepath.Join(d, "data")
	t.Setenv("AEGIS_DATA_DIR", tce)
	os.MkdirAll(filepath.Join(efi, "boot", "grub"), 0o755)
	os.MkdirAll(filepath.Join(efi, "boot", "A"), 0o755)
	os.MkdirAll(filepath.Join(tce, "tceA"), 0o755)
	cmdline := filepath.Join(d, "cmdline")
	os.WriteFile(cmdline, []byte("tce=UUID=x/tceA aegis_slot=A"), 0o644)
	if err := update.WriteEnv(filepath.Join(efi, "boot", "grub", "grubenv"), map[string]string{"slot": "A", "tries": "0"}); err != nil {
		t.Fatal(err)
	}
	si, _ := json.Marshal(update.SlotInfo{Version: "1.0", Files: []update.FileEntry{w4bEntry("boot/vmlinuz64", "k1")}})
	os.WriteFile(filepath.Join(efi, "boot", "A", "slot.info"), si, 0o644)

	old := updOpen
	defer func() { updOpen = old }()
	updOpen = func(p func(update.Progress), rw bool) (*update.Updater, func() error, error) {
		return update.New(update.Config{EFIRoot: efi, TCERoot: tce, CmdlineFile: cmdline, SafeModeFile: filepath.Join(d, "nosafe"),
			Progress: p, FreeBytes: func(string) (uint64, error) { return 1 << 40, nil }}), func() error { return nil }, nil
	}

	pkg := filepath.Join(tce, "AEGIS_UPDATE")
	os.MkdirAll(pkg, 0o755)
	os.WriteFile(filepath.Join(pkg, "vmlinuz"), []byte("k2"), 0o644)
	os.MkdirAll(filepath.Join(pkg, "boot"), 0o755)
	os.WriteFile(filepath.Join(pkg, "boot", "vmlinuz64"), []byte("k2"), 0o644)
	os.WriteFile(filepath.Join(pkg, "boot", "aegis_initrd.gz"), []byte("i2"), 0o644)
	mb, _ := json.Marshal(update.Manifest{Version: "2.0", Files: []update.FileEntry{w4bEntry("boot/vmlinuz64", "k2"), w4bEntry("boot/aegis_initrd.gz", "i2")}})
	os.WriteFile(filepath.Join(pkg, "manifest.json"), mb, 0o644)

	call := func(cmd, path string) map[string]any {
		var m map[string]any
		if err := json.Unmarshal(updateCommand(cmd, path, true), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if m := call("update_apply", filepath.Join(d, "otra")); m["ok"] != false || m["error"] != "not_allowed" {
		t.Fatalf("ruta fuera de AEGIS_UPDATE: %v", m)
	}
	if m := call("update_list", ""); len(m["update"].(map[string]any)["packages"].([]any)) != 1 {
		t.Fatalf("lista: %v", m)
	}
	if m := call("update_apply", pkg); m["ok"] != true {
		t.Fatalf("apply: %v", m)
	}
	for i := 0; i < 100; i++ {
		updSvc.mu.Lock()
		running := updSvc.job.Running
		updSvc.mu.Unlock()
		if !running {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	m := call("update_status", "")
	up := m["update"].(map[string]any)
	job := up["job"].(map[string]any)
	if job["ok"] != true || job["target"] != "B" || up["state"] != "pending_reboot" {
		t.Fatalf("estado tras apply: %v", up)
	}
	if m := call("update_confirm", ""); m["ok"] != false || m["error"] != "not_healthy" {
		t.Fatalf("confirm sin correr el espacio nuevo: %v", m)
	}
	call("update_apply", pkg)
	time.Sleep(300 * time.Millisecond)
	if j := call("update_status", "")["update"].(map[string]any)["job"].(map[string]any); j["ok"] != false || j["code"] != "update_pending" {
		t.Fatalf("segundo apply: %v", j)
	}
}
