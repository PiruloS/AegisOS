package apps

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aegis/internal/arcade"
	"aegis/internal/state"
)

const padGUID = "03000000aaaa0000bbbb000000000000"

func newDevice(t *testing.T) (string, *arcade.Repository) {
	t.Helper()
	tmp := t.TempDir()
	return filepath.Join(tmp, "state.json"), arcade.NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
}

func TestBundleCarriesPadSettingsWithChecksumAndUndoPutsThemBack(t *testing.T) {
	st, repo := sourceDevice(t)
	writeFile(t, padsPathFor(st), `{"swap_ab":true,"pads":{"`+padGUID+`":{"name":"Mi mando","mapping":"a:b0,b:b1,x:b2,y:b3"}},"order":["`+padGUID+`","","",""]}`)
	file := filepath.Join(t.TempDir(), "b.zip")
	if _, _, err := ExportBundleToPath(file, ExportOptions{StatePath: st, Repo: repo, BIOS: true}); err != nil {
		t.Fatal(err)
	}
	man := readManifest(t, file)
	if man.PadsFile != "settings/pads.json" {
		t.Fatalf("pads_file: %q", man.PadsFile)
	}
	found := false
	for _, f := range man.Files {
		if f.Path == "settings/pads.json" && len(f.SHA256) == 64 && f.Size > 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("pads.json is not listed with a SHA-256: %+v", man.Files)
	}

	stB, repoB := newDevice(t)
	writeFile(t, padsPathFor(stB), `{"swap_ab":false}`)
	rep, err := ImportBundle(file, stB, repoB, false)
	if err != nil || rep.Failed != 0 || !rep.PadsSaved {
		t.Fatalf("import: %+v %v", rep, err)
	}
	var got arcade.PadSettings
	raw, _ := os.ReadFile(padsPathFor(stB))
	if err := json.Unmarshal(raw, &got); err != nil || !got.SwapAB || got.Pads[padGUID].Mapping != "a:b0,b:b1,x:b2,y:b3" || got.Order[0] != padGUID {
		t.Fatalf("pads.json after import: %s (%v)", raw, err)
	}
	if err := UndoBundleConfig(stB); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(padsPathFor(stB))
	if !strings.Contains(string(raw), `"swap_ab":false`) {
		t.Fatalf("undo must bring the old pads.json back: %s", raw)
	}
}

func TestBundlePadSettingsDropBadEntriesAndAreNotAppliedWhenAnotherPartFails(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "settings", "pads.json"),
		`{"pads":{"`+padGUID+`":{"mapping":"a:b0,b:b1,x:b2,y:b3"},"nope":{"mapping":"a:b0,b:b1,x:b2,y:b3"},"`+strings.Repeat("c", 32)+`":{"mapping":"a:evil"}}}`)
	writeFile(t, filepath.Join(dir, "aegis_bundle.json"), `{"name":"x","pads_file":"settings/pads.json"}`)
	st, repo := newDevice(t)
	rep, err := ImportBundle(dir, st, repo, false)
	if err != nil || !rep.PadsSaved || len(rep.ConfigIgnored) != 2 {
		t.Fatalf("%+v %v", rep, err)
	}
	var got arcade.PadSettings
	raw, _ := os.ReadFile(padsPathFor(st))
	_ = json.Unmarshal(raw, &got)
	if len(got.Pads) != 1 || got.Pads[padGUID].Mapping == "" {
		t.Fatalf("only the valid entry may stay: %s", raw)
	}

	// A path that climbs out of the bundle is refused.
	writeFile(t, filepath.Join(dir, "aegis_bundle.json"), `{"name":"x","pads_file":"../pads.json"}`)
	st2, repo2 := newDevice(t)
	rep, _ = ImportBundle(dir, st2, repo2, false)
	if rep.PadsSaved {
		t.Fatal("a path outside the bundle must not be read")
	}
	if _, err := os.Stat(padsPathFor(st2)); err == nil {
		t.Fatal("no pads.json may be written")
	}
}

// The bundle of 9 December (E:\AegisBundle): no version, no file list, no checksums. It must keep importing.
func oldFormatBundle(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "AegisBundle")
	writeFile(t, filepath.Join(dir, "aegis_bundle.json"), `{
  "name": "Mi pendrive",
  "apps": [
    {"name": "Radio", "kind": "webapp", "url": "http://127.0.0.1:1/", "color": "#22C55E"},
    {"name": "Herramienta", "kind": "native", "package": "apps/tool.sh"}
  ],
  "config": {"ui_theme": "amber", "ui_scale_pct": 115},
  "bios_dir": "bios",
  "roms_dir": "roms"
}`)
	writeFile(t, filepath.Join(dir, "bios", "dc", "dc_boot.bin"), "boot")
	writeFile(t, filepath.Join(dir, "roms", "nes", "Demo.nes"), "NESDATA")
	writeFile(t, filepath.Join(dir, "apps", "tool.sh"), "#!/bin/sh\necho hi\n")
	return dir
}

func TestOldFormatBundleStillImportsFromFolderAndFromZip(t *testing.T) {
	dir := oldFormatBundle(t)
	check := func(label, src string) {
		st, repo := newDevice(t)
		rep, err := ImportBundle(src, st, repo, false)
		if err != nil || rep.Failed != 0 || rep.AppsAdded != 2 || rep.RomsImported != 1 || rep.BiosCopied != 1 || !rep.ConfigSaved {
			t.Fatalf("%s: %+v %v", label, rep, err)
		}
		cur := state.Load(st)
		if cur.UITheme != "amber" || cur.UIScalePct != 115 || len(cur.CustomApps) != 2 {
			t.Fatalf("%s: settings or apps missing: %+v", label, cur)
		}
		if _, err := os.Stat(filepath.Join(repo.RomsDir(), "nes", "Demo.nes")); err != nil {
			t.Fatalf("%s: ROM missing", label)
		}
		if _, err := os.Stat(filepath.Join(repo.BiosDir(), "dc", "dc_boot.bin")); err != nil {
			t.Fatalf("%s: BIOS missing", label)
		}
	}
	check("folder", dir)
	check("manifest file", filepath.Join(dir, "aegis_bundle.json"))

	// Zipped by hand, with the folder name inside (a common way to carry it).
	zp := filepath.Join(t.TempDir(), "old.zip")
	zf, _ := os.Create(zp)
	zw := zip.NewWriter(zf)
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(filepath.Dir(dir), p)
		w, _ := zw.Create(filepath.ToSlash(rel))
		b, _ := os.ReadFile(p)
		_, _ = w.Write(b)
		return nil
	})
	_ = zw.Close()
	_ = zf.Close()
	check("zip", zp)
}

func TestBundleStopsBeforeCopyingWhenThereIsNoRoom(t *testing.T) {
	dir := oldFormatBundle(t)
	old := state.FreeBytes
	defer func() { state.FreeBytes = old }()
	state.FreeBytes = func(string) (uint64, error) { return 1 << 20, nil }

	st, repo := newDevice(t)
	rep, err := ImportBundle(dir, st, repo, false)
	if state.ErrCode(err) != "no_space" || !rep.ConfigSkipped {
		t.Fatalf("want no_space, got %+v %v", rep, err)
	}
	if _, err := os.Stat(filepath.Join(repo.RomsDir(), "nes", "Demo.nes")); err == nil || len(state.Load(st).CustomApps) != 0 {
		t.Fatal("nothing may be copied when the room is not enough")
	}

	// The zip is refused before it is unpacked (nothing is written to the disk).
	zp := filepath.Join(t.TempDir(), "b.zip")
	zf, _ := os.Create(zp)
	zw := zip.NewWriter(zf)
	w, _ := zw.Create("aegis_bundle.json")
	_, _ = w.Write([]byte(`{"name":"x"}`))
	_ = zw.Close()
	_ = zf.Close()
	st2, repo2 := newDevice(t)
	if _, err := ImportBundle(zp, st2, repo2, false); state.ErrCode(err) != "no_space" {
		t.Fatalf("zip: want no_space, got %v", err)
	}
	ents, _ := os.ReadDir(repo2.BaseDir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".aegis_work_bundle_") {
			t.Fatalf("work folder left behind: %s", e.Name())
		}
	}
}

func TestBundleIsUnpackedOnTheDataDiskAndNeverInTmp(t *testing.T) {
	st, repo := newDevice(t)
	base, err := workBase(repo, st)
	if err != nil || base != repo.BaseDir {
		t.Fatalf("with a repository: %q %v", base, err)
	}
	base, err = workBase(nil, st)
	if err != nil || base != dataDirFor(st) || strings.HasPrefix(filepath.ToSlash(base), "/tmp") && filepath.ToSlash(os.TempDir()) != "/tmp" {
		t.Fatalf("without a repository: %q %v", base, err)
	}
	if base == "" || base == os.TempDir() {
		t.Fatalf("must not fall back to the system temp folder (RAM on Tiny Core): %q", base)
	}
}

func TestNativeAppWithWrongChecksumIsRefused(t *testing.T) {
	dir := oldFormatBundle(t)
	sum := sha256.Sum256([]byte("#!/bin/sh\necho hi\n"))
	good := hex.EncodeToString(sum[:])
	for _, tc := range []struct {
		sha  string
		fail int
	}{{good, 0}, {strings.Repeat("0", 64), 1}} {
		writeFile(t, filepath.Join(dir, "aegis_bundle.json"),
			`{"name":"x","apps":[{"name":"Herramienta","kind":"native","package":"apps/tool.sh","sha256":"`+tc.sha+`"}]}`)
		st, repo := newDevice(t)
		rep, err := ImportBundle(dir, st, repo, false)
		if err != nil || rep.Failed != tc.fail {
			t.Fatalf("sha %s: %+v %v", tc.sha[:4], rep, err)
		}
		if tc.fail == 1 && (!strings.Contains(strings.Join(rep.Errors, " "), "danado") || len(state.Load(st).CustomApps) != 0) {
			t.Fatalf("a wrong checksum must install nothing: %+v", rep)
		}
	}
}
