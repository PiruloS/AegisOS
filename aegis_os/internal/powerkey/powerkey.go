// Package powerkey watches the keyboard / ACPI power button (KEY_POWER) through /dev/input/event*.
// Tiny Core has no acpid, so without this nothing happens when the button is pressed.
// Everything touching the machine is a field, so tests use fakes.
package powerkey

import (
	"encoding/binary"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	evKey    = 1
	keyPower = 116
)

// eventSize is the size of struct input_event: a timeval (two longs), type, code (u16 each) and value (s32).
var eventSize = 2*(strconv.IntSize/8) + 8

// HasPowerKey reads the text of /sys/class/input/eventN/device/capabilities/key (hex words, most significant
// first, each word one unsigned long) and says whether KEY_POWER is in it.
func HasPowerKey(caps string) bool { return hasBit(caps, keyPower) }

func hasBit(caps string, bit int) bool {
	words := strings.Fields(caps)
	idx := len(words) - 1 - bit/strconv.IntSize
	if idx < 0 || idx >= len(words) {
		return false
	}
	v, err := strconv.ParseUint(words[idx], 16, 64)
	if err != nil {
		return false
	}
	return v>>(uint(bit%strconv.IntSize))&1 == 1
}

// Watcher opens every input device that has a power key and calls OnPress for each press (not release, not repeat).
type Watcher struct {
	SysDir   string // default /sys/class/input
	DevDir   string // default /dev/input
	Interval time.Duration
	OnPress  func()
	Open     func(path string) (io.ReadCloser, error) // default os.Open

	mu      sync.Mutex
	open    map[string]bool
	stopped chan struct{}
}

func (w *Watcher) defaults() {
	if w.SysDir == "" {
		w.SysDir = "/sys/class/input"
	}
	if w.DevDir == "" {
		w.DevDir = "/dev/input"
	}
	if w.Interval <= 0 {
		w.Interval = 5 * time.Second
	}
	if w.Open == nil {
		w.Open = func(p string) (io.ReadCloser, error) { return os.Open(p) }
	}
	if w.open == nil {
		w.open = map[string]bool{}
	}
}

// Count is how many power-key devices are being read now.
func (w *Watcher) Count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.open)
}

// Scan looks once for new devices (keyboards can be plugged in later). It returns how many it started reading.
func (w *Watcher) Scan() int {
	w.mu.Lock()
	w.defaults()
	w.mu.Unlock()
	dirs, _ := filepath.Glob(filepath.Join(w.SysDir, "event*"))
	started := 0
	for _, d := range dirs {
		name := filepath.Base(d)
		w.mu.Lock()
		have := w.open[name]
		w.mu.Unlock()
		if have {
			continue
		}
		caps, err := os.ReadFile(filepath.Join(d, "device", "capabilities", "key"))
		if err != nil || !HasPowerKey(string(caps)) {
			continue
		}
		rc, err := w.Open(path.Join(w.DevDir, name))
		if err != nil {
			continue // no permission or gone: try again at the next scan
		}
		w.mu.Lock()
		w.open[name] = true
		w.mu.Unlock()
		started++
		go func(name string, rc io.ReadCloser) {
			defer rc.Close()
			Decode(rc, w.OnPress)
			w.mu.Lock()
			delete(w.open, name)
			w.mu.Unlock()
		}(name, rc)
	}
	return started
}

// Run scans now and then every Interval until stop is closed.
func (w *Watcher) Run(stop <-chan struct{}) {
	w.mu.Lock()
	w.defaults()
	w.mu.Unlock()
	t := time.NewTicker(w.Interval)
	defer t.Stop()
	for {
		w.Scan()
		select {
		case <-stop:
			return
		case <-t.C:
		}
	}
}

// Decode reads input events until the reader ends and calls onPress for every KEY_POWER press (value 1).
func Decode(r io.Reader, onPress func()) {
	buf := make([]byte, eventSize)
	off := eventSize - 8
	for {
		if _, err := io.ReadFull(r, buf); err != nil {
			return
		}
		typ := binary.LittleEndian.Uint16(buf[off:])
		code := binary.LittleEndian.Uint16(buf[off+2:])
		val := int32(binary.LittleEndian.Uint32(buf[off+4:]))
		if typ == evKey && code == keyPower && val == 1 && onPress != nil {
			onPress()
		}
	}
}
