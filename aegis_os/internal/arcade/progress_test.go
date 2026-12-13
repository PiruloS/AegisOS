package arcade

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeRomTree(t *testing.T, n, size int) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "SNES")
	body := strings.Repeat("x", size)
	for i := 0; i < n; i++ {
		put(t, src, fmt.Sprintf("game%03d.sfc", i), body+fmt.Sprint(i))
	}
	return src
}

func TestImportProgressCountsRealCopy(t *testing.T) {
	src := fakeRomTree(t, 200, 20000)
	repo := testRepo(t)
	rep, err := SmartImport(repo, "", src, "primary", false)
	if err != nil || rep.ImportedRoms != 200 {
		t.Fatalf("import: %v %+v", err, rep)
	}
	p := ImportProgressNow()
	if p.Active || p.Phase != "listo" || p.Kind != "explorer" {
		t.Fatalf("estado final: %+v", p)
	}
	if p.FilesTotal != 200 || p.FilesDone != 200 || p.TotalPartial || p.Percent != 100 {
		t.Fatalf("archivos: %+v", p)
	}
	if p.BytesTotal < 200*20000 || p.BytesDone != p.BytesTotal || p.Errors != 0 || p.StartedAt == 0 {
		t.Fatalf("bytes: %+v", p)
	}
}

func TestImportProgressCountsSkippedAndErrors(t *testing.T) {
	src := fakeRomTree(t, 5, 100)
	put(t, src, "nota.txt", "hola")
	if _, err := SmartImport(testRepo(t), "", src, "primary", false); err != nil {
		t.Fatal(err)
	}
	if p := ImportProgressNow(); p.FilesTotal != 6 || p.FilesDone != 6 {
		t.Fatalf("debe contar tambien lo que no se copia: %+v", p)
	}
}

func TestImportProgressPartialTotalsWhenCountIsSlow(t *testing.T) {
	old := importCountWait
	importCountWait = 0
	defer func() { importCountWait = old }()
	src := fakeRomTree(t, 50, 100)
	if _, err := SmartImport(testRepo(t), "", src, "primary", false); err != nil {
		t.Fatal(err)
	}
	p := ImportProgressNow()
	if p.TotalPartial || p.FilesTotal != 50 || p.FilesDone != 50 {
		t.Fatalf("al final el total debe ser exacto: %+v", p)
	}
}

func TestImportProgressCancel(t *testing.T) {
	src := fakeRomTree(t, 200, 20000)
	progTestHook = func() { time.Sleep(200 * time.Microsecond) }
	defer func() { progTestHook = nil }()
	done := make(chan ImportReport, 1)
	go func() {
		rep, _ := SmartImport(testRepo(t), "", src, "primary", false)
		done <- rep
	}()
	deadline := time.Now().Add(20 * time.Second)
	for ImportProgressNow().FilesDone < 5 || !ImportProgressNow().Active {
		if time.Now().After(deadline) {
			t.Fatal("no avanza")
		}
		time.Sleep(time.Millisecond)
	}
	if !CancelImport() {
		t.Fatal("no habia importacion activa")
	}
	rep := <-done
	p := ImportProgressNow()
	if !rep.Canceled || !p.Canceled || p.Active || p.Phase != "listo" {
		t.Fatalf("cancelar: %+v %+v", rep, p)
	}
	if rep.ImportedRoms >= 200 || rep.Failed != 0 || p.Errors != 0 {
		t.Fatalf("debio parar a medias y sin errores: %+v %+v", rep, p)
	}
	if CancelImport() {
		t.Fatal("ya no hay nada que cancelar")
	}
}

func TestImportRefusesSecondImportAtTheSameTime(t *testing.T) {
	run, err := beginImport("explorer")
	if err != nil {
		t.Fatal(err)
	}
	defer run.end()
	if _, err := SmartImport(testRepo(t), "", fakeRomTree(t, 1, 10), "primary", false); err != ErrImportBusy {
		t.Fatalf("esperaba import_already_running: %v", err)
	}
	if err := StartImportBiosDir(testRepo(t), t.TempDir()); err != ErrImportBusy {
		t.Fatalf("bios: %v", err)
	}
}

func TestETAUsesLastTenSecondsSpeed(t *testing.T) {
	t0 := time.Now()
	w := []progSample{{t0, 0, 0}, {t0.Add(5 * time.Second), 5000, 5}, {t0.Add(10 * time.Second), 10000, 10}}
	if got := etaSeconds(w, 30000, 30, true); got != 30 {
		t.Fatalf("eta bytes = %d, quiero 30", got)
	}
	if got := etaSeconds(w, 0, 20, false); got != 20 {
		t.Fatalf("eta archivos = %d, quiero 20", got)
	}
	if etaSeconds(w[:1], 100, 1, true) != 0 || etaSeconds(w, 0, 0, true) != 0 {
		t.Fatal("sin datos o sin nada que hacer debe dar 0")
	}
	stalled := []progSample{{t0, 5, 1}, {t0.Add(3 * time.Second), 5, 1}}
	if etaSeconds(stalled, 100, 1, true) != 0 {
		t.Fatal("velocidad cero = desconocido")
	}
}

func TestETAAppearsInLiveSnapshot(t *testing.T) {
	oldS := importSampleEvery
	importSampleEvery = 100 * time.Millisecond
	defer func() { importSampleEvery = oldS; progTestHook = nil }()
	progTestHook = func() { time.Sleep(2 * time.Millisecond) }
	src := fakeRomTree(t, 200, 200000)
	done := make(chan struct{})
	go func() { _, _ = SmartImport(testRepo(t), "", src, "primary", false); close(done) }()
	seen := false
	for stop := false; !stop; {
		select {
		case <-done:
			stop = true
		default:
			if p := ImportProgressNow(); p.Active && p.ETASeconds > 0 && p.BytesDone <= p.BytesTotal {
				seen = true
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	if !seen {
		t.Error("nunca se vio un ETA mayor que 0 durante la copia")
	}
}

// A fake BIOS pack: upper case "BIOs" folder, dc/ sub folder, a program file, a file with a bad MD5 and unknown files.
func TestImportBiosDirFakePack(t *testing.T) {
	good := strings.Repeat("G", 512)
	sum := md5.Sum([]byte(good))
	BiosCatalog = append(BiosCatalog, BiosEntry{File: "lynxtest.img", Label: "ok", Systems: []string{"lynx"}, Level: BiosOptional, MD5: []string{hex.EncodeToString(sum[:])}})
	biosByMD5 = nil
	defer func() { BiosCatalog = BiosCatalog[:len(BiosCatalog)-1]; biosByMD5 = nil }()

	pack := filepath.Join(t.TempDir(), "BIOs")
	put(t, pack, "OKBIOS.BIN", good)
	put(t, pack, "badbios.bin", "esto no es la bios")
	put(t, pack, "dc/DC_BOOT.BIN", "boot-dc")
	put(t, pack, "dc/naomi.zip", "zip-falso")
	put(t, pack, "SETUP.EXE", "MZ")
	put(t, pack, "lib/runtime.dll", "MZ")
	put(t, pack, "foto.jpg", "x")
	put(t, pack, "notas/leeme.txt", "x")
	put(t, pack, "a/b/c/d/profundo/scph5501.bin", "demasiado hondo") // 4 levels: not reached
	put(t, pack, "SCPH5502.BIN", "ps1-eu")

	repo := testRepo(t)
	// the user already has a SNES game that needs no firmware and a Lynx game that wants lynxboot.img
	put(t, repo.RomsDir(), "lynx/juego.lnx", "g")

	rep, err := ImportBiosDir(repo, pack)
	if err != nil {
		t.Fatal(err)
	}
	if rep.BadMD5 != 1 || len(rep.BadMD5Files) != 1 || strings.ToLower(rep.BadMD5Files[0]) != "dc_boot.bin" {
		t.Errorf("bad md5: %+v", rep)
	}
	if rep.Ignored != 2 {
		t.Errorf("ignorados (exe+dll) = %d, quiero 2", rep.Ignored)
	}
	if rep.Copied != 3 { // lynxtest.img (by MD5), naomi.zip, scph5502.bin
		t.Errorf("copied = %d: %+v", rep.Copied, rep)
	}
	if rep.SkippedUnknown != 3 { // foto.jpg, leeme.txt, badbios.bin
		t.Errorf("skipped_unknown = %d: %+v", rep.SkippedUnknown, rep)
	}
	for _, rel := range []string{"lynxtest.img", "dc/naomi.zip", "scph5502.bin"} {
		if !exists(repo.BiosDir(), rel) {
			t.Errorf("falta %s en la carpeta de BIOS", rel)
		}
	}
	for _, rel := range []string{"badbios.bin", "dc/dc_boot.bin", "SETUP.EXE", "scph5501.bin", "foto.jpg"} {
		if exists(repo.BiosDir(), rel) {
			t.Errorf("%s no debia copiarse", rel)
		}
	}
	if rep.MissingNeeded == nil {
		t.Error("missing_needed debe ser lista, no null")
	}
	p := ImportProgressNow()
	if p.Active || p.Phase != "listo" || p.Kind != "bios" {
		t.Errorf("progreso: %+v", p)
	}
	if p.FilesTotal != p.FilesDone || p.FilesDone < 4 {
		t.Errorf("contador bios: %+v", p)
	}

	// second run: everything is already there
	rep2, err := ImportBiosDir(repo, pack)
	if err != nil || rep2.Copied != 0 || rep2.AlreadyPresent != 3 {
		t.Errorf("segunda vez: %v %+v", err, rep2)
	}
	if _, err := ImportBiosDir(repo, filepath.Join(pack, "no-existe")); err == nil || err.Error() != "not_a_directory" {
		t.Errorf("carpeta mala: %v", err)
	}
	_ = os.Remove(pack)
}

func TestImportBiosDirByMD5AndMissingReport(t *testing.T) {
	body := strings.Repeat("M", 512)
	sum := md5.Sum([]byte(body))
	BiosCatalog = append(BiosCatalog, BiosEntry{File: "lynxboot.img", Label: "Atari Lynx", Systems: []string{"lynx"}, Level: BiosRequired, MD5: []string{hex.EncodeToString(sum[:])}})
	biosByMD5 = nil
	defer func() { BiosCatalog = BiosCatalog[:len(BiosCatalog)-1]; biosByMD5 = nil }()
	pack := t.TempDir()
	put(t, pack, "Firmware/cosa_rara.img", body) // renamed: found by MD5
	repo := testRepo(t)
	put(t, repo.RomsDir(), "segacd/juego.cue", "c")
	rep, err := ImportBiosDir(repo, pack)
	if err != nil || rep.Copied != 1 || !exists(repo.BiosDir(), "lynxboot.img") {
		t.Fatalf("por MD5: %v %+v", err, rep)
	}
	found := false
	for _, g := range rep.MissingNeeded {
		if g.System == "segacd" {
			found = true
		}
	}
	if !found {
		t.Errorf("debe avisar que falta la BIOS de Sega CD: %+v", rep.MissingNeeded)
	}
}
