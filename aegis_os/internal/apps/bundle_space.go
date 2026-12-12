package apps

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"aegis/internal/arcade"
	"aegis/internal/state"
)

// workBase is the folder a bundle is unpacked in. /tmp is RAM on Tiny Core, so this is always on the data disk:
// next to the arcade data when there is a repository, else in the data folder of the state file.
func workBase(repo *arcade.Repository, statePath string) (string, error) {
	cands := []string{}
	if repo != nil && repo.BaseDir != "" {
		cands = append(cands, repo.BaseDir)
	}
	cands = append(cands, dataDirFor(statePath))
	var last error
	for _, c := range cands {
		if err := os.MkdirAll(c, 0o755); err == nil {
			return c, nil
		} else {
			last = err
		}
	}
	return "", &state.StepError{Code: "io_error", Detail: "no hay carpeta en el disco para desempaquetar: " + last.Error()}
}

// zipUnpackedSize adds up the unpacked sizes the zip announces (0 when it cannot be read: the unpacker still has its own limit).
func zipUnpackedSize(zipPath string) int64 {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return 0
	}
	defer zr.Close()
	var n int64
	for _, f := range zr.File {
		n += int64(f.UncompressedSize64)
	}
	return n
}

func dirBytes(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, ierr := d.Info(); ierr == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

// checkBundleRoom fails with a no_space error when the disks that take the bundle's files cannot hold them.
// ROMs, BIOS and covers go next to the arcade data; apps, wallpapers and pad settings go to the data folder.
func checkBundleRoom(rootDir string, man BundleManifest, parts importParts, statePath string, repo *arcade.Repository) error {
	rel := func(v, def string) string {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
		return def
	}
	var data, sys int64
	if parts.Data {
		for _, sub := range []string{rel(man.BiosDir, "bios"), rel(man.CoversDir, "covers"), rel(man.RomsDir, "roms")} {
			if d, ok := arcade.SafeJoin(rootDir, sub); ok {
				data += dirBytes(d)
			}
		}
	}
	if parts.Apps {
		sys += dirBytes(filepath.Join(rootDir, "apps"))
	}
	if parts.Config {
		sys += dirBytes(filepath.Join(rootDir, "wallpapers")) + dirBytes(filepath.Join(rootDir, "settings"))
	}
	if data > 0 && repo != nil && repo.BaseDir != "" {
		if err := state.CheckSpace(repo.BaseDir, data); err != nil {
			return err
		}
	}
	if sys > 0 {
		if err := state.CheckSpace(dataDirFor(statePath), sys); err != nil {
			return err
		}
		if parts.Apps {
			if err := state.CheckSpace(tceDir(), sys); err != nil {
				return err
			}
		}
	}
	return nil
}

func hashFileSHA(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
