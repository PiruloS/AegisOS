// Package diag builds the "diagnostic" zip a user can send when something fails: logs, settings and a few
// system facts, with PINs and Wi-Fi passwords blanked out first.
package diag

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	maxFileBytes = 256 * 1024 // only the end of a big log is kept
	maxCmdBytes  = 256 * 1024
	cmdTimeout   = 4 * time.Second
)

// Source is a file copied into the zip under Name.
type Source struct {
	Name string
	Path string
}

// Cmd is a command whose output is saved under Name.
type Cmd struct {
	Name string
	Argv []string
}

// Options says what goes into the zip. Tests pass their own; DefaultOptions is the real device.
type Options struct {
	Files    []Source
	Commands []Cmd
	Version  string
	Now      func() time.Time
}

var redactions = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`(?i)(\bpin\b["']?\s*[:=]\s*["']?)\d{3,8}`), "${1}****"},
	{regexp.MustCompile(`(?i)(\b(?:psk|password|passwd|pass|secret|token)\b["']?\s*[:=]\s*)("[^"\r\n]*"|[^\s,}]+)`), `${1}"****"`},
	{regexp.MustCompile(`(?i)(wpa_passphrase\s+\S+\s+)\S+`), "${1}****"},
}

// Redact blanks PINs, Wi-Fi passwords and tokens in a text.
func Redact(s string) string {
	for _, r := range redactions {
		s = r.re.ReplaceAllString(s, r.repl)
	}
	return s
}

func tail(b []byte, max int) []byte {
	if len(b) <= max {
		return b
	}
	return append([]byte("[... cut: only the last part is kept ...]\n"), b[len(b)-max:]...)
}

func addText(zw *zip.Writer, name string, data []byte) error {
	w, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = w.Write([]byte(Redact(string(data))))
	return err
}

func runCmd(c Cmd) []byte {
	if len(c.Argv) == 0 {
		return []byte("empty command")
	}
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, c.Argv[0], c.Argv[1:]...).CombinedOutput()
	if err != nil {
		out = append(out, []byte(fmt.Sprintf("\n[error: %v]\n", err))...)
	}
	return tail(out, maxCmdBytes)
}

// Export writes the zip into dest (a folder, or a path ending in .zip) and returns the file path.
func Export(dest string, opts Options) (string, error) {
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	target := dest
	if !strings.HasSuffix(strings.ToLower(dest), ".zip") {
		if err := os.MkdirAll(dest, 0o755); err != nil {
			return "", err
		}
		target = filepath.Join(dest, "aegis_diag_"+now().Format("20060102_150405")+".zip")
	} else if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", err
	}
	tmp := target + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	zw := zip.NewWriter(f)
	fail := func(err error) (string, error) {
		_ = zw.Close()
		_ = f.Close()
		_ = os.Remove(tmp)
		return "", err
	}

	readme := fmt.Sprintf("Aegis OS diagnostic\nversion: %s\ntime: %s\nPINs and Wi-Fi passwords are blanked (****).\nSend this file when you ask for help.\n",
		opts.Version, now().Format(time.RFC3339))
	if err := addText(zw, "README.txt", []byte(readme)); err != nil {
		return fail(err)
	}
	for _, s := range opts.Files {
		fh, err := os.Open(s.Path)
		var data []byte
		if err != nil {
			data = []byte("not available: " + err.Error() + "\n")
		} else {
			// Keep only the end of a big log.
			if st, e := fh.Stat(); e == nil && st.Size() > maxFileBytes {
				_, _ = fh.Seek(st.Size()-maxFileBytes, io.SeekStart)
			}
			data, _ = io.ReadAll(io.LimitReader(fh, maxFileBytes+1))
			_ = fh.Close()
			if st, e := os.Stat(s.Path); e == nil && st.Size() > maxFileBytes {
				data = append([]byte("[... cut: only the last part is kept ...]\n"), data...)
			}
		}
		if err := addText(zw, "files/"+s.Name, data); err != nil {
			return fail(err)
		}
	}
	for _, c := range opts.Commands {
		if err := addText(zw, "cmd/"+c.Name+".txt", runCmd(c)); err != nil {
			return fail(err)
		}
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return target, nil
}

// DefaultOptions lists what the real device saves.
func DefaultOptions(statePath, version string) Options {
	return Options{
		Version: version,
		Files: []Source{
			{"state.json", statePath},
			{"aegisd.log", "/tmp/aegisd.log"},
			{"aegis_ui.log", "/tmp/aegis_ui.log"},
			{"xorg.log", "/tmp/xorg.log"},
			{"crash.log", filepath.Join(filepath.Dir(statePath), "crash.log")},
			{"xrandr.log", "/tmp/xrandr.log"},
			{"pipewire.log", "/tmp/pipewire.log"},
			{"meminfo", "/proc/meminfo"},
			{"cpuinfo", "/proc/cpuinfo"},
			{"cmdline", "/proc/cmdline"},
			{"input_devices", "/proc/bus/input/devices"},
		},
		Commands: []Cmd{
			{"uname", []string{"uname", "-a"}},
			{"free", []string{"free", "-m"}},
			{"df", []string{"df", "-h"}},
			{"ps", []string{"ps", "-o", "pid,user,rss,args"}},
			{"dmesg_tail", []string{"sh", "-c", "dmesg | tail -n 300"}},
			{"lsusb", []string{"lsusb"}},
			{"ip_addr", []string{"ip", "-brief", "addr"}},
			{"governor", []string{"sh", "-c", "cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor 2>&1; cat /proc/swaps"}},
		},
	}
}
