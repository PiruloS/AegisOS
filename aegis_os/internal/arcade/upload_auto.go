package arcade

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ErrNeedSystem means the file alone does not say which console it is for (a .zip, for example): the sender
// must choose the console and send it again.
var ErrNeedSystem = errors.New("need_system")

// maxAutoUpload limits one file sent from the phone (a CD image fits; a whole disk does not).
const maxAutoUpload = 4 << 30

// SaveUploadAuto stores a file sent without a console: it is written to a hidden folder first, then
// ClassifyFile (the same rules as the USB importer) says if it is a BIOS or a ROM of one console. Anything
// that cannot be told apart is removed and ErrNeedSystem is returned. It returns the saved name and console.
func (r *Repository) SaveUploadAuto(rawFilename string, src io.Reader) (string, string, int64, error) {
	safe := SanitizeFilename(rawFilename)
	if safe == "" {
		return "", "", 0, errors.New("invalid_filename")
	}
	inbox := filepath.Join(r.RomsDir(), ".incoming")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		return "", "", 0, err
	}
	tmp := filepath.Join(inbox, safe)
	f, err := os.Create(tmp)
	if err != nil {
		return "", "", 0, err
	}
	n, err := io.Copy(f, io.LimitReader(src, maxAutoUpload+1))
	closeErr := f.Close()
	fail := func(e error) (string, string, int64, error) {
		_ = os.Remove(tmp)
		return "", "", 0, e
	}
	switch {
	case err != nil:
		return fail(err)
	case closeErr != nil:
		return fail(closeErr)
	case n == 0:
		return fail(errors.New("empty_upload"))
	case n > maxAutoUpload:
		return fail(errors.New("file_too_big"))
	}
	kind, sys := ClassifyFile(tmp, "")
	var dstDir string
	switch {
	case kind == "bios":
		dstDir, sys = r.BiosDir(), "bios"
	case kind == "rom" && sys != "":
		if _, ok := GetSystemSpec(sys); !ok {
			return fail(ErrNeedSystem)
		}
		dstDir = filepath.Join(r.RomsDir(), sys)
	default:
		return fail(ErrNeedSystem)
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return fail(err)
	}
	if err := renameRetry(tmp, filepath.Join(dstDir, safe)); err != nil {
		return fail(err)
	}
	if strings.EqualFold(safe, "neogeo.zip") {
		_ = EnsureUniversalNeoGeoBios(filepath.Join(dstDir, safe), r.NeoGeoReplicaTargets()...)
	}
	r.InvalidateCache()
	return safe, sys, n, nil
}
