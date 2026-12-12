package apps

import (
	"aegis/internal/state"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var errTceMissing = errors.New("tce_load_not_available")

// runTceLoad runs tce-load with a timeout. Tests replace it.
var runTceLoad = func(args ...string) error {
	p, err := exec.LookPath("tce-load")
	if err != nil {
		return errTceMissing
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	return exec.CommandContext(ctx, p, args...).Run()
}

// tceDir returns the Tiny Core extensions folder (the one holding optional/ and onboot.lst).
func tceDir() string {
	if v := os.Getenv("AEGIS_TCEDIR"); v != "" {
		return v
	}
	if target, err := os.Readlink("/etc/sysconfig/tcedir"); err == nil && target != "" {
		return target
	}
	return "/mnt/sda1/tce"
}

// appendOnBoot adds pkg.tcz to tcedir/onboot.lst so the extension loads again after a reboot.
func appendOnBoot(tcedir, pkg string) error {
	line := strings.TrimSuffix(pkg, ".tcz") + ".tcz"
	p := filepath.Join(tcedir, "onboot.lst")
	raw, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, l := range strings.Split(string(raw), "\n") {
		if t := strings.TrimSpace(l); t == line || t == strings.TrimSuffix(line, ".tcz") {
			return nil
		}
	}
	text := string(raw)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	text += line + "\n"
	if err := os.MkdirAll(tcedir, 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// verifyTczMD5 checks name.tcz against name.tcz.md5.txt when that file sits next to it.
func verifyTczMD5(tcz string) error {
	raw, err := os.ReadFile(tcz + ".md5.txt")
	if err != nil {
		return nil
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return nil
	}
	f, err := os.Open(tcz)
	if err != nil {
		return err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), fields[0]) {
		return fmt.Errorf("tcz_md5_mismatch: %s esta danado o incompleto", filepath.Base(tcz))
	}
	return nil
}

// stageTcz copies a .tcz that ships inside a bundle (with its .dep, .md5.txt and any dependency .tcz found beside it)
// into tcedir/optional so tce-load can install it without internet.
func stageTcz(srcTcz, tcedir string) error {
	optional := filepath.Join(tcedir, "optional")
	if err := os.MkdirAll(optional, 0o755); err != nil {
		return err
	}
	visited := map[string]bool{}
	var stage func(tcz string, depth int) error
	stage = func(tcz string, depth int) error {
		name := filepath.Base(tcz)
		if visited[name] || depth > 8 {
			return nil
		}
		visited[name] = true
		if err := verifyTczMD5(tcz); err != nil {
			return err
		}
		for _, suffix := range []string{"", ".dep", ".md5.txt"} {
			src := tcz + suffix
			if _, err := os.Stat(src); err != nil {
				if suffix == "" {
					return err
				}
				continue
			}
			if err := copyFileExact(src, filepath.Join(optional, name+suffix)); err != nil {
				return err
			}
		}
		if dep, err := os.ReadFile(tcz + ".dep"); err == nil {
			for _, l := range strings.Split(string(dep), "\n") {
				d := strings.TrimSpace(l)
				if d == "" {
					continue
				}
				d = strings.TrimSuffix(d, ".tcz") + ".tcz"
				cand := filepath.Join(filepath.Dir(tcz), d)
				if _, err := os.Stat(cand); err == nil {
					if err := stage(cand, depth+1); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	return stage(srcTcz, 0)
}

// installTcz loads pkg from the local extensions folder first, then from the internet, and records it in
// onboot.lst. A warning (not an error) is returned when the app works now but may not survive a reboot.
func installTcz(pkg string) (warning string, err error) {
	if err := runTceLoad("-i", pkg); err != nil {
		if errors.Is(err, errTceMissing) {
			return "", err
		}
		// The size is not known before the download: at least ask for the safety margin, so a full disk says no_space.
		if serr := state.CheckSpace(tceDir(), 1); serr != nil {
			return "", serr
		}
		if nerr := runTceLoad("-wi", pkg); nerr != nil {
			return "", fmt.Errorf("necesita_internet: %s no esta en el disco ni en el paquete, y no se pudo bajar (%v)", pkg, nerr)
		}
	}
	if oerr := appendOnBoot(tceDir(), pkg); oerr != nil {
		warning = fmt.Sprintf("%s se instalo pero no se pudo guardar para el proximo arranque (%v)", pkg, oerr)
	}
	return warning, nil
}

// lookPath is exec.LookPath; tests replace it.
var lookPath = exec.LookPath
