package arcade

import (
	"archive/zip"
	"compress/gzip"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"aegis/internal/state"
)

func writeTestZip(t *testing.T, zipPath string, files map[string]string) {
	t.Helper()
	_ = os.MkdirAll(filepath.Dir(zipPath), 0o755)
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSmartImportMultiDiskAndClassification(t *testing.T) {
	tmp := t.TempDir()
	primaryBase := filepath.Join(tmp, "primary_arcade")
	usbDir := filepath.Join(tmp, "usb_roms")
	disk2Mount := filepath.Join(tmp, "disk2_nvme")
	statePath := filepath.Join(tmp, "state.json")

	_ = os.MkdirAll(disk2Mount, 0o755)
	_ = os.MkdirAll(usbDir, 0o755)

	// 1. Loose SNES ROM + BIOS neogeo.zip + intact NeoGeo romset + multi-ROM console pack ZIP
	_ = os.WriteFile(filepath.Join(usbDir, "Chrono Trigger (USA).sfc"), []byte("SFCDATA"), 0o644)
	writeTestZip(t, filepath.Join(usbDir, "neogeo.zip"), map[string]string{
		"sp-s2.sp1": "BIOS1",
		"000-lo.lo": "BIOS2",
	})
	writeTestZip(t, filepath.Join(usbDir, "mslug.zip"), map[string]string{
		"201-c1.c1": "SPRITE",
		"201-p1.p1": "PROG",
		"000-lo.lo": "LO",
	})
	writeTestZip(t, filepath.Join(usbDir, "console_pack.zip"), map[string]string{
		"nes/Mario.nes":    "NESDATA",
		"gba/Metroid.gba":  "GBADATA",
		"readme.txt":       "ignore",
	})

	repo := NewRepository(primaryBase, filepath.Join(tmp, "cores"))
	repo.ExtraRoots = func() []string { return state.Load(statePath).ExtraArcadeDirs }

	entries, err := BrowsePath(usbDir)
	if err != nil || len(entries) != 4 {
		t.Fatalf("expected 4 explorer entries, got %+v err=%v", entries, err)
	}

	// Import into secondary disk2Mount (simulating choosing internal NVMe #2)
	rep, err := SmartImport(repo, statePath, usbDir, disk2Mount, false)
	if err != nil {
		t.Fatalf("SmartImport failed: %v", err)
	}
	if rep.ImportedRoms != 4 || rep.ExtractedPacks != 1 || rep.CopiedBios != 1 {
		t.Fatalf("unexpected import report: %+v", rep)
	}
	if !repo.IsBiosPresent("neogeo.zip", "") {
		t.Fatalf("expected neogeo.zip copied to primary bios dir")
	}

	// Intact NeoGeo mslug.zip must remain a ZIP inside disk2/AegisArcade/roms/neogeo/mslug.zip
	if _, err := os.Stat(filepath.Join(disk2Mount, "AegisArcade", "roms", "neogeo", "mslug.zip")); err != nil {
		t.Fatalf("expected intact mslug.zip on secondary disk: %v", err)
	}
	// Extracted console pack entries routed by extension
	if _, err := os.Stat(filepath.Join(disk2Mount, "AegisArcade", "roms", "nes", "Mario.nes")); err != nil {
		t.Fatalf("expected extracted Mario.nes in nes/: %v", err)
	}
	if _, err := os.Stat(filepath.Join(disk2Mount, "AegisArcade", "roms", "gba", "Metroid.gba")); err != nil {
		t.Fatalf("expected extracted Metroid.gba in gba/: %v", err)
	}

	// Verify state.ExtraArcadeDirs updated and Repository.ScanGames picks up all 4 games automatically!
	st := state.Load(statePath)
	if len(st.ExtraArcadeDirs) != 1 {
		t.Fatalf("expected 1 extra_arcade_dir, got %+v", st.ExtraArcadeDirs)
	}
	games := repo.ScanGames()
	if len(games) != 4 {
		t.Fatalf("expected 4 scanned games across primary+disk2, got %d: %+v", len(games), games)
	}
}

func TestClassifyAndParseDiskImages(t *testing.T) {
	tmp := t.TempDir()

	// 1. MBR disk image with 2 partitions (FAT32 boot + Linux ext4 data)
	mbrImg := filepath.Join(tmp, "retro_mbr.img")
	buf := make([]byte, 4096)
	buf[510] = 0x55
	buf[511] = 0xAA
	// Part 1: type 0x0C (FAT32), start LBA 2048, 131072 sectors
	p1 := buf[446:462]
	p1[4] = 0x0C
	binary.LittleEndian.PutUint32(p1[8:12], 2048)
	binary.LittleEndian.PutUint32(p1[12:16], 131072)
	// Part 2: type 0x83 (Linux ext4), start LBA 133120, 4096000 sectors
	p2 := buf[462:478]
	p2[4] = 0x83
	binary.LittleEndian.PutUint32(p2[8:12], 133120)
	binary.LittleEndian.PutUint32(p2[12:16], 4096000)
	if err := os.WriteFile(mbrImg, buf, 0o644); err != nil {
		t.Fatal(err)
	}

	kind, sys := ClassifyFile(mbrImg, "usb")
	if kind != "archive" || sys != "img" {
		t.Fatalf("expected MBR .img classified as archive/img, got %s/%s", kind, sys)
	}
	parts, err := parseDiskImagePartitions(mbrImg)
	if err != nil || len(parts) != 2 {
		t.Fatalf("expected 2 MBR partitions, got %+v err=%v", parts, err)
	}
	if parts[0].OffsetBytes != 2048*512 || parts[0].TypeHint != "vfat" {
		t.Fatalf("unexpected part 0: %+v", parts[0])
	}
	if parts[1].OffsetBytes != 133120*512 || parts[1].TypeHint != "ext4" {
		t.Fatalf("unexpected part 1: %+v", parts[1])
	}

	// 2. GPT disk image
	gptImg := filepath.Join(tmp, "retro_gpt.img")
	gbuf := make([]byte, 4096)
	gbuf[510] = 0x55
	gbuf[511] = 0xAA
	gbuf[446+4] = 0xEE // protective MBR
	copy(gbuf[512:520], []byte("EFI PART"))
	binary.LittleEndian.PutUint64(gbuf[512+72:512+80], 2)  // partLBA = 2 (offset 1024)
	binary.LittleEndian.PutUint32(gbuf[512+80:512+84], 4)  // numEntries
	binary.LittleEndian.PutUint32(gbuf[512+84:512+88], 128)
	// Entry 0 at 1024
	gbuf[1024] = 0xAF // non-zero TypeGUID
	binary.LittleEndian.PutUint64(gbuf[1024+32:1024+40], 4096)
	binary.LittleEndian.PutUint64(gbuf[1024+40:1024+48], 8191)
	if err := os.WriteFile(gptImg, gbuf, 0o644); err != nil {
		t.Fatal(err)
	}
	gparts, err := parseDiskImagePartitions(gptImg)
	if err != nil || len(gparts) != 1 || gparts[0].OffsetBytes != 4096*512 {
		t.Fatalf("expected 1 GPT partition at LBA 4096, got %+v err=%v", gparts, err)
	}

	// 3. CloneCD .img paired with .ccd inside ps1 folder should stay ROM/ps1
	ccdImg := filepath.Join(tmp, "Castlevania.img")
	_ = os.WriteFile(ccdImg, []byte("RAWCDDATA"), 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "Castlevania.ccd"), []byte("[CloneCD]"), 0o644)
	ckind, csys := ClassifyFile(ccdImg, "ps1")
	if ckind != "rom" || csys != "ps1" {
		t.Fatalf("expected CloneCD .img in ps1/ to remain rom/ps1, got %s/%s", ckind, csys)
	}

	// 4. .img.gz classification + decompression
	gzImg := filepath.Join(tmp, "32GB_RetroGameBox.img.gz")
	f, err := os.Create(gzImg)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	_, _ = gw.Write(buf)
	_ = gw.Close()
	_ = f.Close()

	gkind, gsys := ClassifyFile(gzImg, "usb")
	if gkind != "archive" || gsys != "img" {
		t.Fatalf("expected .img.gz classified as archive/img, got %s/%s", gkind, gsys)
	}
	decPath, cleanup, err := decompressGzipToTemp(gzImg, filepath.Join(tmp, "roms"))
	if err != nil {
		t.Fatalf("decompressGzipToTemp failed: %v", err)
	}
	defer cleanup()
	dparts, err := parseDiskImagePartitions(decPath)
	if err != nil || len(dparts) != 2 {
		t.Fatalf("expected 2 partitions from decompressed .img.gz, got %+v err=%v", dparts, err)
	}

	// 5. collectImageRomRoots prioritizes RetroPie/roms over rootfs
	mntMock := filepath.Join(tmp, "mnt_mock")
	_ = os.MkdirAll(filepath.Join(mntMock, "home", "pi", "RetroPie", "roms", "snes"), 0o755)
	_ = os.MkdirAll(filepath.Join(mntMock, "usr", "bin"), 0o755)
	roots := collectImageRomRoots(mntMock)
	if len(roots) != 1 || filepath.Base(roots[0]) != "roms" {
		t.Fatalf("expected RetroPie/roms prioritized, got %+v", roots)
	}
}

func TestSmartImportNestedSubfoldersWithZips(t *testing.T) {
	tmp := t.TempDir()
	primaryBase := filepath.Join(tmp, "primary_arcade")
	romsRoot := filepath.Join(tmp, "ROMS")
	statePath := filepath.Join(tmp, "state.json")

	// User's exact layout: ROMS/<system>/<game>.zip
	writeTestZip(t, filepath.Join(romsRoot, "neogeo", "ms3.zip"), map[string]string{"256-c1.c1": "C1"})
	writeTestZip(t, filepath.Join(romsRoot, "MAME", "mk.zip"), map[string]string{"mk_u2.bin": "U2"})
	writeTestZip(t, filepath.Join(romsRoot, "CPS1", "dino.zip"), map[string]string{"cde_01.bin": "CDE"})
	writeTestZip(t, filepath.Join(romsRoot, "atari2600", "pitfall.zip"), map[string]string{"pitfall.a26": "A26"})
	writeTestZip(t, filepath.Join(romsRoot, "N64", "mario64.zip"), map[string]string{"mario64.z64": "Z64"})
	writeTestZip(t, filepath.Join(romsRoot, "psx", "crash.zip"), map[string]string{
		"Crash.cue": "FILE \"Crash.bin\" BINARY\n  TRACK 01 MODE2/2352\n",
		"Crash.bin": "BIN",
	})

	repo := NewRepository(primaryBase, filepath.Join(tmp, "cores"))
	rep, err := SmartImport(repo, statePath, romsRoot, "primary", false)
	if err != nil {
		t.Fatalf("SmartImport failed: %v", err)
	}
	if rep.ImportedRoms < 6 {
		t.Fatalf("expected at least 6 imported ROM files across nested subfolders, got %+v", rep)
	}
	for _, rel := range []string{
		"neogeo/ms3.zip",
		"arcade/mk.zip",
		"arcade/dino.zip",
		"atari2600/pitfall.a26",
		"n64/mario64.z64",
		"ps1/Crash.cue",
	} {
		if _, err := os.Stat(filepath.Join(repo.RomsDir(), filepath.FromSlash(rel))); err != nil {
			t.Fatalf("expected imported file %s: %v (report=%+v)", rel, err, rep)
		}
	}
}

func TestSmartImportPSXM3UMultiDisc(t *testing.T) {
	tmp := t.TempDir()
	primaryBase := filepath.Join(tmp, "aegis_data")
	statePath := filepath.Join(tmp, "state.json")
	srcPSX := filepath.Join(tmp, "ROMS", "PSX")
	if err := os.MkdirAll(srcPSX, 0o755); err != nil {
		t.Fatal(err)
	}
	m3u := "Final Fantasy VII (PT-BR) (Disco 1).CD1\nFinal Fantasy VII (PT-BR) (Disco 2).CD2\n"
	if err := os.WriteFile(filepath.Join(srcPSX, "Final Fantasy VII (PT-BR).m3u"), []byte(m3u), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcPSX, "Final Fantasy VII (PT-BR) (Disco 1).CD1"), []byte("CD1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcPSX, "Final Fantasy VII (PT-BR) (Disco 2).CD2"), []byte("CD2"), 0o644); err != nil {
		t.Fatal(err)
	}

	repo := NewRepository(primaryBase, filepath.Join(tmp, "cores"))
	rep, err := SmartImport(repo, statePath, srcPSX, "primary", false)
	if err != nil {
		t.Fatalf("SmartImport failed: %v", err)
	}
	if rep.ImportedRoms != 1 {
		t.Fatalf("expected 1 playlist entry imported, got %+v", rep)
	}
	for _, name := range []string{
		"Final Fantasy VII (PT-BR).m3u",
		"Final Fantasy VII (PT-BR) (Disco 1).CD1",
		"Final Fantasy VII (PT-BR) (Disco 2).CD2",
	} {
		if _, err := os.Stat(filepath.Join(repo.RomsDir(), "ps1", name)); err != nil {
			t.Fatalf("expected %s to be copied to ps1 dir: %v", name, err)
		}
	}
	games := repo.ScanGames()
	if len(games) != 1 || games[0].SystemKey != "ps1" || games[0].FileName != "Final Fantasy VII (PT-BR).m3u" {
		t.Fatalf("expected 1 scanned ps1 m3u game, got %+v", games)
	}
}
