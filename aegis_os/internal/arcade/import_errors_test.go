package arcade

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCopyFileReportsError(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "a.nes")
	if err := os.WriteFile(src, []byte("NES"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A regular file where the destination folder should be makes MkdirAll fail on every OS.
	blocker := filepath.Join(tmp, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	copied, err := copyFile(src, filepath.Join(blocker, "a.nes"))
	if err == nil || copied {
		t.Fatalf("expected a copy error, got copied=%v err=%v", copied, err)
	}
	// Same size destination is skipped without error.
	dst := filepath.Join(tmp, "b.nes")
	if copied, err := copyFile(src, dst); err != nil || !copied {
		t.Fatalf("first copy: copied=%v err=%v", copied, err)
	}
	if copied, err := copyFile(src, dst); err != nil || copied {
		t.Fatalf("second copy should skip: copied=%v err=%v", copied, err)
	}
}

func TestSmartImportReportsFailedCopies(t *testing.T) {
	tmp := t.TempDir()
	repo := NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	if err := os.MkdirAll(repo.RomsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	// A file named "nes" blocks the roms/nes folder.
	if err := os.WriteFile(filepath.Join(repo.RomsDir(), "nes"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(tmp, "src", "nes")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "Demo.nes"), []byte("NES"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := SmartImport(repo, "", src, "primary", false)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Failed != 1 || rep.ImportedRoms != 0 || rep.Skipped != 0 {
		t.Fatalf("expected 1 failed and 0 imported/skipped, got %+v", rep)
	}
	if len(rep.Errors) != 1 || !strings.Contains(rep.Errors[0], "Demo.nes") {
		t.Fatalf("expected error naming Demo.nes, got %+v", rep.Errors)
	}
}

func TestImportFromUSBReportCountsFailures(t *testing.T) {
	tmp := t.TempDir()
	repo := NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	vol := filepath.Join(tmp, "usb")
	if err := os.MkdirAll(filepath.Join(vol, "roms", "nes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vol, "roms", "nes", "Demo.nes"), []byte("NES"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repo.RomsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo.RomsDir(), "nes"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := ImportFromUSBReport(repo, []string{vol})
	if rep.Copied != 0 || rep.Failed != 1 || len(rep.Errors) != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
}

func TestExtractZipArchiveReportsFailedEntries(t *testing.T) {
	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "pack.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, name := range []string{"ok.nes", "sub/blocked.nes"} {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte("NES"))
	}
	_ = zw.Close()
	_ = f.Close()

	dst := filepath.Join(tmp, "out")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	// A file named "sub" makes the folder for sub/blocked.nes impossible.
	if err := os.WriteFile(filepath.Join(dst, "sub"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	err = extractZipArchive(zipPath, dst)
	if err == nil || !strings.Contains(err.Error(), "1 de 2") {
		t.Fatalf("expected partial extraction error, got %v", err)
	}
	if _, serr := os.Stat(filepath.Join(dst, "ok.nes")); serr != nil {
		t.Fatalf("good entry should still be extracted: %v", serr)
	}
}
