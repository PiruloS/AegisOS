package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aegis/internal/update"
)

// A disk with AEGIS_EFI + AEGIS_TCE is found, and StartInstall refuses to erase it without the phrase.
func TestExistingInstallIsNotErased(t *testing.T) {
	dir := t.TempDir()
	disk := filepath.Join(dir, "sdx")
	for _, p := range []string{"sdx1", "sdx2", "sdx3"} {
		os.WriteFile(filepath.Join(dir, p), nil, 0o644)
	}
	oldL, oldI := partLabel, inspectEFI
	defer func() { partLabel, inspectEFI = oldL, oldI }()
	partLabel = func(dev string) string {
		return map[string]string{"sdx2": "AEGIS_EFI", "sdx3": "AEGIS_TCE"}[filepath.Base(dev)]
	}
	inspectEFI = func(string) update.Inspection {
		return update.Inspection{Layout: "ab", Active: "A", Version: "0.9.0"}
	}
	ex := DetectExisting(disk)
	if ex == nil || ex.Version != "0.9.0" || ex.Layout != "ab" || filepath.Base(ex.TCEDev) != "sdx3" {
		t.Fatalf("detect: %+v", ex)
	}
	partLabel = func(string) string { return "" }
	if DetectExisting(disk) != nil {
		t.Fatal("disco vacio detectado como instalado")
	}

	// StartInstall on an eligible fake disk that has AegisOS: refused without the phrase.
	sys := filepath.Join(dir, "sys")
	os.MkdirAll(filepath.Join(sys, "sdx"), 0o755)
	os.WriteFile(filepath.Join(sys, "sdx", "size"), []byte("2097152\n"), 0o644)
	od := detectExisting
	defer func() { detectExisting = od }()
	detectExisting = func(string) *Existing { return &Existing{Version: "0.9.0", Layout: "ab"} }
	s := &Service{SysBlockRoot: sys, BootDisk: "/dev/sdb", LiveRoot: dir}
	if _, err := s.StartInstallConfirmed("/dev/sdx", true, "si"); err == nil || !strings.Contains(err.Error(), "instalacion_existente") {
		t.Fatalf("debia negarse: %v", err)
	}
	if _, err := s.StartInstall("/dev/sdx", true); err == nil || !strings.Contains(err.Error(), "instalacion_existente") {
		t.Fatalf("StartInstall sin frase debia negarse: %v", err)
	}
	// With the phrase it passes the guard (and stops later at the missing live source: nothing is written).
	if _, err := s.StartInstallConfirmed("/dev/sdx", true, WipeConfirmPhrase); err != nil && strings.Contains(err.Error(), "instalacion_existente") {
		t.Fatalf("con frase no debia negarse por existente: %v", err)
	}
}
