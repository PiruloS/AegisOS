package state

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Backup to a USB drive and restore from it (wave 4a).
//
// Layout on the drive: <usb>/AegisBackup/<YYYYMMDD-HHMMSS>/manifest.json plus one folder per root
// (config/, saves/, states/, cores/, ...). The manifest lists the size and SHA-256 of every file. A backup is
// written to <name>.part and renamed when it is complete, so a pulled drive never leaves a half backup that looks
// whole. A restore verifies every file first, keeps a copy of what it replaces (a backup in UndoDir, so it can be
// restored the same way) and puts the old files back if anything fails half way.
// The PIN file (remote.json) and the Wi-Fi passwords are never part of a backup.

const (
	BackupDirName = "AegisBackup"
	BackupFormat  = 1
	backupKind    = "aegis_backup"
	manifestName  = "manifest.json"
	infoRoot      = "info" // files written for people to read; a restore never writes them back
	keepUndoCopys = 3
)

// BackupRoot is one folder of the user's data that a backup holds under the name Name.
// Only, when set, lists the file names directly inside Dir that belong to the backup (and the only ones a restore
// may write there); empty means every file under Dir.
type BackupRoot struct {
	Name string
	Dir  string
	Only []string
}

// BackupConfig tells the backup where the user's data lives. aegisd builds it once.
type BackupConfig struct {
	StatePath string
	Roots     []BackupRoot
	// UndoDir keeps a copy of what a restore replaces (on the data disk, never in RAM).
	UndoDir string
	Version string
	Now     func() time.Time
	// Progress reports bytes done and the total of the step that runs (verify, copy). May be nil.
	Progress func(done, total int64)
}

// BackupFile is one entry of manifest.json.
type BackupFile struct {
	Path   string `json:"path"` // "root/relative/path", forward slashes
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// BackupManifest is manifest.json.
type BackupManifest struct {
	Format       int          `json:"format"`
	Kind         string       `json:"kind"`
	Created      string       `json:"created"`
	AegisVersion string       `json:"aegis_version,omitempty"`
	Note         string       `json:"note,omitempty"`
	TotalBytes   int64        `json:"total_bytes"`
	Files        []BackupFile `json:"files"`
}

// BackupResult summarizes one backup.
type BackupResult struct {
	Dir     string   `json:"dir"`
	Name    string   `json:"name"`
	Files   int      `json:"files"`
	Bytes   int64    `json:"bytes"`
	Skipped []string `json:"skipped,omitempty"`
}

func (c *BackupConfig) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *BackupConfig) root(name string) *BackupRoot {
	for i := range c.Roots {
		if c.Roots[i].Name == name {
			return &c.Roots[i]
		}
	}
	return nil
}

type srcFile struct {
	rel  string // root/relative
	disk string
	size int64
}

func skipName(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".aegis_new") || strings.HasSuffix(name, ".part") ||
		strings.HasSuffix(name, ".tmp")
}

// collect lists every file the backup takes. Missing folders are normal (a new device has no saves yet).
func (c *BackupConfig) collect() (files []srcFile, skipped []string) {
	for _, r := range c.Roots {
		if len(r.Only) > 0 {
			for _, n := range r.Only {
				p := filepath.Join(r.Dir, n)
				if info, err := os.Lstat(p); err == nil && info.Mode().IsRegular() { // Lstat: a link is never followed
					files = append(files, srcFile{rel: r.Name + "/" + n, disk: p, size: info.Size()})
				}
			}
			continue
		}
		_ = filepath.WalkDir(r.Dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if p != r.Dir {
					skipped = append(skipped, r.Name+": "+filepath.Base(p)+": "+err.Error())
				}
				return nil
			}
			if d.IsDir() {
				if p != r.Dir && strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if skipName(d.Name()) {
				return nil
			}
			info, ierr := d.Info()
			if ierr != nil || !info.Mode().IsRegular() {
				return nil
			}
			rel, _ := filepath.Rel(r.Dir, p)
			files = append(files, srcFile{rel: r.Name + "/" + filepath.ToSlash(rel), disk: p, size: info.Size()})
			return nil
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	return files, skipped
}

// classify turns a disk error into a StepError with a code the TV knows.
func classify(err error, what string) error {
	if err == nil {
		return nil
	}
	var se *StepError
	if errors.As(err, &se) {
		return se
	}
	if se := DiskFullError(err, what); se != nil {
		return se
	}
	switch {
	case errors.Is(err, syscall.EROFS):
		return &StepError{Code: "read_only", Detail: what}
	case errors.Is(err, os.ErrPermission):
		return &StepError{Code: "no_permission", Detail: what}
	}
	return &StepError{Code: "io_error", Detail: what + ": " + err.Error()}
}

type countWriter struct {
	n     *int64
	total int64
	fn    func(done, total int64)
	last  int64
}

func (w *countWriter) Write(p []byte) (int, error) {
	*w.n += int64(len(p))
	if w.fn != nil && *w.n-w.last >= 256<<10 {
		w.last = *w.n
		w.fn(*w.n, w.total)
	}
	return len(p), nil
}

// copyHash copies src to dst (temp name, fsync, rename) and returns the size and SHA-256 of what it read.
// When want is not empty and the data does not match, nothing is left at dst and the error is bad_checksum.
func copyHash(src, dst, want string, progress io.Writer) (int64, string, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, "", err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, "", err
	}
	tmp := dst + ".aegis_new"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, "", err
	}
	h := sha256.New()
	ws := []io.Writer{out, h}
	if progress != nil {
		ws = append(ws, progress)
	}
	n, err := io.Copy(io.MultiWriter(ws...), in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return n, "", err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if want != "" && !strings.EqualFold(sum, want) {
		_ = os.Remove(tmp)
		return n, sum, &StepError{Code: "bad_checksum", Detail: filepath.Base(src)}
	}
	if err := renameRetry(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return n, sum, err
	}
	return n, sum, nil
}

func hashFile(p string, progress io.Writer) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	var w io.Writer = h
	if progress != nil {
		w = io.MultiWriter(h, progress)
	}
	if _, err := io.Copy(w, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func writeManifest(dir string, m BackupManifest) error {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, manifestName), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(append(raw, '\n'))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func readManifest(dir string) (BackupManifest, error) {
	var m BackupManifest
	raw, err := os.ReadFile(filepath.Join(dir, manifestName))
	if err != nil {
		return m, &StepError{Code: "bad_backup", Detail: "falta manifest.json"}
	}
	if len(raw) > 32<<20 || json.Unmarshal(raw, &m) != nil || m.Kind != backupKind {
		return m, &StepError{Code: "bad_backup", Detail: "manifest.json no es valido"}
	}
	if m.Format < 1 || m.Format > BackupFormat {
		return m, &StepError{Code: "bad_backup", Detail: fmt.Sprintf("formato %d desconocido", m.Format)}
	}
	return m, nil
}

// cleanRel accepts only a plain relative path with forward slashes ("saves/nes/a.srm"): no "..", no drive, no backslash.
func cleanRel(p string) (string, bool) {
	if p == "" || strings.ContainsAny(p, "\\:\x00") || path.IsAbs(p) || path.Clean(p) != p || strings.HasPrefix(p, "../") || p == ".." {
		return "", false
	}
	return p, true
}

// appsList is what the info/apps_list.json file of a backup says: the apps, in the order of the home screen.
func appsList(statePath string) []byte {
	st := Load(statePath)
	hidden := map[string]bool{}
	for _, h := range st.HiddenApps {
		hidden[strings.ToLower(h)] = true
	}
	var out []map[string]any
	for _, a := range st.CustomApps {
		kind := a.Kind
		if kind == "" {
			kind = "webapp"
		}
		out = append(out, map[string]any{"id": a.ID, "name": a.Name, "kind": kind, "url": a.URL, "exec_path": a.ExecPath, "hidden": hidden[strings.ToLower(a.ID)]})
	}
	raw, _ := json.MarshalIndent(map[string]any{"apps": out, "app_order": st.AppOrder, "core_overrides": st.CoreOverrides}, "", "  ")
	return append(raw, '\n')
}

// PickUSB chooses the drive a backup goes to: wanted when it is one of volumes (or inside one), else the first.
// Nothing outside the mounted removable drives is ever written.
func PickUSB(volumes []string, wanted string) (string, error) {
	wanted = strings.TrimSpace(wanted)
	if wanted == "" {
		if len(volumes) == 0 {
			return "", &StepError{Code: "no_usb"}
		}
		return volumes[0], nil
	}
	w := filepath.Clean(wanted)
	for _, v := range volumes {
		v = filepath.Clean(v)
		if w == v || strings.HasPrefix(w, v+string(filepath.Separator)) {
			return w, nil
		}
	}
	return "", &StepError{Code: "not_allowed", Detail: "solo se escribe en un USB conectado"}
}

// RunBackup writes a backup into usbRoot/AegisBackup/<date>/ and returns what it holds.
func RunBackup(c BackupConfig, usbRoot string) (BackupResult, error) {
	var res BackupResult
	if info, err := os.Stat(usbRoot); err != nil || !info.IsDir() {
		return res, &StepError{Code: "no_usb", Detail: usbRoot}
	}
	files, skipped := c.collect()
	res.Skipped = skipped
	if len(files) == 0 {
		return res, &StepError{Code: "nothing_to_backup"}
	}
	var total int64 = 64 << 10 // apps_list.json and the manifest
	for _, f := range files {
		total += f.size
	}
	if err := CheckSpace(usbRoot, total); err != nil {
		return res, err
	}
	parent := filepath.Join(usbRoot, BackupDirName)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return res, classify(err, "no se pudo crear "+BackupDirName)
	}
	base := c.now().Format("20060102-150405")
	name := base
	for i := 2; ; i++ {
		_, e1 := os.Stat(filepath.Join(parent, name))
		_, e2 := os.Stat(filepath.Join(parent, name+".part"))
		if e1 != nil && e2 != nil {
			break
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
	part := filepath.Join(parent, name+".part")
	if err := os.MkdirAll(part, 0o755); err != nil {
		return res, classify(err, "no se pudo escribir en el USB")
	}
	fail := func(err error) (BackupResult, error) {
		_ = os.RemoveAll(part)
		return res, err
	}
	m := BackupManifest{Format: BackupFormat, Kind: backupKind, Created: c.now().UTC().Format(time.RFC3339), AegisVersion: c.Version}
	var done int64
	pw := &countWriter{n: &done, total: total, fn: c.Progress}
	for _, f := range files {
		n, sum, err := copyHash(f.disk, filepath.Join(part, filepath.FromSlash(f.rel)), "", pw)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				// A save that disappeared while the backup ran (the game deleted it): not a reason to stop.
				res.Skipped = append(res.Skipped, f.rel+": ya no existe")
				continue
			}
			return fail(classify(err, f.rel))
		}
		m.Files = append(m.Files, BackupFile{Path: f.rel, Size: n, SHA256: sum})
		m.TotalBytes += n
	}
	if len(m.Files) == 0 {
		return fail(&StepError{Code: "nothing_to_backup"})
	}
	list := appsList(c.StatePath)
	lp := filepath.Join(part, infoRoot, "apps_list.json")
	if err := os.MkdirAll(filepath.Dir(lp), 0o755); err != nil {
		return fail(classify(err, "info"))
	}
	if err := os.WriteFile(lp, list, 0o644); err != nil {
		return fail(classify(err, "apps_list.json"))
	}
	ls := sha256.Sum256(list)
	m.Files = append(m.Files, BackupFile{Path: infoRoot + "/apps_list.json", Size: int64(len(list)), SHA256: hex.EncodeToString(ls[:])})
	m.TotalBytes += int64(len(list))
	if err := writeManifest(part, m); err != nil {
		return fail(classify(err, manifestName))
	}
	final := filepath.Join(parent, name)
	if err := renameRetry(part, final); err != nil {
		return fail(classify(err, "cerrar el respaldo"))
	}
	res.Dir, res.Name, res.Files, res.Bytes = final, name, len(m.Files), m.TotalBytes
	return res, nil
}

// BackupInfo is one backup found on a drive (or an undo copy), read from its manifest without checking the files.
type BackupInfo struct {
	Dir     string `json:"dir"`
	Name    string `json:"name"`
	Volume  string `json:"volume"`
	Kind    string `json:"kind"` // "usb" or "undo"
	Created string `json:"created,omitempty"`
	Files   int    `json:"files"`
	Bytes   int64  `json:"bytes"`
	Version string `json:"aegis_version,omitempty"`
	Note    string `json:"note,omitempty"`
	Valid   bool   `json:"valid"`
	Problem string `json:"problem,omitempty"`
}

func listIn(parent, volume, kind string) []BackupInfo {
	ents, err := os.ReadDir(parent)
	if err != nil {
		return nil
	}
	var out []BackupInfo
	for _, e := range ents {
		if !e.IsDir() || strings.HasSuffix(e.Name(), ".part") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		bi := BackupInfo{Dir: filepath.Join(parent, e.Name()), Name: e.Name(), Volume: volume, Kind: kind}
		m, merr := readManifest(bi.Dir)
		if merr != nil {
			bi.Problem = merr.Error()
		} else {
			bi.Valid, bi.Created, bi.Files, bi.Bytes, bi.Version, bi.Note = true, m.Created, len(m.Files), m.TotalBytes, m.AegisVersion, m.Note
		}
		out = append(out, bi)
	}
	return out
}

// ListBackups finds the backups on the given drives plus the undo copies in undoDir, newest first.
func ListBackups(volumes []string, undoDir string) []BackupInfo {
	var out []BackupInfo
	for _, v := range volumes {
		out = append(out, listIn(filepath.Join(v, BackupDirName), v, "usb")...)
	}
	if undoDir != "" {
		out = append(out, listIn(undoDir, undoDir, "undo")...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out
}

type planEntry struct {
	f      BackupFile
	src    string
	dst    string
	root   *BackupRoot
	exists bool
	same   bool
	size   int64 // size of the file now on disk
}

// RestorePlan says what a restore would do. It is the answer of PlanRestore (the backup is verified by then).
type RestorePlan struct {
	Dir          string   `json:"dir"`
	Name         string   `json:"name"`
	Created      string   `json:"created,omitempty"`
	Files        int      `json:"files"`
	Bytes        int64    `json:"bytes"`
	Replace      int      `json:"replace"` // files that exist now with other content
	Add          int      `json:"add"`     // files that do not exist now
	Same         int      `json:"same"`    // files already identical
	ReplaceBytes int64    `json:"replace_bytes"`
	Examples     []string `json:"examples,omitempty"` // up to 8 files that would be replaced
	Skipped      []string `json:"skipped,omitempty"`  // entries this device cannot restore
	// PinChange is "on" or "off" when the restored state.json would turn the PIN requirement on or off, else "".
	PinChange   string `json:"pin_change,omitempty"`
	entries     []planEntry
	manifestSum string
}

// PlanRestore verifies every file of the backup in dir against its SHA-256 and lists what a restore would change.
// It changes nothing. A damaged or incomplete backup is refused as a whole (bad_checksum, missing_file).
func PlanRestore(c BackupConfig, dir string) (*RestorePlan, error) {
	m, err := readManifest(dir)
	if err != nil {
		return nil, err
	}
	var total int64
	for _, f := range m.Files {
		total += f.Size
	}
	var done int64
	pw := &countWriter{n: &done, total: total, fn: c.Progress}
	p := &RestorePlan{Dir: dir, Name: filepath.Base(dir), Created: m.Created, Files: len(m.Files), Bytes: m.TotalBytes}
	for _, f := range m.Files {
		rel, ok := cleanRel(f.Path)
		if !ok {
			return nil, &StepError{Code: "bad_backup", Detail: "ruta no permitida: " + f.Path}
		}
		src := filepath.Join(dir, filepath.FromSlash(rel))
		info, serr := os.Stat(src)
		if serr != nil || !info.Mode().IsRegular() {
			return nil, &StepError{Code: "missing_file", Detail: rel}
		}
		if info.Size() != f.Size {
			return nil, &StepError{Code: "bad_checksum", Detail: rel}
		}
		sum, herr := hashFile(src, pw)
		if herr != nil {
			return nil, classify(herr, rel)
		}
		if !strings.EqualFold(sum, f.SHA256) {
			return nil, &StepError{Code: "bad_checksum", Detail: rel}
		}
		rootName, sub, _ := strings.Cut(rel, "/")
		if rootName == infoRoot {
			continue
		}
		root := c.root(rootName)
		if root == nil || sub == "" {
			p.Skipped = append(p.Skipped, rel)
			continue
		}
		if len(root.Only) > 0 {
			allowed := false
			for _, n := range root.Only {
				if n == sub {
					allowed = true
				}
			}
			if !allowed {
				p.Skipped = append(p.Skipped, rel)
				continue
			}
		}
		dst := filepath.Join(root.Dir, filepath.FromSlash(sub))
		if r, rerr := filepath.Rel(root.Dir, dst); rerr != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			return nil, &StepError{Code: "bad_backup", Detail: "ruta no permitida: " + f.Path}
		}
		e := planEntry{f: f, src: src, dst: dst, root: root}
		if di, derr := os.Stat(dst); derr == nil && di.Mode().IsRegular() {
			e.exists, e.size = true, di.Size()
			if di.Size() == f.Size {
				if dsum, herr := hashFile(dst, nil); herr == nil && strings.EqualFold(dsum, f.SHA256) {
					e.same = true
				}
			}
		}
		switch {
		case e.same:
			p.Same++
		case e.exists:
			p.Replace++
			p.ReplaceBytes += e.size
			if len(p.Examples) < 8 {
				p.Examples = append(p.Examples, rel)
			}
		default:
			p.Add++
		}
		p.entries = append(p.entries, e)
	}
	if len(p.entries) == 0 {
		return nil, &StepError{Code: "nothing_to_restore"}
	}
	p.PinChange = pinChange(c, p)
	if raw, rerr := os.ReadFile(filepath.Join(dir, manifestName)); rerr == nil {
		s := sha256.Sum256(raw)
		p.manifestSum = hex.EncodeToString(s[:])
	}
	return p, nil
}

// RestoreResult summarizes one restore.
type RestoreResult struct {
	Restored int    `json:"restored"` // files written
	Replaced int    `json:"replaced"`
	Added    int    `json:"added"`
	Same     int    `json:"same"`
	UndoDir  string `json:"undo_dir,omitempty"`
}

// ApplyRestore puts the files of a verified plan on the disk. Before it replaces anything it copies the files it will
// replace to UndoDir/<date> (a backup of its own). Each file is checked again while it is copied. If any step fails,
// every file already written is put back and nothing is left half done. The plan must come from PlanRestore.
func ApplyRestore(c BackupConfig, p *RestorePlan) (RestoreResult, error) {
	var res RestoreResult
	if p == nil || len(p.entries) == 0 {
		return res, &StepError{Code: "nothing_to_restore"}
	}
	if raw, err := os.ReadFile(filepath.Join(p.Dir, manifestName)); err != nil {
		return res, &StepError{Code: "no_usb", Detail: "el respaldo ya no esta"}
	} else if s := sha256.Sum256(raw); hex.EncodeToString(s[:]) != p.manifestSum {
		return res, &StepError{Code: "bad_backup", Detail: "el respaldo cambio despues de revisarlo"}
	}
	// The plan may be old: a file may have appeared (or gone) since PlanRestore. Look again, so the undo copy is complete.
	for i := range p.entries {
		e := &p.entries[i]
		if e.same {
			continue
		}
		e.exists, e.size = false, 0
		if di, derr := os.Lstat(e.dst); derr == nil && di.Mode().IsRegular() {
			e.exists, e.size = true, di.Size()
		}
	}
	// Space: each destination disk takes the new files (written beside the old ones before the swap); the undo disk
	// takes a copy of what is replaced.
	perRoot := map[string]int64{}
	var undoNeed int64
	hasExisting := false
	for _, e := range p.entries {
		if e.same {
			continue
		}
		perRoot[e.root.Dir] += e.f.Size
		if e.exists {
			undoNeed += e.size
			hasExisting = true
		}
	}
	undoCounted := false
	for dir, need := range perRoot {
		// The undo copy lands on the same disk as this folder: both must fit together.
		if hasExisting && !undoCounted && c.UndoDir != "" && sameDisk(dir, c.UndoDir) {
			need += undoNeed
			undoCounted = true
		}
		if err := CheckSpace(dir, need); err != nil {
			return res, err
		}
	}
	var undoPath string
	var undoM BackupManifest
	if hasExisting {
		if c.UndoDir == "" {
			return res, &StepError{Code: "io_error", Detail: "sin carpeta para la copia de seguridad"}
		}
		if !undoCounted {
			if err := CheckSpace(c.UndoDir, undoNeed); err != nil {
				return res, err
			}
		}
		base := c.now().Format("20060102-150405")
		undoPath = filepath.Join(c.UndoDir, base)
		for i := 2; ; i++ {
			if _, err := os.Stat(undoPath); err != nil {
				break
			}
			undoPath = filepath.Join(c.UndoDir, fmt.Sprintf("%s-%d", base, i))
		}
		undoM = BackupManifest{Format: BackupFormat, Kind: backupKind, Created: c.now().UTC().Format(time.RFC3339), AegisVersion: c.Version,
			Note: "copia antes de restaurar " + p.Name}
		for _, e := range p.entries {
			if e.same || !e.exists {
				continue
			}
			rel := e.root.Name + "/" + filepath.ToSlash(mustRel(e.root.Dir, e.dst))
			n, sum, err := copyHash(e.dst, filepath.Join(undoPath, filepath.FromSlash(rel)), "", nil)
			if err != nil {
				_ = os.RemoveAll(undoPath)
				return res, classify(err, "copia de seguridad de "+rel)
			}
			undoM.Files = append(undoM.Files, BackupFile{Path: rel, Size: n, SHA256: sum})
			undoM.TotalBytes += n
		}
		if err := writeManifest(undoPath, undoM); err != nil {
			_ = os.RemoveAll(undoPath)
			return res, classify(err, "copia de seguridad")
		}
	}
	var total int64
	for _, e := range p.entries {
		if !e.same {
			total += e.f.Size
		}
	}
	var done int64
	pw := &countWriter{n: &done, total: total, fn: c.Progress}
	var applied []planEntry
	rollback := func() {
		for i := len(applied) - 1; i >= 0; i-- {
			e := applied[i]
			if !e.exists {
				_ = os.Remove(e.dst)
				continue
			}
			rel := e.root.Name + "/" + filepath.ToSlash(mustRel(e.root.Dir, e.dst))
			_, _, _ = copyHash(filepath.Join(undoPath, filepath.FromSlash(rel)), e.dst, "", nil)
		}
		InvalidateCache()
	}
	for _, e := range p.entries {
		if e.same {
			res.Same++
			continue
		}
		if _, _, err := copyHash(e.src, e.dst, e.f.SHA256, pw); err != nil {
			rollback()
			return res, classify(err, filepath.Base(e.dst))
		}
		applied = append(applied, e)
		if e.exists {
			res.Replaced++
		} else {
			res.Added++
		}
	}
	res.Restored = len(applied)
	res.UndoDir = undoPath
	InvalidateCache()
	pruneUndo(c.UndoDir)
	return res, nil
}

func mustRel(base, p string) string {
	r, err := filepath.Rel(base, p)
	if err != nil {
		return filepath.Base(p)
	}
	return r
}

// pruneUndo keeps the newest few undo copies so the data disk does not fill with old ones.
func pruneUndo(dir string) {
	if dir == "" {
		return
	}
	infos := listIn(dir, dir, "undo")
	sort.Slice(infos, func(i, j int) bool { return infos[i].Name > infos[j].Name })
	for i := keepUndoCopys; i < len(infos); i++ {
		_ = os.RemoveAll(infos[i].Dir)
	}
}

// InvalidateCache makes Load read state.json again (call it after a file was replaced behind SaveAtomic's back).
func InvalidateCache() {
	stateCache.mu.Lock()
	stateCache.ok = false
	stateCache.mu.Unlock()
}

// pinChange says "on"/"off" when restoring state.json from the backup would change require_pin, else "".
func pinChange(c BackupConfig, p *RestorePlan) string {
	for _, e := range p.entries {
		if e.same || e.dst != c.StatePath {
			continue
		}
		raw, err := os.ReadFile(e.src)
		var b struct {
			RequirePIN bool `json:"require_pin"`
		}
		if err != nil || json.Unmarshal(raw, &b) != nil {
			return ""
		}
		now := Load(c.StatePath).RequirePIN
		switch {
		case b.RequirePIN && !now:
			return "on"
		case !b.RequirePIN && now:
			return "off"
		}
	}
	return ""
}

// DiskFullError turns "disk full" (ENOSPC) and "file too big for this file system" (EFBIG, a FAT32 limit of 4 GB)
// into a no_space StepError with a plain text. Any other error gives nil.
func DiskFullError(err error, what string) *StepError {
	switch {
	case errors.Is(err, syscall.ENOSPC):
		return &StepError{Code: "no_space", Detail: what}
	case errors.Is(err, syscall.EFBIG):
		return &StepError{Code: "no_space", Detail: "un archivo es muy grande para FAT32 (maximo 4 GB), usa exFAT o NTFS: " + what}
	}
	return nil
}

// renameRetry is os.Rename with a few short retries on Windows, where a virus scanner or an open handle can hold a
// file for a moment. shortcut: on Linux (the real target) one try is enough.
func renameRetry(oldp, newp string) error {
	err := os.Rename(oldp, newp)
	for i := 0; i < 8 && err != nil && runtime.GOOS == "windows"; i++ {
		time.Sleep(25 * time.Millisecond)
		err = os.Rename(oldp, newp)
	}
	return err
}
