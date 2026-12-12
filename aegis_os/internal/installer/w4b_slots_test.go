package installer

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// Wave 4b: slot.info of space A lists every copied file with the SHA-256 of its bytes.
func TestCopyDirHashListsFiles(t *testing.T) {
	src, dst := t.TempDir(), filepath.Join(t.TempDir(), "optional")
	os.MkdirAll(filepath.Join(src, "sub"), 0o755)
	os.WriteFile(filepath.Join(src, "a.tcz"), []byte("hola"), 0o644)
	os.WriteFile(filepath.Join(src, "sub", "b.tcz.dep"), []byte("x"), 0o644)
	fes, err := copyDirHash(src, dst, "optional")
	if err != nil || len(fes) != 2 {
		t.Fatalf("copyDirHash: %v %v", err, fes)
	}
	h := sha256.Sum256([]byte("hola"))
	for _, fe := range fes {
		if fe.Path == "optional/a.tcz" && (fe.SHA256 != hex.EncodeToString(h[:]) || fe.Size != 4) {
			t.Errorf("entrada mala: %+v", fe)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "sub", "b.tcz.dep")); string(b) != "x" {
		t.Error("no se copio")
	}
}
