package system

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"aegis/internal/diag"
)

const (
	logsMinLines = 10
	logsMaxLines = 200
	logsMaxLine  = 300       // characters kept of one line
	logsTailRead = 128 << 10 // bytes read from the end of a file
)

// pinWord hides "PIN 1234" written without a colon or equals sign.
var pinWord = regexp.MustCompile(`(?i)\bpin\b\s+\d{3,8}`)

// hexKey hides long hexadecimal strings (raw Wi-Fi keys, tokens) that carry no "psk=" label.

var hexKey = regexp.MustCompile(`\b[0-9A-Fa-f]{40,}\b`)

// LogSources are the names the TV may ask for.
var LogSources = []string{"aegisd", "ui", "kernel"}

func (s *Sys) logFile(source string) string {
	switch source {
	case "aegisd":
		return filepath.Join(s.TmpDir, "aegisd.log")
	case "ui":
		return filepath.Join(s.TmpDir, "aegis_ui.log")
	}
	return ""
}

// CleanLogLine hides secrets (PINs, Wi-Fi keys, tokens), drops control characters and cuts a very long line.
func CleanLogLine(line string) string {
	line = diag.Redact(line)
	line = pinWord.ReplaceAllString(line, "PIN ****")
	line = hexKey.ReplaceAllString(line, "****")
	line = strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, line)
	if r := []rune(line); len(r) > logsMaxLine {
		line = string(r[:logsMaxLine]) + "..."
	}
	return line
}

// ClampLines keeps the count between 10 and 200 (0 or less means 50).
func ClampLines(n int) int {
	if n <= 0 {
		return 50
	}
	if n < logsMinLines {
		return logsMinLines
	}
	if n > logsMaxLines {
		return logsMaxLines
	}
	return n
}

func tailLines(text string, n int) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	all := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(all) == 1 && all[0] == "" {
		return []string{}
	}
	if len(all) > n {
		all = all[len(all)-n:]
	}
	return all
}

func readTail(path string, max int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > max {
		if _, err := f.Seek(-max, io.SeekEnd); err != nil {
			return "", err
		}
	}
	b, err := io.ReadAll(f)
	return string(b), err
}

// Logs returns the last lines of a log, already cleaned. Errors: invalid_source, not_available (no such log or
// no dmesg).
func (s *Sys) Logs(source string, lines int) ([]string, error) {
	n := ClampLines(lines)
	var text string
	switch source {
	case "aegisd", "ui":
		t, err := readTail(s.logFile(source), logsTailRead)
		if err != nil {
			if os.IsNotExist(err) {
				return []string{}, nil // nothing written yet
			}
			return []string{}, ErrNotAvailable
		}
		text = t
	case "kernel":
		dm, err := s.Run.LookPath("dmesg")
		if err != nil {
			return []string{}, ErrNotAvailable
		}
		out, err := s.Run.Run(4*time.Second, dm)
		if err != nil && strings.TrimSpace(out) == "" { // dmesg may be closed to normal users: try as root
			out, err = s.priv(4*time.Second, dm)
		}
		if err != nil && strings.TrimSpace(out) == "" {
			return []string{}, ErrNotAvailable
		}
		text = out
	default:
		return []string{}, errors.New("invalid_source")
	}
	got := tailLines(text, n)
	for i := range got {
		got[i] = CleanLogLine(got[i])
	}
	return got, nil
}
