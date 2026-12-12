package apps

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aegis/internal/arcade"
	"aegis/internal/state"
)

func writeBadBundle(t *testing.T, usb string) string {
	t.Helper()
	dir := filepath.Join(usb, "AegisBundle")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// "http://" has no host, so the web app entry fails without touching the network.
	manifest := `{"name":"Roto","apps":[{"name":"Malo","kind":"webapp","url":"http://"}]}`
	if err := os.WriteFile(filepath.Join(dir, "aegis_bundle.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestImportBundleReportsFailedApp(t *testing.T) {
	tmp := t.TempDir()
	repo := arcade.NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	dir := writeBadBundle(t, filepath.Join(tmp, "usb"))
	rep, err := ImportBundle(dir, filepath.Join(tmp, "state.json"), repo, false)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Failed != 1 || rep.AppsAdded != 0 || len(rep.Errors) != 1 || !strings.Contains(rep.Errors[0], "Malo") {
		t.Fatalf("unexpected report: %+v", rep)
	}
}

func TestAutoImportDoesNotMarkFailedBundleAndStopsRetrying(t *testing.T) {
	resetPending()
	tmp := t.TempDir()
	repo := arcade.NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	usb := filepath.Join(tmp, "usb")
	dir := filepath.Join(usb, "AegisBundle")
	_ = os.MkdirAll(filepath.Join(dir, "roms", "nes"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "roms", "nes", "Demo.nes"), []byte("NES"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "aegis_bundle.json"), []byte(`{"name":"Roms"}`), 0o644)
	// A file named "nes" blocks the roms/nes folder, so the ROM copy fails every time.
	_ = os.MkdirAll(repo.RomsDir(), 0o755)
	_ = os.WriteFile(filepath.Join(repo.RomsDir(), "nes"), []byte("x"), 0o644)
	stPath := filepath.Join(tmp, "state.json")

	for i := 0; i < maxAutoImportAttempts+2; i++ {
		if n := AutoImportUSBBundles([]string{usb}, stPath, repo); n != 0 {
			t.Fatalf("failed bundle must not count as imported, got %d", n)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".aegis_imported")); err == nil {
		t.Fatalf("failed bundle must not get the done marker")
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".aegis_import_errors.txt"))
	if err != nil || !strings.Contains(string(raw), "Demo.nes") {
		t.Fatalf("expected errors file naming the ROM, err=%v raw=%q", err, raw)
	}
	if got := readAttempts(filepath.Join(dir, ".aegis_import_attempts")); got != maxAutoImportAttempts {
		t.Fatalf("expected retries capped at %d, got %d", maxAutoImportAttempts, got)
	}
}

func TestRejectPendingClosesBundleAndInstallsNothing(t *testing.T) {
	resetPending()
	tmp := t.TempDir()
	repo := arcade.NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	usb := filepath.Join(tmp, "usb")
	dir := writeBadBundle(t, usb)
	stPath := filepath.Join(tmp, "state.json")
	_ = AutoImportUSBBundles([]string{usb}, stPath, repo)
	pend := ListPending()
	if len(pend) != 1 {
		t.Fatalf("expected 1 pending, got %+v", pend)
	}
	if err := RejectPending(pend[0].ID); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, ".aegis_imported"))
	if !strings.Contains(string(raw), "rejected") {
		t.Fatalf("rejected bundle should be marked, got %q", raw)
	}
	_ = AutoImportUSBBundles([]string{usb}, stPath, repo)
	if len(ListPending()) != 0 {
		t.Fatalf("a rejected bundle must not be asked again")
	}
	if n := len(state.Load(stPath).CustomApps); n != 0 {
		t.Fatalf("nothing should be installed after a rejection, got %d apps", n)
	}
}
func TestImportBundleKeepsBiosSubfoldersAndWarnsOnBadChecksum(t *testing.T) {
	tmp := t.TempDir()
	repo := arcade.NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	dir := filepath.Join(tmp, "usb", "AegisBundle")
	_ = os.MkdirAll(filepath.Join(dir, "bios", "dc"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "bios", "dc", "dc_boot.bin"), []byte("wrong content"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "aegis_bundle.json"), []byte(`{"name":"Bios","bios_dir":"bios"}`), 0o644)

	rep, err := ImportBundle(dir, filepath.Join(tmp, "state.json"), repo, false)
	if err != nil {
		t.Fatal(err)
	}
	if rep.BiosCopied != 1 || rep.Failed != 0 || len(rep.Warnings) != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if _, serr := os.Stat(filepath.Join(repo.BiosDir(), "dc", "dc_boot.bin")); serr != nil {
		t.Fatalf("dc/dc_boot.bin should keep its folder: %v", serr)
	}
}
