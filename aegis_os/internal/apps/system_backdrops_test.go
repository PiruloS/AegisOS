package apps

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"aegis/internal/arcade"
	"aegis/internal/state"
)

func pngBytes(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 18))
	for y := 0; y < 18; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSystemBackdropsSaveListDelete(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "state.json")
	if _, err := SaveSystemBackdrop(sp, "../../etc", pngBytes(t, color.RGBA{255, 0, 0, 255})); err == nil {
		t.Fatal("a path-like key must be refused")
	}
	if _, err := SaveSystemBackdrop(sp, "playstation9", pngBytes(t, color.RGBA{255, 0, 0, 255})); err == nil {
		t.Fatal("an unknown console must be refused")
	}
	if _, err := SaveSystemBackdrop(sp, "nes", []byte("not an image")); err == nil {
		t.Fatal("a broken image must be refused")
	}
	p, err := SaveSystemBackdrop(sp, "nes", pngBytes(t, color.RGBA{255, 0, 0, 255}))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(p) != SystemBackdropDir(sp) || filepath.Base(p) != "nes.png" {
		t.Fatalf("saved in the wrong place: %s", p)
	}
	f, _ := os.Open(p)
	cfg, err := png.DecodeConfig(f)
	f.Close()
	if err != nil || cfg.Width != 1280 || cfg.Height != 720 {
		t.Fatalf("image must be stored at 1280x720, got %dx%d %v", cfg.Width, cfg.Height, err)
	}
	if got := ListSystemBackdrops(sp); len(got) != 1 || got["nes"] != p {
		t.Fatalf("list: %v", got)
	}
	// Stray files in the folder are not reported as consoles.
	_ = os.WriteFile(filepath.Join(SystemBackdropDir(sp), "notes.txt"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(SystemBackdropDir(sp), "unknown.png"), []byte("x"), 0o644)
	if got := ListSystemBackdrops(sp); len(got) != 1 {
		t.Fatalf("only real consoles may be listed: %v", got)
	}
	if err := DeleteSystemBackdrop(sp, "nes"); err != nil || len(ListSystemBackdrops(sp)) != 0 {
		t.Fatalf("delete failed: %v", err)
	}
	if err := DeleteSystemBackdrop(sp, "nes"); err != nil {
		t.Fatal("deleting twice must not fail")
	}
	if a := SystemAccents(); a["nes"] == "" || a["all"] == "" {
		t.Fatalf("every console needs a color: %v", a)
	}
	if !state.EffectiveBgPerSystem(state.Load(sp)) {
		t.Fatal("per-console backgrounds are on by default")
	}
	if state.EffectiveBgPerSystem(state.SetBgPerSystem(sp, false)) {
		t.Fatal("turning it off must stick")
	}
}

func TestSystemBackdropWebUploadAndReset(t *testing.T) {
	srv, sp := themeServer(t)
	send := func(fields map[string]string, file []byte) (int, map[string]any) {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		for k, v := range fields {
			_ = mw.WriteField(k, v)
		}
		if file != nil {
			fw, _ := mw.CreateFormFile("file", "bg.png")
			_, _ = fw.Write(file)
		}
		_ = mw.Close()
		resp, err := http.Post(srv.URL+"/api/theme/system_backdrop", mw.FormDataContentType(), &body)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	if code, _ := send(map[string]string{"system": "zzz"}, pngBytes(t, color.RGBA{0, 0, 255, 255})); code != 400 {
		t.Fatalf("unknown console must be refused, got %d", code)
	}
	if code, out := send(map[string]string{"system": "snes"}, pngBytes(t, color.RGBA{0, 0, 255, 255})); code != 200 || out["ok"] != true {
		t.Fatalf("upload failed: %d %v", code, out)
	}
	resp, err := http.Get(srv.URL + "/api/theme/system_backdrop/image?system=snes")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !bytes.HasPrefix(raw, []byte("\x89PNG")) {
		t.Fatalf("thumbnail not served: %d", resp.StatusCode)
	}
	if r, _ := http.Get(srv.URL + "/api/theme/system_backdrop/image?system=../state"); r.StatusCode != 404 {
		t.Fatal("a bad key must not serve any file")
	}
	if code, _ := send(map[string]string{"system": "snes", "reset": "1"}, nil); code != 200 || len(ListSystemBackdrops(sp)) != 0 {
		t.Fatal("reset did not remove the image")
	}
	if code, _ := postJSON(t, srv.URL+"/api/theme/system_backdrops/toggle", `{"enabled":false}`); code != 200 || state.EffectiveBgPerSystem(state.Load(sp)) {
		t.Fatal("toggle off failed")
	}
}

func TestBundleImportsAndExportsSystemBackdrops(t *testing.T) {
	tmp := t.TempDir()
	repo := arcade.NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	sp := filepath.Join(tmp, "state.json")
	dir := filepath.Join(tmp, "bundle")
	_ = os.MkdirAll(filepath.Join(dir, "bg"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "bg", "nes.png"), pngBytes(t, color.RGBA{200, 0, 0, 255}), 0o644)
	writeCfgBundle(t, dir, `{"name":"Fondos","config":{"wallpapers":{"systems":{
		"NES":"bg/nes.png","fakesys":"bg/nes.png","snes":"../outside.png","gb":"bg/missing.png"}}}}`)
	rep, err := ImportBundle(dir, sp, repo, false)
	if err != nil {
		t.Fatal(err)
	}
	got := ListSystemBackdrops(sp)
	if len(got) != 1 || got["nes"] == "" {
		t.Fatalf("only the good NES image must be installed: %v (report %+v)", got, rep)
	}
	if len(rep.Warnings) == 0 {
		t.Fatal("the missing gb image must give a warning")
	}

	// Export carries it, and another box gets the same console backgrounds.
	out := filepath.Join(tmp, "out.zip")
	_, file, err := ExportBundleToPath(out, ExportOptions{StatePath: sp, Repo: repo, Name: "Mi TV"})
	if err != nil {
		t.Fatal(err)
	}
	spB := filepath.Join(tmp, "b", "state.json")
	repoB := arcade.NewRepository(filepath.Join(tmp, "b", "arcade"), filepath.Join(tmp, "b", "cores"))
	if _, err := ImportBundle(file, spB, repoB, false); err != nil {
		t.Fatal(err)
	}
	if b := ListSystemBackdrops(spB); b["nes"] == "" {
		t.Fatalf("export/import lost the NES background: %v", b)
	}
}
