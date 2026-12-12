package state

import (
	"fmt"
	"os"
	"path/filepath"
)

// StepError is a failure the TV can explain in plain words. Code is stable ("no_space", "bad_checksum", ...);
// Detail is for the log and for the screen (a file name, a number). Need and Free are bytes when the code is no_space.
type StepError struct {
	Code   string
	Detail string
	Need   int64
	Free   int64
}

func (e *StepError) Error() string {
	if e.Detail == "" {
		return e.Code
	}
	return e.Code + ": " + e.Detail
}

// ErrCode returns the Code of a StepError, or "" for any other error.
func ErrCode(err error) string {
	if se, ok := err.(*StepError); ok {
		return se.Code
	}
	return ""
}

// FreeBytes returns the free space of the disk that holds path. Tests replace it.
// shortcut: where the system cannot tell (not Linux), CheckSpace lets the work go on; upgrade if Aegis ever runs elsewhere.
var FreeBytes = freeBytesOS

const minMargin = 16 << 20

// WithMargin is need plus a safety margin: 10 percent, at least 16 MB (file systems keep some space for themselves).
func WithMargin(need int64) int64 {
	m := need / 10
	if m < minMargin {
		m = minMargin
	}
	return need + m
}

// CheckSpace fails with a no_space StepError when the disk that holds dir cannot take need bytes plus the margin.
// dir may not exist yet: the nearest folder above it is measured.
func CheckSpace(dir string, need int64) error {
	if need <= 0 {
		return nil
	}
	probe := filepath.Clean(dir)
	for {
		if _, err := os.Stat(probe); err == nil {
			break
		}
		up := filepath.Dir(probe)
		if up == probe {
			return nil
		}
		probe = up
	}
	free, err := FreeBytes(probe)
	if err != nil {
		return nil
	}
	want := WithMargin(need)
	if int64(free) < want {
		return &StepError{Code: "no_space", Detail: fmt.Sprintf("hacen falta %d MB y hay %d MB", (want+(1<<20)-1)>>20, int64(free)>>20), Need: want, Free: int64(free)}
	}
	return nil
}
