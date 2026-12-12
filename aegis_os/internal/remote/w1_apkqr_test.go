package remote

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"aegis/internal/qr"
)

func TestSnapshotAPKQR(t *testing.T) {
	fakePrivateIP(t, "192.168.1.20")
	assets := t.TempDir()
	s, err := NewServer(Config{StateDir: t.TempDir(), AssetsDir: assets})
	if err != nil {
		t.Fatal(err)
	}
	snap := s.Snapshot()
	if snap.APKURL != "" || snap.APKQRBits != "" || snap.APKQRSize != 0 {
		t.Fatalf("no APK: fields must be empty: %+v", snap)
	}
	b, _ := json.Marshal(snap)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	for _, k := range []string{"apk_url", "apk_qr_size", "apk_qr_bits"} {
		if _, ok := m[k]; ok {
			t.Fatalf("%s must be omitted without APK", k)
		}
	}
	if err := os.WriteFile(filepath.Join(assets, "AegisRemote.apk"), []byte("PK"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap = s.Snapshot()
	want := fmt.Sprintf("http://%s:%d/AegisRemote.apk", "192.168.1.20", snap.HTTPPort)
	if snap.APKURL != want {
		t.Fatalf("apk_url=%q want %q", snap.APKURL, want)
	}
	sz, bits, _ := qr.Encode(want) // the QR package has no decoder: compare with its own encoding of the URL
	if snap.APKQRSize != sz || snap.APKQRBits != bits || len(bits) != sz*sz {
		t.Fatalf("apk QR differs from qr.Encode(url)")
	}
	if snap.QRBits == snap.APKQRBits {
		t.Fatalf("qr_bits (landing) must stay different from the APK QR")
	}
}
