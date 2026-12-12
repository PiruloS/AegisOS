package powerkey

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func ev(typ, code uint16, val int32) []byte {
	b := make([]byte, eventSize)
	off := eventSize - 8
	binary.LittleEndian.PutUint16(b[off:], typ)
	binary.LittleEndian.PutUint16(b[off+2:], code)
	binary.LittleEndian.PutUint32(b[off+4:], uint32(val))
	return b
}

func TestDecodeOnlyPressOfPowerKey(t *testing.T) {
	var in []byte
	in = append(in, ev(1, 116, 1)...) // press
	in = append(in, ev(1, 116, 2)...) // repeat
	in = append(in, ev(1, 116, 0)...) // release
	in = append(in, ev(1, 30, 1)...)  // another key
	in = append(in, ev(0, 0, 0)...)   // sync
	in = append(in, ev(1, 116, 1)...) // second press
	n := 0
	Decode(bytes.NewReader(in), func() { n++ })
	if n != 2 {
		t.Fatalf("presses = %d, want 2", n)
	}
}

func TestHasPowerKey(t *testing.T) {
	// bit 116 lives in word 1 (64-bit longs) bit 52; build the text for this machine's long size.
	bits := strconv.IntSize
	words := make([]string, 4)
	for i := range words {
		words[i] = "0"
	}
	w := 116 / bits
	words[len(words)-1-w] = strconv.FormatUint(1<<uint(116%bits), 16)
	text := words[0] + " " + words[1] + " " + words[2] + " " + words[3]
	if !HasPowerKey(text) {
		t.Fatalf("bit not found in %q", text)
	}
	if HasPowerKey("0 0 0 0") || HasPowerKey("") || HasPowerKey("zz") {
		t.Fatal("false positive")
	}
}

type fakeDev struct{ io.Reader }

func (fakeDev) Close() error { return nil }

func TestScanOpensOnlyDevicesWithPowerKey(t *testing.T) {
	sys := t.TempDir()
	bits := strconv.IntSize
	good := "0 " + strconv.FormatUint(1<<uint(116%bits), 16)
	if bits == 32 {
		good = strconv.FormatUint(1<<uint(116%bits), 16) + " 0 0 0"
	} else {
		good = strconv.FormatUint(1<<uint(116%bits), 16) + " 0"
	}
	for name, caps := range map[string]string{"event0": good, "event1": "0 0"} {
		d := filepath.Join(sys, name, "device", "capabilities")
		_ = os.MkdirAll(d, 0o755)
		_ = os.WriteFile(filepath.Join(d, "key"), []byte(caps), 0o644)
	}
	var presses atomic.Int32
	var opened []string
	w := &Watcher{SysDir: sys, DevDir: "/dev/input", OnPress: func() { presses.Add(1) },
		Open: func(p string) (io.ReadCloser, error) {
			opened = append(opened, p)
			return fakeDev{bytes.NewReader(ev(1, 116, 1))}, nil
		}}
	if bits == 32 {
		t.Skip("layout of the fake caps is for 64-bit")
	}
	if n := w.Scan(); n != 1 || len(opened) != 1 || opened[0] != "/dev/input/event0" {
		t.Fatalf("scan = %d opened = %v", n, opened)
	}
	deadline := time.Now().Add(2 * time.Second)
	for presses.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if presses.Load() != 1 {
		t.Fatalf("presses = %d", presses.Load())
	}
}
