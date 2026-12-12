package remote

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestEmptyAPKIsNotOffered(t *testing.T) {
	fakePrivateIP(t, "192.168.1.20")
	assets := t.TempDir()
	p := filepath.Join(assets, "AegisRemote.apk")
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	s, _ := NewServer(Config{AssetsDir: assets})
	snap := s.Snapshot()
	if snap.APKURL != "" || snap.APKQRBits != "" || snap.APKQRSize != 0 {
		t.Fatalf("0-byte APK offered: %+v", snap.APKURL)
	}
	rec := httptest.NewRecorder()
	s.handleAPK(rec, httptest.NewRequest(http.MethodGet, "/AegisRemote.apk", nil))
	if rec.Code != 404 {
		t.Fatalf("code %d, want 404", rec.Code)
	}
	// Once the file has content, the cache must notice the new size.
	if err := os.WriteFile(p, []byte("PK-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if snap = s.Snapshot(); snap.APKURL == "" || snap.APKQRBits == "" {
		t.Fatal("APK with content not offered after the cache")
	}
	again := s.Snapshot()
	if again.APKQRBits != snap.APKQRBits || again.QRBits != snap.QRBits {
		t.Fatal("cached QR changed between calls")
	}
}

func TestOldPINFileIsTightenedOnLoad(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix file modes do not apply on Windows")
	}
	dir := t.TempDir()
	f := filepath.Join(dir, "remote.json")
	if err := os.WriteFile(f, []byte(`{"pin":"1234"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(f, 0o644)
	s, _ := NewServer(Config{StateDir: dir})
	if s.pin != "1234" {
		t.Fatalf("pin %q", s.pin)
	}
	if fi, _ := os.Stat(f); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
}
