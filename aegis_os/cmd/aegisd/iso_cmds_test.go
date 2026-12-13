package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aegis/internal/installer"
	"aegis/internal/update"
)

func sha(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// fakeISO builds the tree of a mounted AegisOS ISO (aegis_update + boot + aegis_tce) with the given version.
func fakeISO(t *testing.T, ver string, priv ed25519.PrivateKey, tamper bool) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{"boot/vmlinuz64": "k" + ver, "boot/aegis_initrd.gz": "i" + ver, "optional/core.tcz": "c" + ver, "onboot.lst": "core.tcz\n"}
	disk := map[string]string{"boot/vmlinuz64": "boot/vmlinuz64", "boot/aegis_initrd.gz": "boot/aegis_initrd.gz", "optional/core.tcz": "aegis_tce/optional/core.tcz", "onboot.lst": "aegis_tce/onboot.lst"}
	m := update.Manifest{Version: ver}
	for p, c := range files {
		fp := filepath.Join(root, filepath.FromSlash(disk[p]))
		os.MkdirAll(filepath.Dir(fp), 0o755)
		os.WriteFile(fp, []byte(c), 0o644)
		m.Files = append(m.Files, update.FileEntry{Path: p, SHA256: sha(c), Size: int64(len(c))})
	}
	b, _ := json.Marshal(m)
	os.MkdirAll(filepath.Join(root, "aegis_update"), 0o755)
	os.WriteFile(filepath.Join(root, "aegis_update", "manifest.json"), b, 0o644)
	if priv != nil {
		sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, b))
		os.WriteFile(filepath.Join(root, "aegis_update", "manifest.sig"), []byte(sig), 0o644)
	}
	if tamper {
		os.WriteFile(filepath.Join(root, "boot", "vmlinuz64"), []byte("evil"), 0o644)
	}
	return root
}

// fakeDisk: an installed 0.9.0 (slot A) in two folders, plus user data in the TCE root.
func fakeDisk(t *testing.T) (efi, tce string) {
	d := t.TempDir()
	efi, tce = filepath.Join(d, "efi"), filepath.Join(d, "tce")
	os.MkdirAll(filepath.Join(efi, "boot", "grub"), 0o755)
	os.MkdirAll(filepath.Join(efi, "boot", "A"), 0o755)
	os.MkdirAll(filepath.Join(tce, "tceA"), 0o755)
	update.WriteEnv(filepath.Join(efi, "boot", "grub", "grubenv"), map[string]string{"slot": "A", "tries": "0"})
	si, _ := json.Marshal(update.SlotInfo{Version: "0.9.0"})
	os.WriteFile(filepath.Join(efi, "boot", "A", "slot.info"), si, 0o644)
	os.WriteFile(filepath.Join(efi, "boot", "A", "vmlinuz64"), []byte("k0.9.0"), 0o644)
	for _, p := range []string{"arcade/roms/snes/a.sfc", "arcade/bios/b.bin", "settings.json"} {
		fp := filepath.Join(tce, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(fp), 0o755)
		os.WriteFile(fp, []byte("DATA "+p), 0o644)
	}
	return
}

func tree(t *testing.T, root string, skip ...string) map[string]string {
	out := map[string]string{}
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil || !fi.Mode().IsRegular() {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		for _, s := range skip {
			if strings.HasPrefix(filepath.ToSlash(rel), s) {
				return nil
			}
		}
		b, _ := os.ReadFile(p)
		out[rel] = string(b)
		return nil
	})
	return out
}

func waitIso(t *testing.T) IsoJob {
	t.Helper()
	for i := 0; i < 200; i++ {
		isoSvc.mu.Lock()
		j := isoSvc.job
		isoSvc.mu.Unlock()
		if j.Done {
			return j
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("el trabajo no termino")
	return IsoJob{}
}

func isoRig(t *testing.T, live string, ex *installer.Existing) (efi, tce string, pub ed25519.PublicKey, priv ed25519.PrivateKey) {
	pub, priv, _ = ed25519.GenerateKey(rand.Reader)
	efi, tce = fakeDisk(t)
	oPub, oLive, oDisks, oInst, oEFI, oTCE := netPubKey, isoLiveRoot, isoDisks, isoInstalled, isoEFIDir, isoTCEDir
	oMD, oUM, oRun := isoMountDev, isoUmount, updRun
	t.Cleanup(func() {
		netPubKey, isoLiveRoot, isoDisks, isoInstalled, isoEFIDir, isoTCEDir = oPub, oLive, oDisks, oInst, oEFI, oTCE
		isoMountDev, isoUmount, updRun, isoFreeBytes = oMD, oUM, oRun, nil
	})
	netPubKey = pub
	isoLiveRoot = func() string { return live }
	isoInstalled = func() bool { return false }
	isoEFIDir, isoTCEDir = efi, tce
	isoFreeBytes = func(string) (uint64, error) { return 1 << 40, nil }
	isoMountDev = func(string, string, string) error { return nil }
	isoUmount = func(string) {}
	updRun = func(time.Duration, string, ...string) (string, error) { return "", nil }
	isoDisks = func() []installer.TargetDisk {
		return []installer.TargetDisk{{Device: "/dev/sdx", Model: "FAKE", SizeLabel: "10 GB", Existing: ex}}
	}
	return
}

func TestIsoLiveUpdateKeepsData(t *testing.T) {
	ex := &installer.Existing{EFIDev: "/dev/sdx2", TCEDev: "/dev/sdx3", Layout: "ab", Active: "A", Version: "0.9.0"}
	_, priv0, _ := ed25519.GenerateKey(rand.Reader)
	good := fakeISO(t, "0.10.0", nil, false)
	efi, tce, _, priv := isoRig(t, good, ex)
	// sign the good ISO with the key the rig trusts
	sign := func(root string, key ed25519.PrivateKey) {
		b, _ := os.ReadFile(filepath.Join(root, "aegis_update", "manifest.json"))
		os.WriteFile(filepath.Join(root, "aegis_update", "manifest.sig"), []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, b))), 0o644)
	}
	run := func(root, cmd string, allowUnsigned bool) IsoJob {
		isoLiveRoot = func() string { return root }
		resp := isoCommand(`{"cmd":"` + cmd + `","install_dev":"/dev/sdx","allow_unsigned":` + map[bool]string{true: "true", false: "false"}[allowUnsigned] + `}`)
		if !strings.Contains(string(resp), `"running":true`) && !strings.Contains(string(resp), `"ok":true`) {
			t.Fatalf("no arranco: %s", resp)
		}
		return waitIso(t)
	}

	// scan: 0.10.0 is newer than 0.9.0 (numeric compare) and signed
	sign(good, priv)
	var sc IsoResponse
	json.Unmarshal(isoCommand(`{"cmd":"update_iso_scan"}`), &sc)
	if sc.Scan == nil || len(sc.Scan.Installs) != 1 || !sc.Scan.Installs[0].CanUpdate || sc.Scan.ISOSig != "valid" || sc.Scan.ISOVersion != "0.10.0" {
		t.Fatalf("scan: %+v", sc.Scan)
	}

	// forged signature: nothing written
	bad := fakeISO(t, "0.10.0", priv0, false)
	before := tree(t, filepath.Dir(efi))
	if j := run(bad, "update_iso_apply", true); j.OK || j.Code != "iso_bad_signature" {
		t.Fatalf("firma falsa: %+v", j)
	}
	// unsigned: refused unless allow_unsigned
	uns := fakeISO(t, "0.10.0", nil, false)
	if j := run(uns, "update_iso_apply", false); j.OK || j.Code != "iso_unsigned" {
		t.Fatalf("sin firma: %+v", j)
	}
	// tampered file with a good signature of the manifest: SHA-256 stops it
	tam := fakeISO(t, "0.10.0", nil, true)
	sign(tam, priv)
	if j := run(tam, "update_iso_apply", false); j.OK || j.Code != "iso_file_mismatch" {
		t.Fatalf("archivo cambiado: %+v", j)
	}
	// older ISO
	old := fakeISO(t, "0.8.5", nil, false)
	sign(old, priv)
	if j := run(old, "update_iso_apply", false); j.OK || j.Code != "downgrade" {
		t.Fatalf("version vieja: %+v", j)
	}
	if !sameTree(before, tree(t, filepath.Dir(efi))) {
		t.Fatal("un rechazo escribio en el disco")
	}

	// good: written to B, A and all user data identical, trial=B
	data := tree(t, tce, "tceA/", "tceB/")
	slotA := tree(t, filepath.Join(efi, "boot", "A"))
	if j := run(good, "update_iso_apply", false); !j.OK || j.Target != "B" || !j.NeedsReboot || j.To != "0.10.0" || j.Sig != "valid" {
		t.Fatalf("apply: %+v", j)
	}
	if !sameTree(data, tree(t, tce, "tceA/", "tceB/")) || !sameTree(slotA, tree(t, filepath.Join(efi, "boot", "A"))) {
		t.Fatal("cambiaron los datos o el espacio A")
	}
	if env, _ := update.ReadEnv(filepath.Join(efi, "boot", "grub", "grubenv")); env["trial"] != "B" || env["slot"] != "A" {
		t.Fatalf("grubenv: %v", env)
	}
	// unsigned dev ISO goes in only with the explicit flag
	dev := fakeISO(t, "0.10.1", nil, false)
	if j := run(dev, "update_iso_apply", true); !j.OK || j.Sig != update_unsigned {
		t.Fatalf("iso de desarrollo: %+v", j)
	}
}

const update_unsigned = "unsigned"

func sameTree(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestIsoProbeAndInstalledRules(t *testing.T) {
	d := t.TempDir()
	mk := func(name, label string) string {
		buf := make([]byte, 40000)
		copy(buf[32769:], "CD001")
		copy(buf[32808:], label)
		p := filepath.Join(d, name)
		os.WriteFile(p, buf, 0o644)
		return p
	}
	o := isoPathOK
	isoPathOK = func(p string) bool { return strings.HasSuffix(p, ".iso") }
	defer func() { isoPathOK = o }()
	if p, _ := isoProbe(mk("a.iso", "AEGIS_LIVE")); !p.IsAegisISO {
		t.Fatal("no reconoce la ISO")
	}
	if p, _ := isoProbe(mk("b.iso", "PS1_GAME")); p.IsAegisISO || p.Label != "PS1_GAME" {
		t.Fatal("un juego se tomo por AegisOS")
	}
	short := filepath.Join(d, "c.iso")
	os.WriteFile(short, []byte("x"), 0o644)
	if p, err := isoProbe(short); err != nil || p.IsAegisISO {
		t.Fatal("archivo corto")
	}
	// installed system: a path that is not allowed, and a non-AegisOS ISO, never reach a mount
	oi := isoInstalled
	isoInstalled = func() bool { return true }
	defer func() { isoInstalled = oi }()
	om := isoMount
	isoMount = func(string, string) error { t.Fatal("no debe montar"); return nil }
	defer func() { isoMount = om }()
	for path, code := range map[string]string{"/etc/passwd": "not_allowed", mk("g.iso", "PS2_GAME"): "not_aegis_iso"} {
		isoPathOK = func(p string) bool { return strings.HasSuffix(p, ".iso") }
		err := isoRunJob("apply", path, "", false, func(f func(*IsoJob)) {})
		if c, _ := isoFixCode(err); c != code {
			t.Fatalf("%s: %v", path, err)
		}
	}
}
