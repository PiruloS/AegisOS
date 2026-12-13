package arcade

import (
	"crypto/md5"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func rowFor(rows []BiosRow, sys string) *BiosRow {
	for i := range rows {
		if rows[i].System == sys {
			return &rows[i]
		}
	}
	return nil
}

func TestBiosRowsStates(t *testing.T) {
	repo := &Repository{BaseDir: t.TempDir()}
	counts := map[string]int{"lynx": 3, "ps1": 2, "snes": 5}
	rows := BiosRows(repo, counts)
	if r := rowFor(rows, "lynx"); r == nil || r.State != "missing" {
		t.Fatalf("lynx without firmware must be missing: %+v", r)
	}
	if r := rowFor(rows, "ps1"); r == nil || r.State != "optional" {
		t.Fatalf("ps1 firmware is only recommended: %+v", r)
	}
	if r := rowFor(rows, "neogeo"); r != nil {
		t.Fatalf("neogeo has no games and no firmware: must not appear: %+v", r)
	}

	// Install lynx firmware: the row becomes present.
	if err := os.MkdirAll(repo.BiosDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo.BiosDir(), "lynxboot.img"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	rows = BiosRows(repo, counts)
	if r := rowFor(rows, "lynx"); r == nil || r.State != "present" {
		t.Fatalf("lynx firmware is here: %+v", r)
	}
}

// A firmware file stored under another name (renamed dump), a capitalised arcade zip and a lower case
// Machines folder are all fixed, so the page, the TV badge and the launcher agree.
func TestHealBiosRenamedAndCapitalised(t *testing.T) {
	repo := &Repository{BaseDir: t.TempDir()}
	bd := repo.BiosDir()
	if err := os.MkdirAll(filepath.Join(bd, "machines", "MSX"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bd, "machines", "MSX", "a.rom"), []byte("m"), 0o644); err != nil {
		t.Fatal(err)
	}
	content := []byte("fake lynx firmware for the test")
	sum := md5.Sum(content)
	saved := BiosCatalog
	defer func() { BiosCatalog = saved }()
	BiosCatalog = append(append([]BiosEntry{}, saved...), BiosEntry{File: "testboot.img", Label: "t", Systems: []string{"lynx"}, Level: BiosRequired, MD5: []string{hex.EncodeToString(sum[:])}})
	if err := os.WriteFile(filepath.Join(bd, "Some Odd Name (rev 2).bin"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bd, "PGM.ZIP"), []byte("zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if n := repo.healBios(); n < 3 {
		t.Fatalf("expected at least 3 fixes, got %d", n)
	}
	for _, p := range []string{"testboot.img", "pgm.zip", "fbneo/pgm.zip", "mame2003-plus/pgm.zip", "Machines/MSX/a.rom"} {
		if _, err := os.Stat(filepath.Join(bd, filepath.FromSlash(p))); err != nil {
			t.Errorf("%s missing after heal: %v", p, err)
		}
	}
	if repo.healBios() != 0 {
		t.Fatal("second heal must do nothing")
	}
	if !repo.biosEntryPresent(BiosCatalog[len(BiosCatalog)-1], "") {
		t.Fatal("renamed firmware not seen as present")
	}
}

// The TV badge (MissingRequiredBios) and the page (BiosRows) must give the same verdict.
func TestBiosPageAndBadgeAgree(t *testing.T) {
	repo := &Repository{BaseDir: t.TempDir()}
	counts := map[string]int{"segacd": 1}
	rows := BiosRows(repo, counts)
	r := rowFor(rows, "segacd")
	miss := repo.MissingRequiredBios("segacd", "game.chd")
	if (r.State == "missing") != (len(miss) > 0) {
		t.Fatalf("page=%s badge=%v", r.State, miss)
	}
	_ = os.MkdirAll(repo.BiosDir(), 0o755)
	_ = os.WriteFile(filepath.Join(repo.BiosDir(), "bios_CD_E.bin"), []byte("x"), 0o644)
	r = rowFor(BiosRows(repo, counts), "segacd")
	miss = repo.MissingRequiredBios("segacd", "game.chd")
	if r.State == "missing" || len(miss) > 0 {
		t.Fatalf("any Sega CD region must do: page=%s badge=%v", r.State, miss)
	}
}

// Review 0.9.0 B-4: "machines" is copied to "Machines", the original folder stays.
func TestHealBiosKeepsLowerCaseMachines(t *testing.T) {
	repo := &Repository{BaseDir: t.TempDir()}
	bd := repo.BiosDir()
	if err := os.MkdirAll(filepath.Join(bd, "machines"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bd, "machines", "a.rom"), []byte("m"), 0o644); err != nil {
		t.Fatal(err)
	}
	repo.healBios()
	if _, err := os.Stat(filepath.Join(bd, "machines", "a.rom")); err != nil {
		t.Fatalf("original must stay: %v", err)
	}
	if _, err := os.Stat(filepath.Join(bd, "Machines", "a.rom")); err != nil {
		t.Fatalf("copy missing: %v", err)
	}
}

// Review 0.9.0 M-3: many callers at once, one repair at a time, no broken copy.
func TestHealBiosConcurrentCallers(t *testing.T) {
	repo := &Repository{BaseDir: t.TempDir()}
	bd := repo.BiosDir()
	if err := os.MkdirAll(bd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bd, "PGM.ZIP"), []byte("zipdata"), 0o644); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); repo.healBios() }()
	}
	wg.Wait()
	b, err := os.ReadFile(filepath.Join(bd, "fbneo", "pgm.zip"))
	if err != nil || string(b) != "zipdata" {
		t.Fatalf("copy broken: %v %q", err, b)
	}
}

// R5 B-1: installing a BIOS makes the next healBiosSoon run at once, not 5 s later.
func TestInstallBiosResetsHealSoon(t *testing.T) {
	repo := &Repository{BaseDir: t.TempDir()}
	bd := repo.BiosDir()
	if err := os.MkdirAll(bd, 0o755); err != nil {
		t.Fatal(err)
	}
	repo.healBiosSoon()
	healMu.Lock()
	_, set := healAt[bd]
	healMu.Unlock()
	if !set {
		t.Fatal("healBiosSoon should have stamped the time")
	}
	repo.resetHealSoon()
	healMu.Lock()
	_, set = healAt[bd]
	healMu.Unlock()
	if set {
		t.Fatal("resetHealSoon must clear the stamp")
	}
	src := filepath.Join(t.TempDir(), "lynxboot.img")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	repo.healBiosSoon()
	_, _ = repo.InstallBiosAs(src, "", "")
	healMu.Lock()
	_, set = healAt[bd]
	healMu.Unlock()
	if set {
		t.Fatal("InstallBiosAs must clear the stamp")
	}
}

// Review 0.9.0 M-2: the TV asks once per console; the folder is not repaired again within 5 s.
func TestHealBiosSoonThrottles(t *testing.T) {
	repo := &Repository{BaseDir: t.TempDir()}
	bd := repo.BiosDir()
	if err := os.MkdirAll(bd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bd, "PGM.ZIP"), []byte("z"), 0o644); err != nil {
		t.Fatal(err)
	}
	repo.healBiosSoon() // the first call really checks
	if err := os.WriteFile(filepath.Join(bd, "NEOGEO.ZIP"), []byte("z"), 0o644); err != nil {
		t.Fatal(err)
	}
	if n := repo.healBiosSoon(); n != 0 {
		t.Fatalf("second call inside 5 s must not repair, fixed %d", n)
	}
	healMu.Lock()
	healAt[bd] = time.Now().Add(-time.Minute)
	healMu.Unlock()
	if n := repo.healBiosSoon(); n == 0 {
		t.Fatal("after the wait it must repair again")
	}
}
