package state

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type bkFixture struct {
	cfg      BackupConfig
	stateDir string
	usb      string
	saves    string
}

func write(t *testing.T, p, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	// Windows may hold a file for a moment (scanner): retry shortly.
	var werr error
	for i := 0; i < 20; i++ {
		if werr = os.WriteFile(p, []byte(data), 0o644); werr == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if werr != nil {
		t.Fatal(werr)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func sumOf(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func newBackupFixture(t *testing.T) *bkFixture {
	t.Helper()
	tmp := t.TempDir()
	f := &bkFixture{stateDir: filepath.Join(tmp, "aegis"), usb: filepath.Join(tmp, "usb"), saves: filepath.Join(tmp, "ra", "saves")}
	_ = os.MkdirAll(f.usb, 0o755)
	sp := filepath.Join(f.stateDir, "state.json")
	SetUIPrefs(sp, "amber", nil, nil, nil, 115, "")
	AddCustomApp(sp, CustomWebApp{ID: "web_radio", Name: "Radio", URL: "http://127.0.0.1:1/"})
	write(t, filepath.Join(f.stateDir, "pads.json"), `{"swap_ab":true}`)
	write(t, filepath.Join(f.stateDir, "remote.json"), `{"pin":"4321"}`)
	write(t, filepath.Join(f.stateDir, "wpa_supplicant.conf"), "psk=\"secreto\"")
	write(t, filepath.Join(f.saves, "nes", "Demo.srm"), "SAVE-A")
	write(t, filepath.Join(tmp, "ra", "states", "Demo.state1"), "STATE-A")
	write(t, filepath.Join(tmp, "ra", "config", "fceumm", "fceumm.opt"), "fceumm_region = \"PAL\"")
	f.cfg = BackupConfig{
		StatePath: sp,
		UndoDir:   filepath.Join(tmp, "undo"),
		Version:   "test",
		Now:       func() time.Time { return time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC) },
		Roots: []BackupRoot{
			{Name: "config", Dir: f.stateDir, Only: []string{"state.json", "pads.json"}},
			{Name: "saves", Dir: f.saves},
			{Name: "states", Dir: filepath.Join(tmp, "ra", "states")},
			{Name: "cores", Dir: filepath.Join(tmp, "ra", "config")},
		},
	}
	return f
}

func TestBackupRestoreRoundTripKeepsContentAndLeavesSecretsOut(t *testing.T) {
	f := newBackupFixture(t)
	res, err := RunBackup(f.cfg, f.usb)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(res.Dir, filepath.Join(f.usb, BackupDirName)) || res.Name != "20261211-100000" {
		t.Fatalf("unexpected folder %+v", res)
	}
	if _, err := os.Stat(res.Dir + ".part"); err == nil {
		t.Fatal("temporary folder left behind")
	}
	m, err := readManifest(res.Dir)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, bf := range m.Files {
		have[bf.Path] = true
		if len(bf.SHA256) != 64 {
			t.Errorf("no checksum for %s", bf.Path)
		}
	}
	for _, want := range []string{"config/state.json", "config/pads.json", "saves/nes/Demo.srm", "states/Demo.state1", "cores/fceumm/fceumm.opt", "info/apps_list.json"} {
		if !have[want] {
			t.Errorf("%s missing from the backup: %v", want, have)
		}
	}
	if have["config/remote.json"] || have["config/wpa_supplicant.conf"] {
		t.Fatalf("the PIN and the Wi-Fi password must stay out: %v", have)
	}

	// A second backup in the same second gets its own folder.
	res2, err := RunBackup(f.cfg, f.usb)
	if err != nil || res2.Dir == res.Dir {
		t.Fatalf("second backup: %+v %v", res2, err)
	}

	// Change things, then restore the first backup.
	write(t, filepath.Join(f.saves, "nes", "Demo.srm"), "SAVE-B-NEWER")
	write(t, filepath.Join(f.stateDir, "pads.json"), `{"swap_ab":false}`)
	if err := os.Remove(filepath.Join(f.stateDir, "state.json")); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanRestore(f.cfg, res.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Replace != 2 || plan.Add != 1 || plan.Same != 2 || len(plan.Examples) != 2 {
		t.Fatalf("plan: %+v", plan)
	}
	rr, err := ApplyRestore(f.cfg, plan)
	if err != nil {
		t.Fatal(err)
	}
	if rr.Restored != 3 || rr.Replaced != 2 || rr.Added != 1 || rr.UndoDir == "" {
		t.Fatalf("result: %+v", rr)
	}
	if read(t, filepath.Join(f.saves, "nes", "Demo.srm")) != "SAVE-A" || read(t, filepath.Join(f.stateDir, "pads.json")) != `{"swap_ab":true}` {
		t.Fatal("files not restored")
	}
	if Load(f.cfg.StatePath).UITheme != "amber" {
		t.Fatal("state.json not restored (or an old cached copy was read)")
	}
	if read(t, filepath.Join(f.stateDir, "remote.json")) != `{"pin":"4321"}` {
		t.Fatal("the PIN file must not change")
	}
	// What was replaced is kept as a backup of its own that lists like any other.
	if got := read(t, filepath.Join(rr.UndoDir, "saves", "nes", "Demo.srm")); got != "SAVE-B-NEWER" {
		t.Fatalf("undo copy has %q", got)
	}
	list := ListBackups([]string{f.usb}, f.cfg.UndoDir)
	kinds := map[string]int{}
	for _, b := range list {
		if !b.Valid {
			t.Errorf("listed as broken: %+v", b)
		}
		kinds[b.Kind]++
	}
	if kinds["usb"] != 2 || kinds["undo"] != 1 {
		t.Fatalf("list: %+v", list)
	}
}

func TestPlanRefusesDamagedBackupBeforeChangingAnything(t *testing.T) {
	f := newBackupFixture(t)
	res, err := RunBackup(f.cfg, f.usb)
	if err != nil {
		t.Fatal(err)
	}
	// Same size, other bytes: only the SHA-256 can see it.
	write(t, filepath.Join(res.Dir, "saves", "nes", "Demo.srm"), "SAVE-X")
	write(t, filepath.Join(f.saves, "nes", "Demo.srm"), "SAVE-LIVE")
	_, err = PlanRestore(f.cfg, res.Dir)
	if ErrCode(err) != "bad_checksum" || !strings.Contains(err.Error(), "Demo.srm") {
		t.Fatalf("want bad_checksum naming the file, got %v", err)
	}
	if read(t, filepath.Join(f.saves, "nes", "Demo.srm")) != "SAVE-LIVE" {
		t.Fatal("the live save must not change")
	}
	// A file that is gone.
	_ = os.Remove(filepath.Join(res.Dir, "states", "Demo.state1"))
	write(t, filepath.Join(res.Dir, "saves", "nes", "Demo.srm"), "SAVE-A")
	if _, err = PlanRestore(f.cfg, res.Dir); ErrCode(err) != "missing_file" {
		t.Fatalf("want missing_file, got %v", err)
	}
}

func TestBackupStopsWhenTheDriveIsTooSmallAndWritesNothing(t *testing.T) {
	f := newBackupFixture(t)
	old := FreeBytes
	defer func() { FreeBytes = old }()
	FreeBytes = func(string) (uint64, error) { return 1 << 20, nil }
	_, err := RunBackup(f.cfg, f.usb)
	se, ok := err.(*StepError)
	if !ok || se.Code != "no_space" || se.Free != 1<<20 || se.Need <= se.Free {
		t.Fatalf("want no_space with numbers, got %#v", err)
	}
	if _, err := os.Stat(filepath.Join(f.usb, BackupDirName)); err == nil {
		t.Fatal("nothing may be written when there is no room")
	}
	// The same check protects the restore.
	FreeBytes = old
	res, err := RunBackup(f.cfg, f.usb)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.saves, "nes", "Demo.srm"), "SAVE-B")
	plan, err := PlanRestore(f.cfg, res.Dir)
	if err != nil {
		t.Fatal(err)
	}
	FreeBytes = func(string) (uint64, error) { return 1 << 20, nil }
	if _, err := ApplyRestore(f.cfg, plan); ErrCode(err) != "no_space" {
		t.Fatalf("want no_space, got %v", err)
	}
	if read(t, filepath.Join(f.saves, "nes", "Demo.srm")) != "SAVE-B" {
		t.Fatal("nothing may change when there is no room")
	}
}

func TestRestorePutsOldFilesBackWhenALaterFileFails(t *testing.T) {
	f := newBackupFixture(t)
	res, err := RunBackup(f.cfg, f.usb)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.saves, "nes", "Demo.srm"), "SAVE-B-NEWER")
	write(t, filepath.Join(f.stateDir, "pads.json"), `{"swap_ab":false}`)
	write(t, filepath.Join(filepath.Dir(f.saves), "states", "Demo.state1"), "STATE-B")
	plan, err := PlanRestore(f.cfg, res.Dir)
	if err != nil {
		t.Fatal(err)
	}
	// The drive corrupts the last file between the check and the copy (same size).
	last := filepath.Join(res.Dir, "states", "Demo.state1")
	write(t, last, "STATE-Z")
	if _, err := ApplyRestore(f.cfg, plan); ErrCode(err) != "bad_checksum" {
		t.Fatalf("want bad_checksum, got %v", err)
	}
	if read(t, filepath.Join(f.saves, "nes", "Demo.srm")) != "SAVE-B-NEWER" || read(t, filepath.Join(f.stateDir, "pads.json")) != `{"swap_ab":false}` {
		t.Fatal("files written before the failure must be put back")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(f.saves), "states", "Demo.state1.aegis_new")); err == nil {
		t.Fatal("temporary file left behind")
	}
}

func TestRestoreWritesOnlyWhereTheDeviceKeepsItsData(t *testing.T) {
	f := newBackupFixture(t)
	res, err := RunBackup(f.cfg, f.usb)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := readManifest(res.Dir)
	add := func(rel, data string) {
		write(t, filepath.Join(res.Dir, filepath.FromSlash(rel)), data)
		m.Files = append(m.Files, BackupFile{Path: rel, Size: int64(len(data)), SHA256: sumOf(data)})
	}
	add("config/remote.json", `{"pin":"0000"}`) // not in the list of config files
	add("other/x.bin", "x")                     // a root this device does not know
	if err := writeManifest(res.Dir, m); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanRestore(f.cfg, res.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Skipped) != 2 {
		t.Fatalf("skipped: %v", plan.Skipped)
	}
	if _, err := ApplyRestore(f.cfg, plan); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(f.stateDir, "remote.json")) != `{"pin":"4321"}` {
		t.Fatal("remote.json (the PIN) was overwritten")
	}
	// A path that climbs out is refused as a whole.
	m.Files = append(m.Files, BackupFile{Path: "saves/../../etc/x", Size: 1, SHA256: sumOf("x")})
	_ = writeManifest(res.Dir, m)
	if _, err := PlanRestore(f.cfg, res.Dir); ErrCode(err) != "bad_backup" {
		t.Fatalf("want bad_backup, got %v", err)
	}
}

func TestPickUSBOnlyAcceptsConnectedDrives(t *testing.T) {
	vols := []string{"/mnt/sdb1", "/media/stick"}
	if p, err := PickUSB(vols, ""); err != nil || p != "/mnt/sdb1" {
		t.Fatalf("%v %v", p, err)
	}
	if _, err := PickUSB(nil, ""); ErrCode(err) != "no_usb" {
		t.Fatalf("%v", err)
	}
	if _, err := PickUSB(vols, "/etc"); ErrCode(err) != "not_allowed" {
		t.Fatalf("%v", err)
	}
	if _, err := PickUSB(vols, "/mnt/sdb1/../../etc"); ErrCode(err) != "not_allowed" {
		t.Fatalf("%v", err)
	}
	if p, err := PickUSB(vols, "/media/stick/sub"); err != nil || p != filepath.Clean("/media/stick/sub") {
		t.Fatalf("%v %v", p, err)
	}
}

func TestUndoCopiesAreKeptOnlyInSmallNumber(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"20261201-000000", "20261202-000000", "20261203-000000", "20261204-000000", "20261205-000000"} {
		write(t, filepath.Join(dir, n, manifestName), `{"format":1,"kind":"aegis_backup","files":[]}`)
	}
	pruneUndo(dir)
	left := listIn(dir, dir, "undo")
	if len(left) != keepUndoCopys {
		t.Fatalf("left %d", len(left))
	}
}
