package arcade

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	mib = int64(1024 * 1024)
	// maxExtractBytes is the absolute ceiling for one archive extraction.
	maxExtractBytes = 32 * 1024 * mib
	// workDirMarginMB is extra free space required on top of the estimated extracted size.
	workDirMarginMB = int64(128)
	// staleWorkDirAge is how old an abandoned work folder must be before it is removed.
	staleWorkDirAge = 6 * time.Hour
	workDirPrefix   = ".aegis_work_"
)

// SafeJoin joins an archive entry name to dst and refuses anything that would land outside dst
// (absolute paths, "..", drive letters). The check compares whole path segments, so /tmp/x never matches /tmp/xyz.
func SafeJoin(dst, name string) (string, bool) {
	slashed := strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(slashed, "/") {
		return "", false
	}
	rel := filepath.Clean(filepath.FromSlash(slashed))
	if rel == "." || filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" {
		return "", false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	cleanDst := filepath.Clean(dst)
	out := filepath.Join(cleanDst, rel)
	if out != cleanDst && !strings.HasPrefix(out, cleanDst+string(filepath.Separator)) {
		return "", false
	}
	return out, true
}

// ExtractZip extracts zipPath into dstDir with path checks, a size budget and visible errors.
func ExtractZip(zipPath, dstDir string) error {
	return extractZipArchive(zipPath, dstDir)
}

// defaultExtractBudget returns how many bytes may be written into dir: free space minus a margin, capped.
func defaultExtractBudget(dir string) int64 {
	budget := freeMBForPath(dir)*mib - workDirMarginMB*mib
	if budget > maxExtractBytes {
		budget = maxExtractBytes
	}
	if budget < 0 {
		budget = 0
	}
	return budget
}

// extractZipLimited extracts every safe entry of zipPath into dstDir and never writes more than maxBytes.
// Entries that fail are counted and reported at the end; a size overrun aborts at once (zip bomb guard).
func extractZipLimited(zipPath, dstDir string, maxBytes int64) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	var declared uint64
	for _, f := range r.File {
		declared += f.UncompressedSize64
	}
	if declared > uint64(maxBytes) {
		return fmt.Errorf("espacio_insuficiente: el archivo necesita ~%d MB y solo caben ~%d MB", declared/uint64(mib)+1, maxBytes/mib)
	}

	failed := 0
	firstErr := ""
	noteFail := func(name string, err error) {
		failed++
		if firstErr == "" {
			firstErr = name + ": " + err.Error()
		}
	}
	remaining := maxBytes
	for _, f := range r.File {
		outPath, ok := SafeJoin(dstDir, f.Name)
		if !ok {
			continue
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(outPath, 0o755); err != nil {
				noteFail(f.Name, err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			noteFail(f.Name, err)
			continue
		}
		rc, err := f.Open()
		if err != nil {
			noteFail(f.Name, err)
			continue
		}
		outF, err := os.Create(outPath)
		if err != nil {
			_ = rc.Close()
			noteFail(f.Name, err)
			continue
		}
		n, cerr := io.Copy(outF, io.LimitReader(rc, remaining+1))
		if e := outF.Close(); cerr == nil {
			cerr = e
		}
		_ = rc.Close()
		remaining -= n
		if remaining < 0 {
			_ = os.Remove(outPath)
			return fmt.Errorf("archivo_sospechoso: %s supera el tamano declarado o el espacio permitido", f.Name)
		}
		if cerr != nil {
			_ = os.Remove(outPath)
			noteFail(f.Name, cerr)
			continue
		}
		if !f.Modified.IsZero() {
			_ = os.Chtimes(outPath, f.Modified, f.Modified)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d de %d archivos no se pudieron extraer (primer error: %s)", failed, len(r.File), firstErr)
	}
	return nil
}

// estimateExtractMB guesses how much space extracting path needs: exact for zip, 3x the size otherwise.
func estimateExtractMB(path string) int64 {
	if strings.HasSuffix(strings.ToLower(path), ".zip") {
		if r, err := zip.OpenReader(path); err == nil {
			var total uint64
			for _, f := range r.File {
				total += f.UncompressedSize64
			}
			_ = r.Close()
			return int64(total/uint64(mib)) + 1
		}
	}
	if st, err := os.Stat(path); err == nil {
		mb := st.Size() / mib * 3
		if mb < 64 {
			mb = 64
		}
		return mb
	}
	return 64
}

// pickWorkDir creates a scratch folder for unpacking. It prefers the destination disk (the next to the roms folder),
// because /tmp lives in RAM on Tiny Core, and falls back to the system temp only when it has plenty of space.
func pickWorkDir(destRomsRoot string, needMB int64, prefix string) (string, error) {
	need := needMB + workDirMarginMB
	if destRomsRoot != "" {
		base := filepath.Dir(destRomsRoot)
		cleanStaleWorkDirs(base)
		if info, err := os.Stat(base); err == nil && info.IsDir() && freeMBForPath(base) >= need {
			if dir, err := os.MkdirTemp(base, prefix+"*"); err == nil {
				return dir, nil
			}
		}
	}
	sysTmp := os.TempDir()
	if freeMBForPath(sysTmp) >= need+512 {
		if dir, err := os.MkdirTemp(sysTmp, strings.TrimPrefix(prefix, ".")+"*"); err == nil {
			return dir, nil
		}
	}
	return "", fmt.Errorf("espacio_insuficiente: se necesitan ~%d MB libres para descomprimir y el disco de destino no los tiene", need)
}

// cleanStaleWorkDirs removes unpack folders left behind by a crash or power loss.
func cleanStaleWorkDirs(base string) {
	ents, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, e := range ents {
		name := e.Name()
		if !e.IsDir() || !(strings.HasPrefix(name, workDirPrefix) || strings.HasPrefix(name, ".aegis_img_tmp_")) {
			continue
		}
		info, err := e.Info()
		if err != nil || time.Since(info.ModTime()) < staleWorkDirAge {
			continue
		}
		_ = os.RemoveAll(filepath.Join(base, name))
	}
}

// sameFileTimes reports whether two modification times match within the 2 s resolution of FAT.
func sameFileTimes(a, b time.Time) bool {
	d := a.Sub(b)
	if d < 0 {
		d = -d
	}
	return d <= 2*time.Second
}

var cmpBufPool = sync.Pool{New: func() any { b := make([]byte, 256*1024); return &b }}

// sameContent reports whether two files hold the same bytes.
func sameContent(a, b string) (bool, error) {
	fa, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer fa.Close()
	fb, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer fb.Close()
	if ia, err := fa.Stat(); err == nil {
		if ib, err := fb.Stat(); err == nil && ia.Size() != ib.Size() {
			return false, nil
		}
	}
	pa := cmpBufPool.Get().(*[]byte)
	pb := cmpBufPool.Get().(*[]byte)
	defer cmpBufPool.Put(pa)
	defer cmpBufPool.Put(pb)
	bufA, bufB := *pa, *pb
	for {
		na, ea := io.ReadFull(fa, bufA)
		nb, eb := io.ReadFull(fb, bufB)
		if na != nb || !bytes.Equal(bufA[:na], bufB[:nb]) {
			return false, nil
		}
		if ea != nil || eb != nil {
			if (ea == io.EOF || ea == io.ErrUnexpectedEOF) && (eb == io.EOF || eb == io.ErrUnexpectedEOF) {
				return true, nil
			}
			if ea != nil && ea != io.EOF && ea != io.ErrUnexpectedEOF {
				return false, ea
			}
			return false, eb
		}
	}
}

// readAtMost reads up to n bytes of path starting at off. Short files return what exists.
func readAtMost(path string, off int64, n int) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	buf := make([]byte, n)
	got, _ := f.ReadAt(buf, off)
	return buf[:got]
}

// sniffGenesis reports whether the file has the "SEGA" tag Mega Drive / Genesis ROMs carry at 0x100.
func sniffGenesis(path string) bool {
	return bytes.Contains(readAtMost(path, 0x100, 16), []byte("SEGA"))
}

// sniffMSX reports whether the file starts with the "AB" cartridge signature of MSX ROMs.
func sniffMSX(path string) bool {
	h := readAtMost(path, 0, 2)
	return len(h) == 2 && h[0] == 'A' && h[1] == 'B'
}

// isDiscExt is true for extensions of disc images that several consoles share (PS1, Sega CD, Saturn, Dreamcast, PC Engine CD).
func isDiscExt(ext string) bool {
	switch ext {
	case ".iso", ".cue", ".chd", ".m3u", ".ccd", ".mdf":
		return true
	}
	return false
}

// sniffISOSystem returns "ps1", "psp", "segacd", "saturn" or "dreamcast" from the disc header, or "" when unknown.
// It reads a plain 2048-byte-sector image and a raw 2352-byte-sector one (.bin).
func sniffISOSystem(path string) string {
	for _, off := range []int64{0, 16, 24} {
		head := readAtMost(path, off, 16)
		switch {
		case bytes.HasPrefix(head, []byte("SEGADISCSYSTEM")):
			return "segacd"
		case bytes.HasPrefix(head, []byte("SEGA SEGASATURN")):
			return "saturn"
		case bytes.HasPrefix(head, []byte("SEGA SEGAKATANA")):
			return "dreamcast"
		}
	}
	// System id of the ISO9660 volume descriptor: sector 16, 8 bytes in (plain 0x8008, raw mode1 0x9318, raw mode2 0x9320).
	for _, off := range []int64{0x8008, 0x9318, 0x9320} {
		sys := readAtMost(path, off, 16)
		switch {
		case bytes.HasPrefix(sys, []byte("PLAYSTATION")):
			return "ps1"
		case bytes.HasPrefix(sys, []byte("PSP GAME")):
			return "psp"
		}
	}
	return ""
}

// sniffDiscSystem tells the console of a disc file by its header. A .cue or .m3u is read through the first file it
// names. A .chd (compressed) and any unknown header return "": the caller must not guess.
func sniffDiscSystem(path string) string {
	dir := filepath.Dir(path)
	switch strings.ToLower(filepath.Ext(path)) {
	case ".iso":
		return sniffISOSystem(path)
	case ".chd":
		return sniffCHDSystem(path)
	case ".cue":
		for _, ref := range cueTrackFiles(path) {
			return sniffISOSystem(filepath.Join(dir, ref))
		}
	case ".m3u":
		for _, line := range strings.Split(string(readAtMost(path, 0, 8192)), "\n") {
			l := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
			if l == "" || strings.HasPrefix(l, "#") {
				continue
			}
			return sniffDiscSystem(filepath.Join(dir, filepath.FromSlash(strings.ReplaceAll(l, "\\", "/"))))
		}
	}
	return ""
}

// cueTrackFiles returns the single-segment file names a .cue sheet points to.
func cueTrackFiles(cuePath string) []string {
	raw := readAtMost(cuePath, 0, 64*1024)
	var refs []string
	for _, line := range strings.Split(string(raw), "\n") {
		l := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if len(l) < 6 || !strings.EqualFold(l[:5], "FILE ") {
			continue
		}
		rest := strings.TrimSpace(l[5:])
		var name string
		if strings.HasPrefix(rest, `"`) {
			if end := strings.Index(rest[1:], `"`); end >= 0 {
				name = rest[1 : 1+end]
			}
		} else if sp := strings.LastIndex(rest, " "); sp > 0 {
			name = rest[:sp]
		} else {
			name = rest
		}
		base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
		if base == "" || base == "." || base == ".." || base == "/" {
			continue
		}
		refs = append(refs, base)
	}
	return refs
}

// isCueTrack reports whether another .cue sheet in the same folder points to filePath (a disc track, not a cartridge).
func isCueTrack(filePath string) bool {
	dir := filepath.Dir(filePath)
	target := strings.ToLower(filepath.Base(filePath))
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	checked := 0
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".cue") {
			continue
		}
		if checked++; checked > 200 {
			break
		}
		for _, ref := range cueTrackFiles(filepath.Join(dir, e.Name())) {
			if strings.ToLower(ref) == target {
				return true
			}
		}
	}
	return false
}

// copyCueTracks copies every track file a .cue sheet references into dstDir and reports each problem through fail.
func copyCueTracks(cuePath, dstDir string, fail func(string, error)) {
	srcDir := filepath.Dir(cuePath)
	for _, ref := range cueTrackFiles(cuePath) {
		src := filepath.Join(srcDir, ref)
		info, err := os.Stat(src)
		if err != nil {
			fail(ref, fmt.Errorf("pista del .cue no encontrada: %w", err))
			continue
		}
		if info.IsDir() {
			continue
		}
		if _, cerr := copyFile(src, filepath.Join(dstDir, ref)); cerr != nil {
			fail(ref, cerr)
		}
	}
}

// fileSizeMB returns the size of path in whole MB (0 when it cannot be read).
func fileSizeMB(path string) int64 {
	if st, err := os.Stat(path); err == nil {
		return st.Size() / mib
	}
	return 0
}
