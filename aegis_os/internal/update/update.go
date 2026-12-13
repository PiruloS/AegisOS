package update

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Errores con codigo estable (la TV los traduce).
var (
	ErrLive        = errors.New("live_media")         // corre desde ISO/USB/Ventoy
	ErrLegacy      = errors.New("legacy_install")     // instalacion sin espacios A/B
	ErrSafeMode    = errors.New("safe_mode")          // modo seguro activo
	ErrPending     = errors.New("update_pending")     // hay una prueba sin cerrar
	ErrBadPackage  = errors.New("bad_package")        // manifiesto malo o SHA-256 distinto
	ErrNoSpace     = errors.New("no_space")           // falta espacio
	ErrActiveSlot  = errors.New("active_slot")        // se intento escribir en el espacio activo
	ErrNoPrevious  = errors.New("no_previous")        // no hay version anterior valida
	ErrNothingToDo = errors.New("nothing_to_confirm") // no hay prueba que confirmar
	ErrNotHealthy  = errors.New("not_healthy")        // no corre el espacio en prueba
	ErrBootState   = errors.New("boot_state")         // grubenv y /proc/cmdline no coinciden
)

// Error agrega detalle legible a un codigo estable. errors.Is(err, ErrNoSpace) funciona.
type Error struct {
	Code   error
	Detail string
}

func (e *Error) Error() string { return e.Code.Error() + ": " + e.Detail }
func (e *Error) Unwrap() error { return e.Code }

func fail(code error, f string, a ...any) error {
	return &Error{Code: code, Detail: fmt.Sprintf(f, a...)}
}

// Config: rutas y ayudas. EFIRoot y TCERoot son las particiones YA montadas
// (AEGIS_EFI y AEGIS_TCE); montar y desmontar lo hace quien llama.
type Config struct {
	EFIRoot      string // ej. /mnt/aegis_efi
	TCERoot      string // ej. /mnt/aegis_tce  (en el sistema vivo: /etc/sysconfig/tcedir padre)
	CmdlineFile  string // por defecto /proc/cmdline
	SafeModeFile string // por defecto /tmp/aegis_safe_mode
	FreeBytes    func(dir string) (uint64, error)
	Progress     func(Progress)
	Now          func() time.Time
	// SrcPath (0.9.1, optional): where a manifest file really is. nil: pkgDir/<path>. Used for an ISO, whose files
	// are not under the folder that holds manifest.json (see ISOSrc).
	SrcPath func(pkgDir, rel string) string
}

// SetSrcPath sets Config.SrcPath on an Updater that was already built (see ISOSrc).
func (u *Updater) SetSrcPath(f func(pkgDir, rel string) string) { u.c.SrcPath = f }

func (u *Updater) src(pkgDir, rel string) string {
	if u.c.SrcPath != nil {
		return u.c.SrcPath(pkgDir, rel)
	}
	return filepath.Join(pkgDir, filepath.FromSlash(rel))
}

// ISOSrc maps the manifest paths of an AegisOS ISO mounted at mnt (manifest in mnt/aegis_update).
func ISOSrc(mnt string) func(pkgDir, rel string) string {
	return func(_, rel string) string {
		switch {
		case strings.HasPrefix(rel, "optional/"), rel == "onboot.lst":
			return filepath.Join(mnt, "aegis_tce", filepath.FromSlash(rel))
		}
		return filepath.Join(mnt, filepath.FromSlash(rel)) // boot/...
	}
}

// Progress se informa durante Apply.
type Progress struct {
	Step  string // verify | space | write | check | activate
	File  string
	Done  int64
	Total int64
}

type Updater struct{ c Config }

func New(c Config) *Updater {
	if c.CmdlineFile == "" {
		c.CmdlineFile = "/proc/cmdline"
	}
	if c.SafeModeFile == "" {
		c.SafeModeFile = "/tmp/aegis_safe_mode"
	}
	if c.FreeBytes == nil {
		c.FreeBytes = DiskFree
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return &Updater{c}
}

// ---------- Manifiesto y datos de espacio ----------

type FileEntry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type Manifest struct {
	Version string      `json:"version"`
	Files   []FileEntry `json:"files"`
}

// SlotInfo se guarda en AEGIS_EFI/boot/<S>/slot.info solo cuando el espacio quedo completo y verificado.
type SlotInfo struct {
	Version string      `json:"version"`
	Written string      `json:"written"`
	Files   []FileEntry `json:"files"`
}

func (u *Updater) efiBoot(s string) string { return filepath.Join(u.c.EFIRoot, "boot", s) }
func (u *Updater) tceDir(s string) string  { return filepath.Join(u.c.TCERoot, "tce"+s) }
func (u *Updater) envPath() string         { return filepath.Join(u.c.EFIRoot, "boot", "grub", "grubenv") }
func other(s string) string {
	if s == "A" {
		return "B"
	}
	return "A"
}
func validSlot(s string) bool { return s == "A" || s == "B" }

// dest convierte la ruta del manifiesto en ruta del disco para un espacio.
// boot/X -> EFI/boot/<S>/X ; optional/X y onboot.lst -> TCE/tce<S>/... ; todo lo demas se rechaza.
func (u *Updater) dest(slot, p string) (string, error) {
	if p == "" || p != path.Clean(p) || strings.HasPrefix(p, "/") || strings.Contains(p, `\`) || strings.HasPrefix(p, "..") {
		return "", fail(ErrBadPackage, "ruta no permitida %q", p)
	}
	switch {
	case strings.HasPrefix(p, "boot/") && p != "boot/slot.info":
		return filepath.Join(u.efiBoot(slot), filepath.FromSlash(p[5:])), nil
	case strings.HasPrefix(p, "optional/") || p == "onboot.lst":
		return filepath.Join(u.tceDir(slot), filepath.FromSlash(p)), nil
	}
	return "", fail(ErrBadPackage, "ruta no permitida %q", p)
}

func readSlotInfo(path string) (*SlotInfo, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var si SlotInfo
	if err := json.Unmarshal(b, &si); err != nil {
		return nil, err
	}
	return &si, nil
}

// ---------- Estado ----------

type SlotState struct {
	Version string `json:"version"`
	Valid   bool   `json:"valid"` // tiene slot.info completo
}

// Status es lo que ve la TV. State: idle | pending_reboot | testing | failed.
type Status struct {
	Supported bool                 `json:"supported"`
	Reason    string               `json:"reason,omitempty"` // codigo si no se puede (live_media, legacy_install, safe_mode...)
	Running   string               `json:"running,omitempty"`
	Active    string               `json:"active,omitempty"`
	Trial     string               `json:"trial,omitempty"`
	Failed    string               `json:"failed,omitempty"` // espacio cuya prueba fallo y GRUB revirtio
	State     string               `json:"state"`
	Slots     map[string]SlotState `json:"slots,omitempty"`
	CanRollbk bool                 `json:"can_rollback"`
}

// cmdlineInfo: live si dice aegis_live o no trae tce=. Espacio = aegis_slot=X, o el sufijo tceX.
func (u *Updater) cmdlineInfo() (live bool, slot string, err error) {
	b, err := os.ReadFile(u.c.CmdlineFile)
	if err != nil {
		return false, "", err
	}
	hasTce := false
	for _, f := range strings.Fields(string(b)) {
		switch {
		case f == "aegis_live" || f == "aegis_live=1":
			live = true
		case strings.HasPrefix(f, "aegis_slot="):
			slot = strings.TrimPrefix(f, "aegis_slot=")
		case strings.HasPrefix(f, "tce="):
			hasTce = true
			if slot == "" && (strings.HasSuffix(f, "/tceA") || strings.HasSuffix(f, "/tceB")) {
				slot = f[len(f)-1:]
			}
		}
	}
	return live || !hasTce, slot, nil
}

func (u *Updater) safeMode() bool {
	_, err := os.Stat(u.c.SafeModeFile)
	return err == nil
}

// Status nunca falla: si algo no esta bien devuelve Supported=false y la causa.
func (u *Updater) Status() Status {
	st := Status{State: "idle"}
	live, running, err := u.cmdlineInfo()
	if err != nil {
		st.Reason = "boot_state"
		return st
	}
	if live {
		st.Reason = ErrLive.Error()
		return st
	}
	env, err := ReadEnv(u.envPath())
	if err != nil || !validSlot(env["slot"]) || !validSlot(running) {
		// Sin grubenv o sin aegis_slot: instalacion de antes de 4b.
		st.Reason = ErrLegacy.Error()
		return st
	}
	st.Supported, st.Running, st.Active = true, running, env["slot"]
	st.Trial, st.Failed = env["trial"], env["failed"]
	st.Slots = map[string]SlotState{}
	for _, s := range []string{"A", "B"} {
		if si, err := readSlotInfo(filepath.Join(u.efiBoot(s), "slot.info")); err == nil {
			st.Slots[s] = SlotState{Version: si.Version, Valid: true}
		} else {
			st.Slots[s] = SlotState{}
		}
	}
	switch {
	case st.Trial != "" && env["tries"] == "0":
		st.State = "pending_reboot"
	case st.Trial != "" && running == st.Trial:
		st.State = "testing"
	case st.Trial != "" && running == st.Active:
		// The trial was started once (tries=1) but the good space runs: the trial failed. GRUB should have written
		// failed=<trial>; seen in QEMU that its save_env of that branch may not land, so the daemon says it too.
		st.State, st.Failed = "failed", st.Trial
	case st.Failed != "":
		st.State = "failed"
	}
	st.CanRollbk = st.Trial == "" && running == st.Active && st.Slots[other(st.Active)].Valid
	return st
}

// precheck devuelve el estado listo para escribir (sistema instalado, sano, sin prueba abierta).
func (u *Updater) precheck() (map[string]string, string, error) {
	live, running, err := u.cmdlineInfo()
	if err != nil {
		return nil, "", fail(ErrBootState, "no se pudo leer %s: %v", u.c.CmdlineFile, err)
	}
	if live {
		return nil, "", fail(ErrLive, "el sistema corre desde un medio vivo")
	}
	env, err := ReadEnv(u.envPath())
	if err != nil || !validSlot(env["slot"]) || !validSlot(running) {
		return nil, "", fail(ErrLegacy, "sin grubenv/aegis_slot (%v)", err)
	}
	if running != env["slot"] && env["trial"] == "" {
		return nil, "", fail(ErrBootState, "corre %s pero el activo es %s", running, env["slot"])
	}
	return env, running, nil
}

// ---------- Aplicar un paquete ----------

// ReadManifest lee y valida pkgDir/manifest.json (sin tocar el disco).
func ReadManifest(pkgDir string) (*Manifest, error) {
	b, err := os.ReadFile(filepath.Join(pkgDir, "manifest.json"))
	if err != nil {
		return nil, fail(ErrBadPackage, "no hay manifest.json: %v", err)
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fail(ErrBadPackage, "manifest.json invalido: %v", err)
	}
	if strings.TrimSpace(m.Version) == "" || len(m.Files) == 0 {
		return nil, fail(ErrBadPackage, "manifiesto sin version o sin archivos")
	}
	seen := map[string]bool{}
	hasK, hasI := false, false
	for _, f := range m.Files {
		if seen[f.Path] || len(f.SHA256) != 64 || f.Size < 0 {
			return nil, fail(ErrBadPackage, "entrada invalida %q", f.Path)
		}
		seen[f.Path] = true
		hasK = hasK || f.Path == "boot/vmlinuz64"
		hasI = hasI || f.Path == "boot/aegis_initrd.gz"
	}
	if !hasK || !hasI {
		return nil, fail(ErrBadPackage, "faltan boot/vmlinuz64 o boot/aegis_initrd.gz")
	}
	return &m, nil
}

// activeSame: ruta del manifiesto -> SHA-256 de lo que tiene el espacio activo segun su slot.info (vacio si no se sabe).
func (u *Updater) activeSame() map[string]string {
	same := map[string]string{}
	env, err := ReadEnv(u.envPath())
	if err != nil || !validSlot(env["slot"]) {
		return same
	}
	if si, err := readSlotInfo(filepath.Join(u.efiBoot(env["slot"]), "slot.info")); err == nil {
		for _, f := range si.Files {
			same[f.Path] = f.SHA256
		}
	}
	return same
}

func hashFile(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

// VerifyPackage comprueba tamano y SHA-256 de todo el paquete. No escribe nada.
func (u *Updater) VerifyPackage(pkgDir string) (*Manifest, error) {
	m, err := ReadManifest(pkgDir)
	if err != nil {
		return nil, err
	}
	var total, done int64
	for _, f := range m.Files {
		total += f.Size
	}
	same := u.activeSame()
	for _, f := range m.Files {
		src := u.src(pkgDir, f.Path)
		if _, err := u.dest("A", f.Path); err != nil {
			return nil, err
		}
		// Paquete "delta": una extension .tcz que no viene en la carpeta pero es identica a la del espacio activo se enlaza luego.
		if _, serr := os.Stat(src); serr != nil && strings.HasPrefix(f.Path, "optional/") && strings.EqualFold(same[f.Path], f.SHA256) {
			done += f.Size
			u.progress("verify", f.Path, done, total)
			continue
		}
		sum, n, err := hashFile(src)
		if err != nil || n != f.Size || !strings.EqualFold(sum, f.SHA256) {
			return nil, fail(ErrBadPackage, "archivo danado o faltante: %s", f.Path)
		}
		done += n
		u.progress("verify", f.Path, done, total)
	}
	return m, nil
}

func (u *Updater) progress(step, file string, d, t int64) {
	if u.c.Progress != nil {
		u.c.Progress(Progress{step, file, d, t})
	}
}

func dirSize(root string) int64 {
	var n int64
	filepath.Walk(root, func(_ string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() && !isLinked(fi) {
			n += fi.Size()
		}
		return nil
	})
	return n
}

const (
	efiMargin = 25 << 20
)

// Apply escribe el paquete en el espacio que NO esta activo y deja trial=<destino>.
// No reinicia: quien llama muestra "Reiniciar para probar". Si algo falla, el espacio
// destino se borra y grubenv queda igual.
func (u *Updater) Apply(pkgDir string) (target string, err error) {
	env, running, err := u.precheck()
	if err != nil {
		return "", err
	}
	if u.safeMode() {
		return "", fail(ErrSafeMode, "el sistema esta en modo seguro")
	}
	if env["trial"] != "" {
		return "", fail(ErrPending, "hay una actualizacion sin confirmar (%s)", env["trial"])
	}
	active := env["slot"]
	target = other(active)
	if running != active || target == running {
		return "", fail(ErrActiveSlot, "corre %s, activo %s", running, active)
	}
	return u.applyTo(pkgDir, env, active, target)
}

// applyTo: parte comun de Apply y ApplyOffline. Escribe pkgDir en target (nunca en active) y deja trial=target.
func (u *Updater) applyTo(pkgDir string, env map[string]string, active, target string) (_ string, err error) {
	m, err := u.VerifyPackage(pkgDir)
	if err != nil {
		return "", err
	}
	// Reutilizar archivos iguales del espacio activo (enlace duro).
	same := u.activeSame()
	linkable := func(f FileEntry) bool {
		return strings.HasPrefix(f.Path, "optional/") && strings.EqualFold(same[f.Path], f.SHA256)
	}
	var needEFI, needTCE int64
	for _, f := range m.Files {
		switch {
		case strings.HasPrefix(f.Path, "boot/"):
			needEFI += f.Size
		case !linkable(f):
			needTCE += f.Size
		}
	}
	needTCE += needTCE / 10
	needEFI += efiMargin
	// Lo que hoy ocupa el espacio destino se borra antes de escribir, asi que cuenta como libre.
	for _, c := range []struct {
		dir  string
		need int64
		old  int64
	}{{u.c.EFIRoot, needEFI, dirSize(u.efiBoot(target))}, {u.c.TCERoot, needTCE, dirSize(u.tceDir(target))}} {
		free, err := u.c.FreeBytes(c.dir)
		if err != nil {
			return "", fail(ErrNoSpace, "no se pudo medir el espacio: %v", err)
		}
		if int64(free)+c.old < c.need {
			return "", fail(ErrNoSpace, "hacen falta %d MB y hay %d MB", c.need>>20, (int64(free)+c.old)>>20)
		}
	}
	u.progress("space", "", 0, 0)

	// El espacio destino pierde su "valido" ANTES de tocarlo.
	if err := u.clearSlot(target, active); err != nil {
		return "", err
	}
	dirty := target
	defer func() {
		if err != nil {
			_ = u.clearSlot(dirty, active)
		}
	}()
	var total, done int64
	for _, f := range m.Files {
		total += f.Size
	}
	for _, f := range m.Files {
		dst, derr := u.dest(target, f.Path)
		if derr != nil {
			return "", derr
		}
		if err = u.guardNotActive(dst, active); err != nil {
			return "", err
		}
		if err = os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", err
		}
		linked := false
		if linkable(f) {
			srcA, _ := u.dest(active, f.Path)
			if st, serr := os.Stat(srcA); serr == nil && st.Size() == f.Size {
				if os.Link(srcA, dst) == nil {
					linked = true
				}
			}
		}
		if !linked {
			if err = copyDurable(u.src(pkgDir, f.Path), dst); err != nil {
				if isNoSpace(err) {
					err = fail(ErrNoSpace, "disco lleno al escribir %s", f.Path)
				}
				return "", err
			}
			// Releer del disco y comparar (no de la memoria).
			sum, n, herr := hashFile(dst)
			if herr != nil || n != f.Size || !strings.EqualFold(sum, f.SHA256) {
				err = fail(ErrBadPackage, "lo escrito no coincide: %s", f.Path)
				return "", err
			}
		}
		done += f.Size
		u.progress("write", f.Path, done, total)
	}
	syncDir(u.efiBoot(target))
	syncDir(u.tceDir(target))
	si := SlotInfo{Version: m.Version, Written: u.c.Now().UTC().Format(time.RFC3339), Files: m.Files}
	b, _ := json.MarshalIndent(si, "", "  ")
	if err = atomicWrite(filepath.Join(u.efiBoot(target), "slot.info"), b); err != nil {
		return "", err
	}
	u.progress("activate", "", total, total)
	env["trial"], env["tries"] = target, "0"
	delete(env, "failed")
	if err = WriteEnv(u.envPath(), env); err != nil {
		return "", err
	}
	return target, nil
}

// guardNotActive: red de seguridad. Nunca se escribe bajo las carpetas del espacio activo.
func (u *Updater) guardNotActive(dst, active string) error {
	for _, d := range []string{u.efiBoot(active), u.tceDir(active)} {
		if dst == d || strings.HasPrefix(dst, d+string(filepath.Separator)) {
			return fail(ErrActiveSlot, "%s esta en el espacio activo", dst)
		}
	}
	return nil
}

// clearSlot borra por completo el espacio indicado (nunca el activo).
func (u *Updater) clearSlot(slot, active string) error {
	if slot == active || !validSlot(slot) {
		return fail(ErrActiveSlot, "no se borra el espacio %s", slot)
	}
	if err := os.RemoveAll(u.efiBoot(slot)); err != nil {
		return err
	}
	return os.RemoveAll(u.tceDir(slot))
}

// copyDurable copia a NOMBRE.new, fsync y renombra.
func copyDurable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// ---------- Confirmar, volver atras, limpiar ----------

// Confirm se llama cuando aegisd y la TV llevan ~60 s sanos en el espacio en prueba.
// Pasa trial -> slot y borra la marca. Hace falta que AEGIS_EFI este montada con escritura.
func (u *Updater) Confirm() error {
	env, running, err := u.precheck()
	if err != nil {
		return err
	}
	if env["trial"] == "" {
		return fail(ErrNothingToDo, "no hay prueba abierta")
	}
	if env["tries"] != "1" || running != env["trial"] {
		return fail(ErrNotHealthy, "corre %s, prueba %s (tries=%s)", running, env["trial"], env["tries"])
	}
	if u.safeMode() {
		return fail(ErrSafeMode, "modo seguro: no se confirma")
	}
	env["slot"], env["trial"], env["tries"] = env["trial"], "", "0"
	delete(env, "failed")
	return WriteEnv(u.envPath(), env)
}

// Rollback pide arrancar la version anterior (sin copiar nada). Quien llama reinicia despues.
func (u *Updater) Rollback() (target string, err error) {
	env, running, err := u.precheck()
	if err != nil {
		return "", err
	}
	if env["trial"] != "" {
		return "", fail(ErrPending, "hay una actualizacion sin confirmar (%s)", env["trial"])
	}
	if running != env["slot"] {
		return "", fail(ErrBootState, "corre %s, activo %s", running, env["slot"])
	}
	target = other(env["slot"])
	if _, err := readSlotInfo(filepath.Join(u.efiBoot(target), "slot.info")); err != nil {
		return "", fail(ErrNoPrevious, "el espacio %s no tiene una version valida", target)
	}
	env["trial"], env["tries"] = target, "0"
	delete(env, "failed")
	if err := WriteEnv(u.envPath(), env); err != nil {
		return "", err
	}
	return target, nil
}

// AckFailed borra el aviso "fallo la actualizacion" despues de que la TV lo mostro.
func (u *Updater) AckFailed() error {
	env, err := ReadEnv(u.envPath())
	if err != nil {
		return err
	}
	_, running, _ := u.cmdlineInfo()
	staleTrial := env["trial"] != "" && env["tries"] != "0" && running != "" && running == env["slot"]
	if env["failed"] == "" && !staleTrial {
		return nil
	}
	if staleTrial {
		env["trial"], env["tries"] = "", "0"
	}
	delete(env, "failed")
	return WriteEnv(u.envPath(), env)
}

// CleanupStale borra archivos .new huerfanos (corte de luz a mitad de copia) del espacio inactivo.
func (u *Updater) CleanupStale() {
	u.RecoverEnv()
	env, err := ReadEnv(u.envPath())
	if err != nil || !validSlot(env["slot"]) {
		return
	}
	for _, root := range []string{u.efiBoot(other(env["slot"])), u.tceDir(other(env["slot"]))} {
		filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
			if err == nil && fi.Mode().IsRegular() && strings.HasSuffix(p, ".new") {
				os.Remove(p)
			}
			return nil
		})
	}
	os.Remove(u.envPath() + ".new")
}

// RecoverEnv: si grubenv falta o esta danado y grubenv.new es un bloque valido (corte de luz justo al renombrar),
// lo renombra a grubenv. Devuelve true si lo hizo.
func (u *Updater) RecoverEnv() bool {
	if _, err := ReadEnv(u.envPath()); err == nil {
		return false
	}
	if _, err := ReadEnv(u.envPath() + ".new"); err != nil {
		return false
	}
	if err := os.Rename(u.envPath()+".new", u.envPath()); err != nil {
		return false
	}
	syncDir(filepath.Dir(u.envPath()))
	return true
}
