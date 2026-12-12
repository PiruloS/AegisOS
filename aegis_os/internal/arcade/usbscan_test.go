package arcade

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, root, rel, body string) string {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func exists(root, rel string) bool {
	_, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
	return err == nil
}

func testRepo(t *testing.T) *Repository {
	t.Helper()
	return NewRepository(filepath.Join(t.TempDir(), "arcade"), "")
}

// A pack with an odd name in another language, upper case names, console aliases and a pack tree that must not
// become games.
func TestSmartUSBScanFindsFirmwareAndGamesAnywhere(t *testing.T) {
	// A renamed firmware file is found by its MD5 (a test entry stands for lynxboot.img).
	body := strings.Repeat("L", 512)
	sum := md5.Sum([]byte(body))
	BiosCatalog = append(BiosCatalog, BiosEntry{File: "lynxtest.img", Label: "test", Systems: []string{"lynx"}, Level: BiosOptional, MD5: []string{hex.EncodeToString(sum[:])}})
	biosByMD5 = nil
	defer func() { BiosCatalog = BiosCatalog[:len(BiosCatalog)-1]; biosByMD5 = nil }()

	vol := t.TempDir()
	put(t, vol, "Importar/Paquete_Firmware_NUEVO/NEOGEO.ZIP", "neo")
	put(t, vol, "Importar/Paquete_Firmware_NUEVO/DC/DC_BOOT.BIN", "dc")
	put(t, vol, "Importar/Paquete_Firmware_NUEVO/Atari_LYNX_boot.img", body)
	put(t, vol, "copias/SCPH5501.BIN", "ps")
	put(t, vol, "Juegos/MegaDrive/sonic.md", "g")
	put(t, vol, "Juegos/Sega Genesis/otro.bin", "g")
	put(t, vol, "ROMs/PS1/game.cue", "c")
	put(t, vol, "roms/PSX/game.bin", "b")
	put(t, vol, "ROMs/neogeo/neogeo.zip", "neo2") // firmware, never a game
	put(t, vol, "ROMs/neogeo/mslug.zip", "g")
	put(t, vol, "suelto/mario.nes", "g") // clear extension, no console folder
	put(t, vol, "suelto/dato.bin", "?")  // ambiguous: not a game
	put(t, vol, "ROMs/snes/lista.txt", "x")
	put(t, vol, "Machines/MSX/a.rom", "m")
	// A BIOS pack tree: nothing here is a game.
	put(t, vol, "pack/Databases/a.dat", "d")
	put(t, vol, "pack/saves/a.srm", "s")
	put(t, vol, "pack/dc/naomi.zip", "n")
	put(t, vol, "pack/fbneo/pgm.zip", "p")
	put(t, vol, "pack/fbneo/extra.zip", "e")
	put(t, vol, "pack/mame/bios/other.zip", "o")
	put(t, vol, "pack/mame/game.sfc", "g")
	put(t, vol, "System Volume Information/neogeo.zip", "no")
	put(t, vol, "DISTROS/mario.nes", "no")
	put(t, vol, ".oculta/mario2.nes", "no")

	l := ListUSB(vol)
	has := func(dest, from string) bool {
		for _, b := range l.Bios {
			if strings.HasPrefix(b, dest+" <- ") && strings.Contains(b, from) {
				return true
			}
		}
		return false
	}
	for _, c := range [][2]string{{"neogeo.zip", "Paquete_Firmware_NUEVO"}, {"dc/dc_boot.bin", "DC"}, {"lynxtest.img", "Atari_LYNX_boot.img"},
		{"scph5501.bin", "copias"}, {"dc/naomi.zip", "pack"}} {
		if !has(c[0], c[1]) {
			t.Errorf("falta %s desde %s en %v", c[0], c[1], l.Bios)
		}
	}
	if !has("fbneo/pgm.zip", "pack") {
		t.Errorf("pgm.zip del pack no encontrado: %v", l.Bios)
	}
	if l.Machines == "" {
		t.Errorf("Machines no encontrada")
	}
	want := map[string]int{"genesis": 2, "ps1": 2, "neogeo": 1, "nes": 1}
	for k, n := range want {
		if l.Roms[k] != n {
			t.Errorf("roms[%s]=%d quiero %d (%v)", k, l.Roms[k], n, l.Roms)
		}
	}
	total := 0
	for _, n := range l.Roms {
		total += n
	}
	if total != 6 {
		t.Errorf("total de juegos %d, quiero 6: %v", total, l.Roms)
	}
	for _, b := range l.Bios {
		if strings.Contains(b, "System Volume") || strings.Contains(b, "DISTROS") {
			t.Errorf("entro una carpeta que se salta: %s", b)
		}
	}

	// The real import installs them and reports counts and places.
	repo := testRepo(t)
	rep := ImportFromUSBReport(repo, []string{vol})
	if rep.Failed != 0 {
		t.Fatalf("fallos: %v", rep.Errors)
	}
	if rep.BiosFound < 6 || rep.RomsFound != 6 || rep.Summary == "" || len(rep.Where) == 0 {
		t.Errorf("informe pobre: %+v", rep)
	}
	for _, f := range []string{"bios/neogeo.zip", "bios/dc/dc_boot.bin", "bios/lynxtest.img", "bios/scph5501.bin", "bios/dc/naomi.zip",
		"bios/fbneo/pgm.zip", "bios/Machines/MSX/a.rom", "roms/genesis/sonic.md", "roms/ps1/game.cue", "roms/ps1/game.bin", "roms/nes/mario.nes"} {
		if !exists(repo.BaseDir, f) {
			t.Errorf("no se instalo %s", f)
		}
	}
	for _, f := range []string{"roms/neogeo/neogeo.zip", "roms/arcade/pgm.zip", "roms/snes/lista.txt", "roms/snes/game.sfc"} {
		if exists(repo.BaseDir, f) {
			t.Errorf("no debia instalarse %s", f)
		}
	}
	// The renamed file was stored under its catalog name with the same bytes.
	got, _ := os.ReadFile(filepath.Join(repo.BiosDir(), "lynxtest.img"))
	if !bytes.Equal(got, []byte(body)) {
		t.Errorf("contenido distinto")
	}
	// Second run copies nothing new.
	if r2 := ImportFromUSBReport(repo, []string{vol}); r2.Copied != 0 {
		t.Errorf("segunda pasada copio %d", r2.Copied)
	}
}

// Of two copies, the one whose MD5 matches the catalog wins.
func TestSmartUSBScanPrefersValidMD5(t *testing.T) {
	vol := t.TempDir()
	put(t, vol, "a/disksys.rom", "mala")
	put(t, vol, "b/disksys.rom", "otra mala")
	p := planVolume(vol, true)
	if len(p.Bios) != 1 {
		t.Fatalf("copias duplicadas: %+v", p.Bios)
	}
}

// SmartImport (explorer) must not push a BIOS pack's files in as games.
func TestSmartImportSkipsBiosPack(t *testing.T) {
	src := t.TempDir()
	put(t, src, "Databases/a.dat", "d")
	put(t, src, "saves/a.sfc", "s")
	put(t, src, "dc/dc_boot.bin", "dc")
	put(t, src, "fbneo/neogeo.zip", "neo")
	put(t, src, "fbneo/otro.zip", "z")
	put(t, src, "mame/foo.nes", "g")
	repo := testRepo(t)
	rep, err := SmartImport(repo, "", src, t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	if rep.ImportedRoms != 0 {
		t.Errorf("el pack creo %d juegos", rep.ImportedRoms)
	}
	if !exists(repo.BaseDir, "bios/neogeo.zip") || !exists(repo.BaseDir, "bios/dc/dc_boot.bin") {
		t.Errorf("faltan las BIOS del pack")
	}
}
