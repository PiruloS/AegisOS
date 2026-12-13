package apps

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestR2AtomicProfileAndBackup(t *testing.T) {
	p := filepath.Join(t.TempDir(), "Local State")
	saveProfileJSON(p, map[string]any{"a": 1.0})
	saveProfileJSON(p, map[string]any{"a": 2.0})
	if _, err := os.Stat(p + profileBackupExt); err != nil {
		t.Fatal("backup missing")
	}
	// Damaged main file: the backup is used.
	if err := os.WriteFile(p, []byte("{cut"), 0o644); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if !readProfileJSON(p, &m) || m["a"] != 1.0 {
		t.Fatalf("expected backup value 1, got %v", m)
	}
	if ents, _ := filepath.Glob(p + ".tmp*"); len(ents) != 0 {
		t.Fatalf("temp file left: %v", ents)
	}
}

func TestR2Widevine(t *testing.T) {
	d := t.TempDir()
	if CheckWidevine(d).Present {
		t.Fatal("empty profile must be missing")
	}
	v := filepath.Join(d, "WidevineCdm", "4.10")
	_ = os.MkdirAll(v, 0o755)
	_ = os.WriteFile(filepath.Join(v, "manifest.json"), []byte("{}"), 0o644)
	if s := CheckWidevine(d); !s.Present || s.Version != "4.10" {
		t.Fatalf("got %+v", s)
	}
}

func TestR2HwDecodeArgs(t *testing.T) {
	if got := strings.Join(hwDecodeArgs(vendorAMD), " "); !strings.Contains(got, "VaapiIgnoreDriverChecks") {
		t.Fatalf("amd: %s", got)
	}
	if got := strings.Join(hwDecodeArgs(vendorIntel), " "); !strings.Contains(got, "VaapiVideoDecoder") || strings.Contains(got, "IgnoreDriverChecks") {
		t.Fatalf("intel: %s", got)
	}
}

func TestR2StreamingTemplates(t *testing.T) {
	want := map[string]bool{"Twitch": false, "Spotify": false, "YouTube Music": false, "Kick": false, "Apple TV+": false, "Paramount+": false, "Stremio": false}
	for _, a := range StreamingTemplates() {
		if _, ok := want[a.Name]; ok {
			want[a.Name] = true
		}
	}
	for n, ok := range want {
		if !ok {
			t.Errorf("template %s missing", n)
		}
	}
	if _, err := AddMediaServerApp("nope", "192.168.1.2", filepath.Join(t.TempDir(), "s.json")); err == nil || err.Error() != "invalid_kind" {
		t.Fatalf("got %v", err)
	}
	if _, err := AddMediaServerApp("jellyfin", " ", ""); err == nil || err.Error() != "empty_url" {
		t.Fatalf("got %v", err)
	}
}
