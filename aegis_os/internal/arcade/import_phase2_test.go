package arcade

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSafeJoinRejectsEscapes(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "x")
	bad := []string{"../evil", "a/../../evil", "/abs/evil", `..\evil`, "..", "."}
	for _, name := range bad {
		if out, ok := SafeJoin(dst, name); ok {
			t.Errorf("SafeJoin(%q) should be refused, got %q", name, out)
		}
	}
	good := map[string]string{
		"game.nes":     filepath.Join(dst, "game.nes"),
		"sub/game.nes": filepath.Join(dst, "sub", "game.nes"),
		"..hidden.nes": filepath.Join(dst, "..hidden.nes"),
	}
	for name, want := range good {
		if out, ok := SafeJoin(dst, name); !ok || out != want {
			t.Errorf("SafeJoin(%q) = %q,%v want %q", name, out, ok, want)
		}
	}
	// A sibling folder that shares the prefix must not pass the check.
	sibling := dst + "yz"
	if out, ok := SafeJoin(dst, "../xyz/a"); ok {
		t.Errorf("sibling prefix escape allowed: %q (sibling %q)", out, sibling)
	}
}

func makeTextZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, data := range files {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(data))
	}
	_ = zw.Close()
	_ = f.Close()
}

func TestExtractZipLimitedRefusesTooBigAndBombs(t *testing.T) {
	tmp := t.TempDir()
	zp := filepath.Join(tmp, "p.zip")
	makeTextZip(t, zp, map[string]string{"a.bin": strings.Repeat("A", 4096)})

	err := extractZipLimited(zp, filepath.Join(tmp, "out1"), 1024)
	if err == nil || !strings.Contains(err.Error(), "espacio_insuficiente") {
		t.Fatalf("expected espacio_insuficiente, got %v", err)
	}
	if err := extractZipLimited(zp, filepath.Join(tmp, "out2"), 1<<20); err != nil {
		t.Fatalf("extract within budget failed: %v", err)
	}
}

func TestCopyFileReplacesChangedContentWithSameSize(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "a.nes")
	dst := filepath.Join(tmp, "out", "a.nes")
	_ = os.WriteFile(src, []byte("AAA"), 0o644)
	if ok, err := copyFile(src, dst); err != nil || !ok {
		t.Fatalf("first copy: %v %v", ok, err)
	}
	// Same bytes, same date: skipped.
	if ok, err := copyFile(src, dst); err != nil || ok {
		t.Fatalf("identical copy should skip: %v %v", ok, err)
	}
	// Same size, different bytes, newer date: replaced.
	_ = os.WriteFile(src, []byte("BBB"), 0o644)
	later := time.Now().Add(time.Hour)
	_ = os.Chtimes(src, later, later)
	if ok, err := copyFile(src, dst); err != nil || !ok {
		t.Fatalf("changed copy should replace: %v %v", ok, err)
	}
	if raw, _ := os.ReadFile(dst); string(raw) != "BBB" {
		t.Fatalf("dst not updated: %q", raw)
	}
	// Same bytes, only the date differs: skipped, no rewrite.
	later2 := later.Add(time.Hour)
	_ = os.Chtimes(src, later2, later2)
	if ok, err := copyFile(src, dst); err != nil || ok {
		t.Fatalf("same bytes new date should skip: %v %v", ok, err)
	}
}

func TestClassifyFileSniffsInsteadOfGuessing(t *testing.T) {
	tmp := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(tmp, name)
		_ = os.WriteFile(p, data, 0o644)
		return p
	}
	gen := make([]byte, 0x200)
	copy(gen[0x100:], "SEGA MEGA DRIVE ")
	if k, s := ClassifyFile(write("sonic.bin", gen), "misc"); k != "rom" || s != "genesis" {
		t.Errorf("genesis .bin: got %s/%s", k, s)
	}
	if k, s := ClassifyFile(write("mystery.bin", make([]byte, 0x200)), "misc"); k != "rom" || s != "" {
		t.Errorf("unknown .bin should be unclassified, got %s/%s", k, s)
	}
	if k, s := ClassifyFile(write("game.rom", []byte("AB\x00\x00")), "misc"); k != "rom" || s != "msx" {
		t.Errorf("msx .rom: got %s/%s", k, s)
	}
	if k, s := ClassifyFile(write("junk.rom", []byte("zzzz")), "misc"); k != "rom" || s != "" {
		t.Errorf("unknown .rom should be unclassified, got %s/%s", k, s)
	}
	iso := make([]byte, 0x8100)
	copy(iso[0x8008:], "PSP GAME")
	if k, s := ClassifyFile(write("game.iso", iso), "misc"); k != "rom" || s != "psp" {
		t.Errorf("psp iso: got %s/%s", k, s)
	}
	// A track that a .cue sheet points to is not a cartridge.
	_ = os.WriteFile(filepath.Join(tmp, "disc.cue"), []byte("FILE \"Track 01.bin\" BINARY\r\n"), 0o644)
	if k, _ := ClassifyFile(write("Track 01.bin", gen), "misc"); k != "other" {
		t.Errorf("cue track should be skipped as a ROM, got %s", k)
	}
}

func TestSmartImportReportsUnclassifiedAndCopiesCueTracks(t *testing.T) {
	tmp := t.TempDir()
	repo := NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	src := filepath.Join(tmp, "src", "ps1")
	_ = os.MkdirAll(src, 0o755)
	_ = os.WriteFile(filepath.Join(src, "game.cue"), []byte("FILE \"game (Track 1).bin\" BINARY\n"), 0o644)
	_ = os.WriteFile(filepath.Join(src, "game (Track 1).bin"), []byte("TRACK"), 0o644)
	other := filepath.Join(tmp, "src2")
	_ = os.MkdirAll(other, 0o755)
	_ = os.WriteFile(filepath.Join(other, "mystery.bin"), make([]byte, 64), 0o644)

	rep, err := SmartImport(repo, "", src, "primary", false)
	if err != nil || rep.Failed != 0 {
		t.Fatalf("ps1 import: %v %+v", err, rep)
	}
	for _, f := range []string{"game.cue", "game (Track 1).bin"} {
		if _, serr := os.Stat(filepath.Join(repo.RomsDir(), "ps1", f)); serr != nil {
			t.Errorf("%s not copied: %v", f, serr)
		}
	}
	rep2, err := SmartImport(repo, "", other, "primary", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep2.Unclassified) != 1 || rep2.Unclassified[0] != "mystery.bin" || rep2.ImportedRoms != 0 {
		t.Fatalf("expected mystery.bin unclassified, got %+v", rep2)
	}
}

func TestSmartImportUnpacksNextToDestinationNotTmp(t *testing.T) {
	tmp := t.TempDir()
	repo := NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	if err := os.MkdirAll(repo.RomsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err := pickWorkDir(repo.RomsDir(), 1, workDirPrefix)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if filepath.Dir(dir) != repo.BaseDir {
		t.Fatalf("work dir %q should live in %q", dir, repo.BaseDir)
	}
	// Absurd request: must fail with a readable error instead of filling the disk.
	if _, err := pickWorkDir(repo.RomsDir(), 1<<40, workDirPrefix); err == nil || !strings.Contains(err.Error(), "espacio_insuficiente") {
		t.Fatalf("expected espacio_insuficiente, got %v", err)
	}
}

func TestDefaultUSBVolumesSkipsSystemDisk(t *testing.T) {
	tmp := t.TempDir()
	sys := filepath.Join(tmp, "mmcblk0p1")
	sd := filepath.Join(tmp, "mmcblk1p1")
	for _, d := range []string{filepath.Join(sys, "tce"), filepath.Join(sd, "roms")} {
		_ = os.MkdirAll(d, 0o755)
	}
	oldPat, oldSys := usbVolumePatterns, systemOnlyPatterns
	defer func() { usbVolumePatterns, systemOnlyPatterns = oldPat, oldSys }()
	pat := filepath.Join(tmp, "mmcblk*")
	usbVolumePatterns = []string{pat}
	systemOnlyPatterns = map[string]bool{pat: true}
	vols := DefaultUSBVolumes()
	if len(vols) != 1 || vols[0] != sd {
		t.Fatalf("expected only the SD card %q, got %v", sd, vols)
	}
}
