package update

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnvRoundTrip(t *testing.T) {
	in := map[string]string{"slot": "B", "trial": "A", "tries": "1", "x": "a\\b\nc"}
	b, err := EncodeEnv(in)
	if err != nil || len(b) != 1024 || !strings.HasPrefix(string(b), "# GRUB Environment Block\n") {
		t.Fatalf("encode: %v len=%d", err, len(b))
	}
	if b[1023] != '#' {
		t.Fatal("falta relleno con #")
	}
	out, err := ParseEnv(b)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range in {
		if out[k] != v {
			t.Errorf("%s: %q != %q", k, out[k], v)
		}
	}
	p := filepath.Join(t.TempDir(), "grubenv")
	if err := WriteEnv(p, in); err != nil {
		t.Fatal(err)
	}
	if got, _ := ReadEnv(p); got["trial"] != "A" {
		t.Fatal("ida y vuelta por archivo fallo")
	}
	if _, err := os.Stat(p + ".new"); err == nil {
		t.Fatal(".new quedo")
	}
}

func TestEnvRejects(t *testing.T) {
	if _, err := ParseEnv([]byte("hola")); err == nil {
		t.Error("deberia rechazar bloque corto")
	}
	if _, err := EncodeEnv(map[string]string{"a b": "x"}); err == nil {
		t.Error("nombre invalido")
	}
	if _, err := EncodeEnv(map[string]string{"big": strings.Repeat("x", 1100)}); err == nil {
		t.Error("deberia no caber")
	}
	bad := []byte("# GRUB Environment Block\nmalo\n")
	bad = append(bad, []byte(strings.Repeat("#", 1024-len(bad)))...)
	if _, err := ParseEnv(bad); err == nil {
		t.Error("linea sin =")
	}
}

// ---- banco de pruebas ----

type rig struct {
	t        *testing.T
	efi, tce string
	cmdline  string
	safe     string
	free     uint64
	u        *Updater
}

func newRig(t *testing.T, running, active string) *rig {
	d := t.TempDir()
	r := &rig{t: t, efi: filepath.Join(d, "efi"), tce: filepath.Join(d, "tce"), cmdline: filepath.Join(d, "cmdline"), safe: filepath.Join(d, "safe"), free: 1 << 40}
	os.MkdirAll(filepath.Join(r.efi, "boot", "grub"), 0o755)
	os.MkdirAll(r.tce, 0o755)
	r.setCmdline("quiet tce=UUID=abc/tce" + running + " aegis_slot=" + running)
	r.setEnv(map[string]string{"slot": active, "tries": "0"})
	r.u = New(Config{EFIRoot: r.efi, TCERoot: r.tce, CmdlineFile: r.cmdline, SafeModeFile: r.safe,
		FreeBytes: func(string) (uint64, error) { return r.free, nil }})
	return r
}
func (r *rig) setCmdline(s string) {
	os.WriteFile(r.cmdline, []byte(s), 0o644)
}
func (r *rig) setEnv(m map[string]string) {
	if err := WriteEnv(r.u0path(), m); err != nil {
		r.t.Fatal(err)
	}
}
func (r *rig) u0path() string { return filepath.Join(r.efi, "boot", "grub", "grubenv") }
func (r *rig) env() map[string]string {
	m, err := ReadEnv(r.u0path())
	if err != nil {
		r.t.Fatal(err)
	}
	return m
}

// installSlot deja un espacio completo (kernel, initrd, un .tcz) con slot.info.
func (r *rig) installSlot(s, ver string, tcz string) {
	files := map[string]string{"boot/vmlinuz64": "kernel-" + ver, "boot/aegis_initrd.gz": "initrd-" + ver, "optional/core.tcz": tcz, "onboot.lst": "aegis.tcz\n"}
	si := SlotInfo{Version: ver}
	for p, c := range files {
		dst, _ := r.u.dest(s, p)
		os.MkdirAll(filepath.Dir(dst), 0o755)
		os.WriteFile(dst, []byte(c), 0o644)
		si.Files = append(si.Files, entry(p, c))
	}
	b, _ := json.Marshal(si)
	os.WriteFile(filepath.Join(r.efi, "boot", s, "slot.info"), b, 0o644)
}

func entry(p, c string) FileEntry {
	h := sha256.Sum256([]byte(c))
	return FileEntry{Path: p, SHA256: hex.EncodeToString(h[:]), Size: int64(len(c))}
}

// makePkg crea un paquete de actualizacion.
func makePkg(t *testing.T, ver string, files map[string]string) string {
	d := t.TempDir()
	m := Manifest{Version: ver}
	for p, c := range files {
		fp := filepath.Join(d, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(fp), 0o755)
		os.WriteFile(fp, []byte(c), 0o644)
		m.Files = append(m.Files, entry(p, c))
	}
	b, _ := json.Marshal(m)
	os.WriteFile(filepath.Join(d, "manifest.json"), b, 0o644)
	return d
}

func goodFiles(ver, tcz string) map[string]string {
	return map[string]string{"boot/vmlinuz64": "kernel-" + ver, "boot/aegis_initrd.gz": "initrd-" + ver, "optional/core.tcz": tcz, "onboot.lst": "aegis.tcz\n"}
}

func snapshot(t *testing.T, root string) map[string]string {
	out := map[string]string{}
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() {
			b, _ := os.ReadFile(p)
			out[p] = string(b)
		}
		return nil
	})
	return out
}

func sameSnap(a, b map[string]string) bool {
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

func TestApplyConfirmRollback(t *testing.T) {
	r := newRig(t, "A", "A")
	r.installSlot("A", "1.0", "core-v1")
	activeBefore := snapshot(t, filepath.Join(r.efi, "boot", "A"))
	tceBefore := snapshot(t, filepath.Join(r.tce, "tceA"))

	pkg := makePkg(t, "1.1", goodFiles("1.1", "core-v1")) // el .tcz no cambia -> enlace
	tgt, err := r.u.Apply(pkg)
	if err != nil || tgt != "B" {
		t.Fatalf("apply: %v %s", err, tgt)
	}
	if e := r.env(); e["trial"] != "B" || e["tries"] != "0" || e["slot"] != "A" {
		t.Fatalf("env tras apply: %v", e)
	}
	if !sameSnap(activeBefore, snapshot(t, filepath.Join(r.efi, "boot", "A"))) || !sameSnap(tceBefore, snapshot(t, filepath.Join(r.tce, "tceA"))) {
		t.Fatal("el espacio activo cambio")
	}
	if st := r.u.Status(); st.State != "pending_reboot" || !st.Slots["B"].Valid || st.Slots["B"].Version != "1.1" {
		t.Fatalf("status: %+v", st)
	}
	if b, _ := os.ReadFile(filepath.Join(r.tce, "tceB", "optional", "core.tcz")); string(b) != "core-v1" {
		t.Fatal("tcz no llego")
	}
	// Simula GRUB: lo prueba una vez (tries=1) y arranca B.
	r.setEnv(map[string]string{"slot": "A", "trial": "B", "tries": "1"})
	r.setCmdline("tce=UUID=abc/tceB aegis_slot=B")
	if st := r.u.Status(); st.State != "testing" {
		t.Fatalf("esperaba testing: %+v", st)
	}
	// Con modo seguro no se confirma.
	os.WriteFile(r.safe, []byte("crash_loop"), 0o644)
	if err := r.u.Confirm(); !errors.Is(err, ErrSafeMode) {
		t.Fatalf("confirm en modo seguro: %v", err)
	}
	os.Remove(r.safe)
	if err := r.u.Confirm(); err != nil {
		t.Fatal(err)
	}
	if e := r.env(); e["slot"] != "B" || e["trial"] != "" || e["tries"] != "0" {
		t.Fatalf("env tras confirm: %v", e)
	}
	if err := r.u.Confirm(); !errors.Is(err, ErrNothingToDo) {
		t.Fatalf("segundo confirm: %v", err)
	}
	// Volver atras: B activo, A valido.
	if st := r.u.Status(); !st.CanRollbk || st.Active != "B" {
		t.Fatalf("status: %+v", st)
	}
	tg, err := r.u.Rollback()
	if err != nil || tg != "A" {
		t.Fatalf("rollback: %v %s", err, tg)
	}
	if e := r.env(); e["trial"] != "A" || e["tries"] != "0" {
		t.Fatalf("env tras rollback: %v", e)
	}
}

// Paquete delta: el .tcz no viene en la carpeta pero el manifiesto lo lista igual que el activo -> se enlaza.
func TestDeltaPackageLinksUnchangedTcz(t *testing.T) {
	r := newRig(t, "A", "A")
	r.installSlot("A", "1.0", "core-v1")
	files := goodFiles("1.1", "core-v1")
	pkg := makePkg(t, "1.1", files)
	os.Remove(filepath.Join(pkg, "optional", "core.tcz"))
	if _, err := r.u.Apply(pkg); err != nil {
		t.Fatalf("apply delta: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(r.tce, "tceB", "optional", "core.tcz")); string(b) != "core-v1" {
		t.Fatal("el .tcz no se enlazo")
	}
	// Si el .tcz cambia y falta en la carpeta, se rechaza.
	r2 := newRig(t, "A", "A")
	r2.installSlot("A", "1.0", "core-v1")
	pkg2 := makePkg(t, "1.1", goodFiles("1.1", "core-v2"))
	os.Remove(filepath.Join(pkg2, "optional", "core.tcz"))
	if _, err := r2.u.Apply(pkg2); !errors.Is(err, ErrBadPackage) {
		t.Fatalf("esperaba bad_package: %v", err)
	}
}

func TestGrubRevertsOnFailureAndStatusFailed(t *testing.T) {
	r := newRig(t, "A", "A")
	r.installSlot("A", "1.0", "x")
	if _, err := r.u.Apply(makePkg(t, "1.1", goodFiles("1.1", "y"))); err != nil {
		t.Fatal(err)
	}
	// GRUB reintento sin confirmacion: anota failed y vuelve a A (lo que hace BuildABGrubCfg).
	r.setEnv(map[string]string{"slot": "A", "failed": "B", "tries": "0"})
	st := r.u.Status()
	if st.State != "failed" || st.Failed != "B" || st.Running != "A" {
		t.Fatalf("status: %+v", st)
	}
	if err := r.u.AckFailed(); err != nil {
		t.Fatal(err)
	}
	if r.u.Status().State != "idle" {
		t.Fatal("deberia quedar idle")
	}
}

func TestApplyRefusals(t *testing.T) {
	// Medio vivo
	r := newRig(t, "A", "A")
	r.installSlot("A", "1.0", "x")
	pkg := makePkg(t, "1.1", goodFiles("1.1", "y"))
	r.setCmdline("aegis_live=1 quiet")
	if _, err := r.u.Apply(pkg); !errors.Is(err, ErrLive) {
		t.Fatalf("live: %v", err)
	}
	r.setCmdline("quiet") // sin tce= tambien es live
	if _, err := r.u.Apply(pkg); !errors.Is(err, ErrLive) {
		t.Fatalf("sin tce: %v", err)
	}
	if st := r.u.Status(); st.Supported || st.Reason != "live_media" {
		t.Fatalf("status live: %+v", st)
	}
	// Instalacion vieja: sin aegis_slot ni grubenv
	r.setCmdline("tce=UUID=abc")
	if _, err := r.u.Apply(pkg); !errors.Is(err, ErrLegacy) {
		t.Fatalf("legacy: %v", err)
	}
	r.setCmdline("tce=UUID=abc/tceA aegis_slot=A")
	// Modo seguro
	os.WriteFile(r.safe, nil, 0o644)
	if _, err := r.u.Apply(pkg); !errors.Is(err, ErrSafeMode) {
		t.Fatalf("seguro: %v", err)
	}
	os.Remove(r.safe)
	// Prueba abierta
	r.setEnv(map[string]string{"slot": "A", "trial": "B", "tries": "0"})
	if _, err := r.u.Apply(pkg); !errors.Is(err, ErrPending) {
		t.Fatalf("pendiente: %v", err)
	}
	if _, err := r.u.Rollback(); !errors.Is(err, ErrPending) {
		t.Fatalf("rollback pendiente: %v", err)
	}
	// Sin version anterior
	r.setEnv(map[string]string{"slot": "A", "tries": "0"})
	if _, err := r.u.Rollback(); !errors.Is(err, ErrNoPrevious) {
		t.Fatalf("sin anterior: %v", err)
	}
	// Confirm cuando no corre el espacio en prueba
	r.setEnv(map[string]string{"slot": "A", "trial": "B", "tries": "1"})
	if err := r.u.Confirm(); !errors.Is(err, ErrNotHealthy) {
		t.Fatalf("no sano: %v", err)
	}
}

func TestCorruptPackageChangesNothing(t *testing.T) {
	r := newRig(t, "A", "A")
	r.installSlot("A", "1.0", "x")
	r.installSlot("B", "0.9", "old")
	beforeEFI, beforeTCE, beforeEnv := snapshot(t, r.efi), snapshot(t, r.tce), r.env()
	pkg := makePkg(t, "1.1", goodFiles("1.1", "y"))
	os.WriteFile(filepath.Join(pkg, "boot", "vmlinuz64"), []byte("kernel-1.X"), 0o644) // 1 byte cambiado
	if _, err := r.u.Apply(pkg); !errors.Is(err, ErrBadPackage) {
		t.Fatalf("esperaba bad_package: %v", err)
	}
	if !sameSnap(beforeEFI, snapshot(t, r.efi)) || !sameSnap(beforeTCE, snapshot(t, r.tce)) || r.env()["trial"] != beforeEnv["trial"] {
		t.Fatal("el disco cambio")
	}
	// Ruta fuera de lugar y manifiesto sin kernel
	for _, bad := range []string{"../x", "/etc/passwd", "boot/slot.info", "tcz/a", `a\b`} {
		if _, err := r.u.dest("B", bad); err == nil {
			t.Errorf("deberia rechazar %q", bad)
		}
	}
	pkg2 := makePkg(t, "1.1", map[string]string{"optional/a.tcz": "x"})
	if _, err := r.u.Apply(pkg2); !errors.Is(err, ErrBadPackage) {
		t.Fatalf("sin kernel: %v", err)
	}
}

func TestNoSpaceChangesNothing(t *testing.T) {
	r := newRig(t, "A", "A")
	r.installSlot("A", "1.0", "x")
	before := snapshot(t, r.efi)
	r.free = 1 << 20 // 1 MB libre
	if _, err := r.u.Apply(makePkg(t, "1.1", goodFiles("1.1", "y"))); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("esperaba no_space: %v", err)
	}
	if !sameSnap(before, snapshot(t, r.efi)) {
		t.Fatal("el disco cambio")
	}
}

func TestWriteFailureCleansTargetAndKeepsEnv(t *testing.T) {
	r := newRig(t, "A", "A")
	r.installSlot("A", "1.0", "x")
	pkg := makePkg(t, "1.1", goodFiles("1.1", "y"))
	// Un obstaculo: un archivo donde debe ir la carpeta optional/ del destino.
	os.MkdirAll(filepath.Join(r.tce, "tceB"), 0o755)
	// clearSlot borra tceB, asi que el obstaculo se pone al leer: el paquete pierde un archivo despues de verificar.
	// Se simula borrando un archivo del paquete justo en el primer Progress "write".
	r.u.c.Progress = func(p Progress) {
		if p.Step == "space" {
			os.Remove(filepath.Join(pkg, "optional", "core.tcz"))
		}
	}
	_, aerr := r.u.Apply(pkg)
	t.Log(aerr)
	if aerr == nil {
		t.Fatal("deberia fallar")
	}
	if e := r.env(); e["trial"] != "" {
		t.Fatalf("grubenv cambio: %v", e)
	}
	if _, err := os.Stat(filepath.Join(r.efi, "boot", "B")); err == nil {
		t.Fatal("el espacio destino no se limpio")
	}
	if _, err := os.Stat(filepath.Join(r.tce, "tceB")); err == nil {
		t.Fatal("tceB no se limpio")
	}
	// A sigue intacto
	if _, err := readSlotInfo(filepath.Join(r.efi, "boot", "A", "slot.info")); err != nil {
		t.Fatal(err)
	}
}

func TestNeverWritesActiveSlot(t *testing.T) {
	r := newRig(t, "A", "A")
	if err := r.u.guardNotActive(filepath.Join(r.efi, "boot", "A", "vmlinuz64"), "A"); !errors.Is(err, ErrActiveSlot) {
		t.Fatal("deberia bloquear A")
	}
	if err := r.u.guardNotActive(filepath.Join(r.tce, "tceA", "optional", "x"), "A"); !errors.Is(err, ErrActiveSlot) {
		t.Fatal("deberia bloquear tceA")
	}
	if err := r.u.clearSlot("A", "A"); !errors.Is(err, ErrActiveSlot) {
		t.Fatal("clearSlot activo")
	}
	if err := r.u.guardNotActive(filepath.Join(r.efi, "boot", "B", "x"), "A"); err != nil {
		t.Fatal(err)
	}
}

func TestCleanupStale(t *testing.T) {
	r := newRig(t, "A", "A")
	os.MkdirAll(filepath.Join(r.tce, "tceB", "optional"), 0o755)
	stale := filepath.Join(r.tce, "tceB", "optional", "big.tcz.new")
	os.WriteFile(stale, []byte("x"), 0o644)
	keep := filepath.Join(r.tce, "tceA", "a.new")
	os.MkdirAll(filepath.Dir(keep), 0o755)
	os.WriteFile(keep, []byte("x"), 0o644)
	r.u.CleanupStale()
	if _, err := os.Stat(stale); err == nil {
		t.Fatal(".new no se borro")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("no debe tocar el espacio activo")
	}
}

func TestGrubCfg(t *testing.T) {
	c := BuildABGrubCfg("UUID-1", true)
	for _, w := range []string{"load_env", "save_env -f /boot/grub/grubenv tries", "save_env -f /boot/grub/grubenv failed trial tries", "tce=UUID=UUID-1/tce$boot_slot", "aegis_slot=$boot_slot panic=5 aegisdev", "aegis_safe=1", "/boot/$boot_slot/vmlinuz64"} {
		if !strings.Contains(c, w) {
			t.Errorf("falta %q", w)
		}
	}
	if strings.Contains(c, "@") {
		t.Error("marcador sin reemplazar")
	}
}

// G-1: grubenv lost with only grubenv.new left (power cut while renaming): it is renamed back, not deleted.
func TestRecoverEnvFromNew(t *testing.T) {
	r := newRig(t, "A", "B")
	r.installSlot("A", "1.0", "x")
	if err := os.Rename(r.u0path(), r.u0path()+".new"); err != nil {
		t.Fatal(err)
	}
	r.u.CleanupStale()
	if e := r.env(); e["slot"] != "B" {
		t.Fatalf("grubenv no se recupero: %v", e)
	}
	if _, err := os.Stat(r.u0path() + ".new"); err == nil {
		t.Fatal(".new quedo")
	}
	// A broken .new is not used.
	os.Remove(r.u0path())
	os.WriteFile(r.u0path()+".new", []byte("basura"), 0o644)
	if r.u.RecoverEnv() {
		t.Fatal("no debe usar un bloque invalido")
	}
}

// G-1: grub.cfg falls back to the other space when the kernel is missing and reads grubenv.new.
func TestGrubCfgFallbacks(t *testing.T) {
	c := BuildABGrubCfg("U", false)
	for _, w := range []string{"load_env -f /boot/grub/grubenv.new", "if [ ! -f /boot/$slot/vmlinuz64 ]", "-f /boot/$trial/vmlinuz64", "if [ -f /boot/$other/vmlinuz64 ]"} {
		if !strings.Contains(c, w) {
			t.Errorf("falta %q", w)
		}
	}
}

// The trial ran once (tries=1) and the good space runs again, but grubenv still says trial=B (GRUB did not save the
// failed branch): Status says failed, AckFailed clears the trial.
func TestStaleTrialIsFailed(t *testing.T) {
	r := newRig(t, "A", "A")
	r.installSlot("A", "1.0", "x")
	r.setEnv(map[string]string{"slot": "A", "trial": "B", "tries": "1"})
	st := r.u.Status()
	if st.State != "failed" || st.Failed != "B" {
		t.Fatalf("status: %+v", st)
	}
	if err := r.u.AckFailed(); err != nil {
		t.Fatal(err)
	}
	if e := r.env(); e["trial"] != "" || e["tries"] != "0" || e["slot"] != "A" {
		t.Fatalf("env: %v", e)
	}
	if r.u.Status().State != "idle" {
		t.Fatal("deberia quedar idle")
	}
}
