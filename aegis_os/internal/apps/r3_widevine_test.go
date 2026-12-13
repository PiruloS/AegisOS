package apps

import (
	"os"
	"path/filepath"
	"testing"
)

// R3 (B-4): a Widevine folder in the browser package (outside the profile) counts as present.
func TestCheckWidevineFindsSystemCopy(t *testing.T) {
	sys := t.TempDir()
	old := widevineSystemGlobs
	defer func() { widevineSystemGlobs = old }()
	widevineSystemGlobs = []string{filepath.Join(sys, "WidevineCdm", "*")}
	if CheckWidevine(t.TempDir()).Present {
		t.Fatal("present with nothing installed")
	}
	d := filepath.Join(sys, "WidevineCdm", "4.10")
	_ = os.MkdirAll(d, 0o755)
	_ = os.WriteFile(filepath.Join(d, "manifest.json"), []byte("{}"), 0o644)
	if st := CheckWidevine(t.TempDir()); !st.Present || st.Version != "4.10" {
		t.Fatalf("not found: %+v", st)
	}
}
