package diag

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRedactBlanksPinsAndPasswords(t *testing.T) {
	cases := map[string]string{
		`aegisd serve ready: uinput=true pin=6507 arcade=/x`: "pin=****",
		`{"pin":"1234","x":1}`:                               `"pin":"****"`,
		"network={\n psk=\"mi clave secreta\"\n}":            `psk="****"`,
		`password: hunter2`:                                  `password: "****"`,
		`token=abc123`:                                       `token="****"`,
	}
	for in, want := range cases {
		got := Redact(in)
		if !strings.Contains(got, want) {
			t.Errorf("Redact(%q) = %q, want it to contain %q", in, got, want)
		}
		for _, secret := range []string{"6507", "1234", "mi clave secreta", "hunter2", "abc123"} {
			if strings.Contains(got, secret) {
				t.Errorf("Redact(%q) leaked %q: %q", in, secret, got)
			}
		}
	}
	if Redact("boot ok, 3 pads") != "boot ok, 3 pads" {
		t.Error("normal text must stay the same")
	}
}

func TestExportMakesZipWithRedactedAndCutFiles(t *testing.T) {
	dir := t.TempDir()
	logp := filepath.Join(dir, "aegisd.log")
	big := strings.Repeat("x", 400*1024) + "\nLAST pin=9999\n"
	if err := os.WriteFile(logp, []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := Options{
		Version: "test",
		Now:     func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
		Files:   []Source{{"aegisd.log", logp}, {"missing.log", filepath.Join(dir, "nope")}},
		Commands: []Cmd{
			{"nope", []string{"definitely-not-a-real-command-xyz"}},
		},
	}
	out := filepath.Join(dir, "usb")
	path, err := Export(out, opts)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "aegis_diag_20260102_030405.zip" {
		t.Fatalf("unexpected name: %s", path)
	}
	if _, err := os.Stat(path + ".part"); err == nil {
		t.Fatal("temporary file left behind")
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	read := func(name string) string {
		for _, f := range zr.File {
			if f.Name == name {
				rc, _ := f.Open()
				b, _ := io.ReadAll(rc)
				rc.Close()
				return string(b)
			}
		}
		t.Fatalf("%s not in zip", name)
		return ""
	}
	log := read("files/aegisd.log")
	if strings.Contains(log, "9999") || !strings.Contains(log, "pin=****") {
		t.Fatalf("pin not blanked in log")
	}
	if len(log) > maxFileBytes+200 || !strings.Contains(log, "cut") {
		t.Fatalf("big log must be cut to its end, size %d", len(log))
	}
	if !strings.Contains(read("files/missing.log"), "not available") {
		t.Fatal("a missing file must be reported, not crash the export")
	}
	if !strings.Contains(read("cmd/nope.txt"), "error") {
		t.Fatal("a failing command must be reported")
	}
	if !strings.Contains(read("README.txt"), "version: test") {
		t.Fatal("readme missing")
	}
}

func TestExportToNamedZipPath(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "mine.zip")
	got, err := Export(p, Options{Version: "v"})
	if err != nil || got != p {
		t.Fatalf("got %q, %v", got, err)
	}
}
