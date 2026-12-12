package arcade

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveUploadAutoDetectsOrAsks(t *testing.T) {
	dir := t.TempDir()
	repo := NewRepository(filepath.Join(dir, "arcade"), filepath.Join(dir, "cores"))

	name, sys, n, err := repo.SaveUploadAuto("Super Mario Bros.nes", strings.NewReader("NES\x1a rom bytes"))
	if err != nil || sys != "nes" || name != "Super Mario Bros.nes" || n == 0 {
		t.Fatalf("nes: %q %q %d %v", name, sys, n, err)
	}
	if _, err := os.Stat(filepath.Join(repo.RomsDir(), "nes", name)); err != nil {
		t.Fatal("nes rom not stored in roms/nes")
	}
	if _, sys, _, err := repo.SaveUploadAuto("game.gba", strings.NewReader("gba")); err != nil || sys != "gba" {
		t.Fatalf("gba: %q %v", sys, err)
	}
	if _, sys, _, err := repo.SaveUploadAuto("scph1001.bin", strings.NewReader("bios")); err != nil || sys != "bios" {
		t.Fatalf("known bios must go to bios/: %q %v", sys, err)
	}
	// A zip alone does not say the console.
	if _, _, _, err := repo.SaveUploadAuto("unknown_pack.zip", strings.NewReader("PK\x03\x04 data")); !errors.Is(err, ErrNeedSystem) {
		t.Fatalf("zip must ask for the console, got %v", err)
	}
	if _, _, _, err := repo.SaveUploadAuto("notes.txt", strings.NewReader("hello")); !errors.Is(err, ErrNeedSystem) {
		t.Fatalf("txt must be refused, got %v", err)
	}
	if _, _, _, err := repo.SaveUploadAuto("empty.nes", strings.NewReader("")); err == nil {
		t.Fatal("empty file must be refused")
	}
	if _, _, _, err := repo.SaveUploadAuto("../../etc/passwd", strings.NewReader("x")); err == nil {
		// SanitizeFilename keeps only the base name; it must not land outside roms/.
		if _, e := os.Stat(filepath.Join(dir, "etc", "passwd")); e == nil {
			t.Fatal("upload escaped the roms folder")
		}
	}
	// Nothing refused is left behind.
	left, _ := os.ReadDir(filepath.Join(repo.RomsDir(), ".incoming"))
	if len(left) != 0 {
		t.Fatalf("refused files left in .incoming: %v", left)
	}
}

func TestUploadEndpointAutoSystem(t *testing.T) {
	dir := t.TempDir()
	repo := NewRepository(filepath.Join(dir, "arcade"), filepath.Join(dir, "cores"))
	wm := &WebManager{Repo: repo}
	mux := http.NewServeMux()
	wm.RegisterRoutes(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	send := func(name, body string) (int, map[string]any) {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/arcade/upload?target=rom&system=auto", bytes.NewBufferString(body))
		req.Header.Set("X-Filename", name)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	if code, out := send("Sonic.md", "SEGA"); code != 200 || out["system"] != "genesis" {
		t.Fatalf("md: %d %v", code, out)
	}
	if code, out := send("pack.zip", "PK"); code != http.StatusUnprocessableEntity || out["error"] != "need_system" {
		t.Fatalf("zip: %d %v", code, out)
	}
}
