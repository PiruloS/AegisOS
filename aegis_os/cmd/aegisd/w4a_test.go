package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aegis/internal/arcade"
	"aegis/internal/state"
)

func rawCall(line, sp string, l *arcade.Launcher) ([]byte, StatusResponse) {
	out := handleLine(line, sp, nil, true, nil, l, nil, nil, nil)
	var r StatusResponse
	_ = json.Unmarshal(out, &r)
	return out, r
}

// Contract with the boot supervisor and the TV: /tmp/aegis_safe_mode (one line) -> status "safe_mode".
func TestStatusPublishesSafeModeFromTheMarkerFile(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "aegis_safe_mode")
	t.Setenv("AEGIS_SAFE_MODE_FILE", marker)
	sp := filepath.Join(dir, "state.json")

	raw, r := rawCall(`{"cmd":"status"}`, sp, nil)
	if r.SafeMode == nil || r.SafeMode.Active || !strings.Contains(string(raw), `"safe_mode":{"active":false}`) {
		t.Fatalf("without the file safe mode is off: %s", raw)
	}
	for text, want := range map[string]string{
		"crash_loop\n":            "crash_loop",
		"boot_option":             "boot_option",
		"  Crash_Loop  \nsegunda": "crash_loop",
		"\n":                      "unknown",
		"<b>x</b>; rm -rf\n":      "bxbrm-rf",
	} {
		if err := os.WriteFile(marker, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		raw, r = rawCall(`{"cmd":"status"}`, sp, nil)
		if r.SafeMode == nil || !r.SafeMode.Active || r.SafeMode.Reason != want {
			t.Fatalf("%q: want reason %q, got %+v", text, want, r.SafeMode)
		}
	}
	_ = os.WriteFile(marker, []byte("crash_loop\n"), 0o644)
	raw, _ = rawCall(`{"cmd":"status"}`, sp, nil)
	if !strings.Contains(string(raw), `"safe_mode":{"active":true,"reason":"crash_loop"}`) {
		t.Fatalf("contract text changed: %s", raw)
	}
	if _, r = rawCall(`{"cmd":"safe_mode_clear","dry_run":true}`, sp, nil); !r.OK {
		t.Fatalf("clear: %+v", r)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the marker must be removed")
	}
	// Clearing twice is fine.
	if _, r = rawCall(`{"cmd":"safe_mode_clear","dry_run":true}`, sp, nil); !r.OK {
		t.Fatalf("second clear: %+v", r)
	}
}

func waitJob(t *testing.T, sp string, l *arcade.Launcher) BackupJob {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		_, r := rawCall(`{"cmd":"backup_status"}`, sp, l)
		if r.Backup != nil && r.Backup.Done {
			return *r.Backup
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the job did not finish")
	return BackupJob{}
}

func TestBackupAndRestoreThroughTheSocket(t *testing.T) {
	dir := t.TempDir()
	usb := filepath.Join(dir, "usb")
	_ = os.MkdirAll(usb, 0o755)
	old := usbVolumes
	usbVolumes = func() []string { return []string{usb} }
	defer func() { usbVolumes = old }()

	sp := filepath.Join(dir, "aegis", "state.json")
	state.SetUIPrefs(sp, "mono", nil, nil, nil, 0, "")
	repo := arcade.NewRepository(filepath.Join(dir, "arcade"), filepath.Join(dir, "cores"))
	l := arcade.NewLauncher(repo, nil)
	l.ConfigRoot = filepath.Join(dir, "ra")
	save := filepath.Join(l.ConfigRoot, "saves", "Game.srm")
	_ = os.MkdirAll(filepath.Dir(save), 0o755)
	_ = os.WriteFile(save, []byte("SAVE-1"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "aegis", "pads.json"), []byte(`{"swap_ab":true}`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "aegis", "remote.json"), []byte(`{"pin":"1234"}`), 0o644)

	// Not a connected drive: refused, nothing written.
	if _, r := rawCall(`{"cmd":"backup_usb","path":`+mustJSON(filepath.Join(dir, "elsewhere"))+`}`, sp, l); !r.OK {
		t.Fatalf("job should start and then fail: %+v", r)
	}
	if j := waitJob(t, sp, l); j.OK || j.Code != "not_allowed" {
		t.Fatalf("want not_allowed, got %+v", j)
	}
	if _, err := os.Stat(filepath.Join(dir, "elsewhere")); err == nil {
		t.Fatal("must not write outside the drives")
	}

	if _, r := rawCall(`{"cmd":"backup_usb"}`, sp, l); !r.OK {
		t.Fatalf("start: %+v", r)
	}
	j := waitJob(t, sp, l)
	if !j.OK || j.Kind != "backup" || j.Files < 3 || !strings.HasPrefix(j.Dir, filepath.Join(usb, "AegisBackup")) {
		t.Fatalf("backup job: %+v", j)
	}
	if _, err := os.Stat(filepath.Join(j.Dir, "config", "remote.json")); err == nil {
		t.Fatal("the PIN file must not be in the backup")
	}
	raw, r := rawCall(`{"cmd":"backup_list"}`, sp, l)
	if len(r.Backups) != 1 || !r.Backups[0].Valid || r.Backups[0].Kind != "usb" || !strings.Contains(string(raw), `"backups"`) {
		t.Fatalf("list: %s", raw)
	}

	_ = os.WriteFile(save, []byte("SAVE-2-NEWER"), 0o644)
	state.SetUIPrefs(sp, "emerald", nil, nil, nil, 0, "")
	// Applying without checking first is refused.
	if _, r = rawCall(`{"cmd":"restore_apply","path":`+mustJSON(j.Dir)+`}`, sp, l); r.OK || r.Error != "no_plan" {
		t.Fatalf("restore without a plan: %+v", r)
	}
	// A folder that is not a backup of a connected drive is refused.
	if _, r = rawCall(`{"cmd":"restore_plan","path":`+mustJSON(dir)+`}`, sp, l); r.OK || r.Error != "not_allowed" {
		t.Fatalf("plan outside the drives: %+v", r)
	}
	if _, r = rawCall(`{"cmd":"restore_plan","path":`+mustJSON(j.Dir)+`}`, sp, l); !r.OK {
		t.Fatalf("plan: %+v", r)
	}
	pj := waitJob(t, sp, l)
	if !pj.OK || pj.Plan == nil || pj.Plan.Replace != 2 {
		t.Fatalf("plan job: %+v", pj)
	}
	if b, _ := os.ReadFile(save); string(b) != "SAVE-2-NEWER" {
		t.Fatal("a plan changes nothing")
	}
	if _, r = rawCall(`{"cmd":"restore_apply","path":`+mustJSON(j.Dir)+`}`, sp, l); !r.OK {
		t.Fatalf("apply: %+v", r)
	}
	rj := waitJob(t, sp, l)
	if !rj.OK || rj.Restore == nil || rj.Restore.Replaced != 2 || rj.Restore.UndoDir == "" {
		t.Fatalf("restore job: %+v", rj)
	}
	if b, _ := os.ReadFile(save); string(b) != "SAVE-1" || state.Load(sp).UITheme != "mono" {
		t.Fatalf("restore did not bring the data back: %q %q", mustRead(save), state.Load(sp).UITheme)
	}
	// What was replaced is listed as an undo copy.
	_, r = rawCall(`{"cmd":"backup_list"}`, sp, l)
	undo := 0
	for _, b := range r.Backups {
		if b.Kind == "undo" {
			undo++
		}
	}
	if undo != 1 {
		t.Fatalf("expected one undo copy: %+v", r.Backups)
	}
}

func mustRead(p string) string {
	b, _ := os.ReadFile(p)
	return string(b)
}
