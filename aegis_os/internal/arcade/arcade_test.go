package arcade

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeZip(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestNeoGeoBiosEnricherAndReplicas(t *testing.T) {
	base := t.TempDir()
	repo := NewRepository(base, t.TempDir())
	biosZip := filepath.Join(repo.BiosDir(), "neogeo.zip")

	lo128k := bytes.Repeat([]byte{0x42, 0x99}, 65536) // 131072 bytes
	wantCRC := crc32.ChecksumIEEE(lo128k[:65536])

	makeZip(t, biosZip, map[string][]byte{
		"000-lo.lo":        lo128k,
		"sfix.sfix":        []byte("SFIXDATA"),
		"sm1.sm1":          []byte("SM1DATA"),
		"sp-s2.sp1":        []byte("SP2DATA"),
		"sp-s3.sp1":        []byte("SP3DATA"),
		"uni-bios_4_0.rom": []byte("UNIBIOS40"),
		// Intentionally oversized mamelo.lo that must be rewritten to 65536
		"mamelo.lo": lo128k,
	})

	if err := EnsureUniversalNeoGeoBios(biosZip, repo.NeoGeoReplicaTargets()...); err != nil {
		t.Fatal(err)
	}

	zr, err := zip.OpenReader(biosZip)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	got := make(map[string][]byte)
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		got[strings.ToLower(f.Name)] = b
	}

	for _, alias := range []string{"mamelo.lo", "ng-lo.rom"} {
		if len(got[alias]) != 65536 {
			t.Fatalf("%s size = %d, want 65536", alias, len(got[alias]))
		}
		if c := crc32.ChecksumIEEE(got[alias]); c != wantCRC {
			t.Fatalf("%s crc = %08x, want %08x", alias, c, wantCRC)
		}
	}
	for _, alias := range []string{"sfix.sfx", "ng-sfix.rom", "mame.sm1", "ng-sm1.rom", "neo-geo.rom", "asia-s3.rom", "sp-s2.bin"} {
		if len(got[alias]) == 0 {
			t.Fatalf("missing alias %s", alias)
		}
	}
	for _, rep := range repo.NeoGeoReplicaTargets() {
		if !repo.IsBiosPresent("neogeo.zip", rep) {
			t.Fatalf("missing replica %s", rep)
		}
	}
}

func TestCoreRoutingLegacyMame2003VsFBNeo(t *testing.T) {
	dir := t.TempDir()
	coreDir := filepath.Join(dir, "cores")
	_ = os.MkdirAll(coreDir, 0o755)
	_ = os.WriteFile(filepath.Join(coreDir, CoreFBNeo), []byte("so"), 0o644)
	_ = os.WriteFile(filepath.Join(coreDir, CoreMame2003Plus), []byte("so"), 0o644)

	legacyRom := filepath.Join(dir, "mslug.zip")
	makeZip(t, legacyRom, map[string][]byte{"201_p1.rom": []byte("a"), "201_s1.rom": []byte("b")})
	if c := ResolveCoreForGame(coreDir, legacyRom, "neogeo", ""); c != CoreMame2003Plus {
		t.Fatalf("expected %s for legacy neogeo zip, got %s", CoreMame2003Plus, c)
	}

	modernRom := filepath.Join(dir, "kof98.zip")
	makeZip(t, modernRom, map[string][]byte{"242-p1.p1": []byte("a"), "242-c1.c1": []byte("b")})
	if c := ResolveCoreForGame(coreDir, modernRom, "neogeo", ""); c != CoreFBNeo {
		t.Fatalf("expected %s for modern neogeo zip, got %s", CoreFBNeo, c)
	}
}

func TestScraperUSBAndWebManager(t *testing.T) {
	base := t.TempDir()
	usbVol := t.TempDir()
	coreDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(coreDir, CoreFBNeo), []byte("so"), 0o644)
	repo := NewRepository(base, coreDir)

	// Fake USB drive with mslug.zip + neogeo.zip
	makeZip(t, filepath.Join(usbVol, "Arcade", "roms", "neogeo", "mslug.zip"), map[string][]byte{"201_p1.rom": []byte("rom")})
	makeZip(t, filepath.Join(usbVol, "Arcade", "bios", "neogeo.zip"), map[string][]byte{
		"000-lo.lo": bytes.Repeat([]byte{1}, 131072),
		"sfix.sfix": []byte("s"), "sm1.sm1": []byte("m"), "sp-s2.sp1": []byte("p"),
	})

	scan := ScanUSB([]string{usbVol})
	if scan.RomCount != 1 || scan.BiosCount != 1 {
		t.Fatalf("unexpected USB scan: %+v", scan)
	}
	if copied := ImportFromUSB(repo, []string{usbVol}); copied < 2 {
		t.Fatalf("expected >=2 copied from USB, got %d", copied)
	}

	games := repo.ScanGames()
	if len(games) != 1 || games[0].Title != "Metal Slug - Super Vehicle-001" {
		t.Fatalf("unexpected scanned games: %+v", games)
	}

	// Fake libretro-thumbnails server
	fakePNG := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0x55}, 300)...)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "Metal%20Slug") || strings.Contains(r.URL.Path, "Metal Slug") {
			_, _ = w.Write(fakePNG)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()

	wm := NewWebManager(repo, nil, func() (string, string) { return "10.0.2.15", "4967" })
	wm.ScrapeBase = ts.URL
	mux := http.NewServeMux()
	wm.RegisterRoutes(mux)
	webSrv := httptest.NewServer(mux)
	defer webSrv.Close()

	// Upload a SNES ROM via HTTP API
	req, _ := http.NewRequest(http.MethodPost, webSrv.URL+"/api/arcade/upload?target=rom&system=snes", strings.NewReader("SNESROM"))
	req.Header.Set("X-Filename", "Super Mario World.sfc")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("upload failed: resp=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()

	// Trigger scrape
	resp2, err := http.Post(webSrv.URL+"/api/arcade/scrape", "application/json", nil)
	if err != nil || resp2.StatusCode != 200 {
		t.Fatalf("scrape start failed: %v", err)
	}
	_ = resp2.Body.Close()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		r, err := http.Get(webSrv.URL + "/api/arcade/status")
		if err != nil {
			t.Fatal(err)
		}
		var st map[string]any
		_ = json.NewDecoder(r.Body).Decode(&st)
		_ = r.Body.Close()
		if scraping, _ := st["scraping"].(bool); !scraping && int(st["scrapeDownloaded"].(float64)) >= 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if _, err := os.Stat(filepath.Join(repo.CoversDir(), "neogeo", "mslug.png")); err != nil {
		t.Fatalf("expected downloaded mslug.png cover: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo.BackdropsDir(), "neogeo", "mslug.png")); err != nil {
		t.Fatalf("expected downloaded mslug.png backdrop: %v", err)
	}
}

func TestPrepareRetroRomPathLowercaseAndAudioConfig(t *testing.T) {
	tmp := t.TempDir()
	rom := filepath.Join(tmp, "DINO.ZIP")
	bios := filepath.Join(tmp, "neogeo.zip")
	_ = os.WriteFile(rom, []byte("zip"), 0o644)
	_ = os.WriteFile(bios, []byte("bios"), 0o644)

	linkRoot := filepath.Join(tmp, "links")
	out := prepareRetroRomPath(linkRoot, rom, bios, "arcade")
	if !strings.HasSuffix(out, string(filepath.Separator)+"dino.zip") && filepath.Base(out) != "dino.zip" {
		t.Fatalf("expected lowercase dino.zip path, got %q", out)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("expected prepared rom symlink/path readable: %v", err)
	}

	cfg := filepath.Join(tmp, "retroarch.cfg")
	if err := EnsureRetroArchConfig(cfg, tmp, tmp, 1280, 720, true); err != nil {
		t.Fatalf("EnsureRetroArchConfig failed: %v", err)
	}
	raw, _ := os.ReadFile(cfg)
	if !strings.Contains(string(raw), `notification_show_autoconfig = "false"`) {
		t.Fatalf("expected notification suppression in retroarch.cfg:\n%s", string(raw))
	}

	cfgHDMI := filepath.Join(tmp, "retroarch_hdmi.cfg")
	if err := EnsureRetroArchConfigWithAudio(cfgHDMI, tmp, tmp, 1280, 720, true, "alsa:hw:0,3"); err != nil {
		t.Fatalf("EnsureRetroArchConfigWithAudio failed: %v", err)
	}
	rawHDMI, _ := os.ReadFile(cfgHDMI)
	if !strings.Contains(string(rawHDMI), `savefile_directory =`) {
		t.Fatalf("expected savefile_directory in retroarch.cfg:\n%s", string(rawHDMI))
	}
	if strings.Contains(string(rawHDMI), `audio_driver = "alsa"`) && !strings.Contains(string(rawHDMI), `plughw:0,3`) {
		t.Fatalf("expected plughw:0,3 when alsa selected, got:\n%s", string(rawHDMI))
	}

	cfgUnlimited := filepath.Join(tmp, "retroarch_unlim.cfg")
	if err := EnsureRetroArchConfigWithOptions(cfgUnlimited, tmp, tmp, 1280, 720, true, "", false); err != nil {
		t.Fatalf("EnsureRetroArchConfigWithOptions failed: %v", err)
	}
	rawUnlim, _ := os.ReadFile(cfgUnlimited)
	if !strings.Contains(string(rawUnlim), `audio_sync = "false"`) || !strings.Contains(string(rawUnlim), `fastforward_ratio = "0.000000"`) {
		t.Fatalf("expected uncapped fps settings, got:\n%s", string(rawUnlim))
	}
	if !strings.Contains(string(rawHDMI), `audio_sync = "true"`) || !strings.Contains(string(rawHDMI), `fastforward_ratio = "1.000000"`) {
		t.Fatalf("expected capped native ROM FPS settings by default, got:\n%s", string(rawHDMI))
	}

	// Verify ScanGames cache & invalidation
	rDir := t.TempDir()
	r := NewRepository(rDir, t.TempDir())
	makeZip(t, filepath.Join(r.RomsDir(), "nes", "a.nes"), map[string][]byte{"a": []byte("x")})
	if len(r.ScanGames()) != 1 {
		t.Fatalf("expected 1 game")
	}
	makeZip(t, filepath.Join(r.RomsDir(), "nes", "b.nes"), map[string][]byte{"b": []byte("y")})
	if len(r.ScanGames()) != 1 {
		// r2: the cache now notices a new file by the folder's modified time, so a rescan may already show 2.
		t.Logf("cache still showed 1 (same folder time tick)")
	}
	r.InvalidateCache()
	if len(r.ScanGames()) != 2 {
		t.Fatalf("expected count=2 after InvalidateCache")
	}
}
