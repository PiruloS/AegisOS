package arcade

import (
	"archive/zip"
	"crypto/md5"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestBiosCatalogIsConsistent(t *testing.T) {
	hexRe := regexp.MustCompile(`^[0-9a-f]{32}$`)
	seen := map[string]bool{}
	for _, e := range BiosCatalog {
		low := strings.ToLower(e.File)
		if seen[low] {
			t.Errorf("duplicate catalog entry %s", e.File)
		}
		seen[low] = true
		for _, sum := range e.MD5 {
			if !hexRe.MatchString(sum) {
				t.Errorf("%s: bad md5 %q", e.File, sum)
			}
		}
		for _, sys := range e.Systems {
			if _, ok := GetSystemSpec(sys); !ok {
				t.Errorf("%s: unknown system %q", e.File, sys)
			}
		}
		if !e.Dir && !knownBiosFiles[strings.ToLower(filepath.Base(e.File))] {
			t.Errorf("%s is not classified as BIOS on import", e.File)
		}
	}
}

func md5hex(b []byte) string {
	s := md5.Sum(b)
	return hex.EncodeToString(s[:])
}

func newBiosRepo(t *testing.T) (*Repository, string) {
	t.Helper()
	tmp := t.TempDir()
	return NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores")), tmp
}

func TestInstallBiosWarnsOnWrongChecksumButCopies(t *testing.T) {
	repo, tmp := newBiosRepo(t)
	src := filepath.Join(tmp, "scph5501.bin")
	_ = os.WriteFile(src, []byte("not the real bios"), 0o644)
	res, err := repo.InstallBios(src, "")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Copied || res.Verified != "mismatch" || res.Warning == "" {
		t.Fatalf("expected copied+mismatch warning, got %+v", res)
	}
	if _, serr := os.Stat(filepath.Join(repo.BiosDir(), "scph5501.bin")); serr != nil {
		t.Fatalf("file should be installed anyway: %v", serr)
	}
}

func TestInstallBiosAcceptsKnownChecksum(t *testing.T) {
	repo, tmp := newBiosRepo(t)
	// Temporarily teach the catalog the checksum of our fake file to prove the "ok" path.
	data := []byte("fake lynx boot image")
	orig := BiosCatalog
	defer func() { BiosCatalog = orig }()
	cp := make([]BiosEntry, len(orig))
	copy(cp, orig)
	for i := range cp {
		if cp[i].File == "lynxboot.img" {
			cp[i].MD5 = []string{md5hex(data)}
		}
	}
	BiosCatalog = cp
	src := filepath.Join(tmp, "LYNXBOOT.IMG")
	_ = os.WriteFile(src, data, 0o644)
	res, err := repo.InstallBios(src, "")
	if err != nil || res.Verified != "ok" || res.Warning != "" {
		t.Fatalf("expected verified ok, got %+v err=%v", res, err)
	}
	if res.Dest != "lynxboot.img" {
		t.Fatalf("canonical name expected, got %q", res.Dest)
	}
}

func TestInstallBiosKeepsDreamcastFolderAndReplicatesArcadeZips(t *testing.T) {
	repo, tmp := newBiosRepo(t)
	dc := filepath.Join(tmp, "dc_boot.bin")
	_ = os.WriteFile(dc, []byte("boot"), 0o644)
	if res, err := repo.InstallBios(dc, "dc"); err != nil || res.Dest != "dc/dc_boot.bin" {
		t.Fatalf("dc_boot.bin should go to dc/: %+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(repo.BiosDir(), "dc", "dc_boot.bin")); err != nil {
		t.Fatalf("dc/dc_boot.bin missing: %v", err)
	}
	// An uncatalogued file inside an allowed sub-folder keeps its folder.
	extra := filepath.Join(tmp, "extra.bin")
	_ = os.WriteFile(extra, []byte("x"), 0o644)
	if res, _ := repo.InstallBios(extra, "fbneo"); res.Dest != "fbneo/extra.bin" {
		t.Fatalf("fbneo folder should be kept, got %q", res.Dest)
	}

	pgm := filepath.Join(tmp, "pgm.zip")
	f, _ := os.Create(pgm)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("pgm_p01s.rom")
	_, _ = w.Write([]byte("x"))
	_ = zw.Close()
	_ = f.Close()
	res, err := repo.InstallBios(pgm, "")
	if err != nil || res.Verified == "bad_zip" {
		t.Fatalf("pgm.zip: %+v %v", res, err)
	}
	for _, sub := range []string{"", "fbneo", "mame2003-plus"} {
		if _, serr := os.Stat(filepath.Join(repo.BiosDir(), sub, "pgm.zip")); serr != nil {
			t.Errorf("pgm.zip missing in %q: %v", sub, serr)
		}
	}
}

func TestInstallBiosFlagsBrokenZip(t *testing.T) {
	repo, tmp := newBiosRepo(t)
	src := filepath.Join(tmp, "pgm.zip")
	_ = os.WriteFile(src, []byte("this is not a zip"), 0o644)
	res, err := repo.InstallBios(src, "")
	if err != nil || res.Verified != "bad_zip" || res.Warning == "" {
		t.Fatalf("expected bad_zip warning, got %+v err=%v", res, err)
	}
}

func TestImportBiosTreeKeepsSubfoldersAndFiltersByName(t *testing.T) {
	repo, tmp := newBiosRepo(t)
	src := filepath.Join(tmp, "usb", "bios")
	_ = os.MkdirAll(filepath.Join(src, "dc"), 0o755)
	_ = os.WriteFile(filepath.Join(src, "dc", "dc_boot.bin"), []byte("boot"), 0o644)
	_ = os.WriteFile(filepath.Join(src, "dc", "dc_flash.bin"), []byte("flash"), 0o644)
	_ = os.WriteFile(filepath.Join(src, "bios_CD_U.bin"), []byte("scd"), 0o644)
	_ = os.WriteFile(filepath.Join(src, "notes.txt"), []byte("hi"), 0o644)

	rep := repo.ImportBiosTree(src, false)
	if rep.Copied != 3 || rep.Failed != 0 {
		t.Fatalf("expected 3 copied, got %+v", rep)
	}
	for _, rel := range []string{"dc/dc_boot.bin", "dc/dc_flash.bin", "bios_CD_U.bin"} {
		if _, err := os.Stat(filepath.Join(repo.BiosDir(), filepath.FromSlash(rel))); err != nil {
			t.Errorf("%s missing: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(repo.BiosDir(), "notes.txt")); err == nil {
		t.Errorf("notes.txt must not be installed when all=false")
	}
	rep2 := repo.ImportBiosTree(src, true)
	if _, err := os.Stat(filepath.Join(repo.BiosDir(), "notes.txt")); err != nil || rep2.Failed != 0 {
		t.Errorf("notes.txt should be installed when all=true: %v %+v", err, rep2)
	}
}

func TestIsBiosPresentFindsNaomiInDcFolder(t *testing.T) {
	repo, tmp := newBiosRepo(t)
	src := filepath.Join(tmp, "naomi.zip")
	_ = os.WriteFile(src, []byte("zz"), 0o644)
	if _, err := repo.InstallBios(src, ""); err != nil {
		t.Fatal(err)
	}
	if !repo.IsBiosPresent("naomi.zip", "") {
		t.Fatalf("naomi.zip in dc/ must count as present")
	}
}

func TestBiosGapsReportsOnlySystemsWithGames(t *testing.T) {
	repo, tmp := newBiosRepo(t)
	none := BiosGaps(repo, map[string]int{})
	if len(none) != 0 {
		t.Fatalf("no games, no gaps expected: %+v", none)
	}
	counts := map[string]int{"segacd": 2, "ps1": 1, "lynx": 1, "nes": 5}
	gaps := BiosGaps(repo, counts)
	got := map[string]BiosGap{}
	for _, g := range gaps {
		got[g.System] = g
	}
	if g, ok := got["segacd"]; !ok || g.Level != BiosRequired || len(g.Files) != 3 {
		t.Errorf("segacd gap wrong: %+v", got["segacd"])
	}
	if g, ok := got["ps1"]; !ok || g.Level != BiosRecommended {
		t.Errorf("ps1 should be a recommended gap: %+v", got["ps1"])
	}
	if _, ok := got["lynx"]; !ok {
		t.Errorf("lynx needs lynxboot.img")
	}
	if _, ok := got["nes"]; ok {
		t.Errorf("nes needs no BIOS")
	}
	// Any single region satisfies the Sega CD group.
	src := filepath.Join(tmp, "bios_CD_E.bin")
	_ = os.WriteFile(src, []byte("scd"), 0o644)
	if _, err := repo.InstallBios(src, ""); err != nil {
		t.Fatal(err)
	}
	for _, g := range BiosGaps(repo, counts) {
		if g.System == "segacd" {
			t.Errorf("segacd gap should be closed by one region: %+v", g)
		}
	}
}

func TestSmartImportInstallsBiosIntoDcFolderWithWarnings(t *testing.T) {
	repo, tmp := newBiosRepo(t)
	src := filepath.Join(tmp, "pack", "bios", "dc")
	_ = os.MkdirAll(src, 0o755)
	_ = os.WriteFile(filepath.Join(src, "dc_boot.bin"), []byte("wrong content"), 0o644)
	rep, err := SmartImport(repo, "", filepath.Join(tmp, "pack"), "primary", false)
	if err != nil || rep.Failed != 0 {
		t.Fatalf("import: %v %+v", err, rep)
	}
	if _, serr := os.Stat(filepath.Join(repo.BiosDir(), "dc", "dc_boot.bin")); serr != nil {
		t.Fatalf("dc_boot.bin should land in bios/dc: %v", serr)
	}
	if rep.CopiedBios != 1 || len(rep.BiosWarnings) != 1 {
		t.Fatalf("expected 1 bios and 1 checksum warning, got %+v", rep)
	}
}

func TestResolveCoreIgnoresOverrideThatLeavesCoreDir(t *testing.T) {
	root := t.TempDir()
	coreDir := filepath.Join(root, "cores")
	_ = os.MkdirAll(coreDir, 0o755)
	_ = os.WriteFile(filepath.Join(coreDir, "snes9x_libretro.so"), []byte("core"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "evil_libretro.so"), []byte("evil"), 0o644)
	if got := ResolveCoreForGame(coreDir, "", "snes", "../evil_libretro.so"); got != "snes9x_libretro.so" {
		t.Fatalf("a path override must be ignored, got %q", got)
	}
	_ = os.WriteFile(filepath.Join(coreDir, "mgba_libretro.so"), []byte("core"), 0o644)
	if got := ResolveCoreForGame(coreDir, "", "snes", "mgba_libretro.so"); got != "mgba_libretro.so" {
		t.Fatalf("a plain core name must still work, got %q", got)
	}
}

func TestInstallBiosLowercasesArcadeBiosZipNames(t *testing.T) {
	repo, tmp := newBiosRepo(t)
	src := filepath.Join(tmp, "PGM.ZIP")
	f, _ := os.Create(src)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("pgm_p01s.rom")
	_, _ = w.Write([]byte("x"))
	_ = zw.Close()
	_ = f.Close()
	if _, err := repo.InstallBios(src, ""); err != nil {
		t.Fatal(err)
	}
	// Compare the real directory listing: a plain Stat is case-insensitive on Windows.
	for _, dir := range []string{repo.BiosDir(), filepath.Join(repo.BiosDir(), "fbneo"), filepath.Join(repo.BiosDir(), "mame2003-plus")} {
		ents, err := os.ReadDir(dir)
		var files []string
		for _, e := range ents {
			if !e.IsDir() {
				files = append(files, e.Name())
			}
		}
		if err != nil || len(files) != 1 || files[0] != "pgm.zip" {
			t.Errorf("%s should hold exactly pgm.zip, got %v (err %v)", dir, files, err)
		}
	}
}
