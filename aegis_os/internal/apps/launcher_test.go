package apps

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"aegis/internal/arcade"
	"aegis/internal/state"
)

type startedCall struct {
	bin  string
	args []string
}

type fakeProc struct {
	done    chan struct{}
	stopped bool
	mu      sync.Mutex
}

func newFakeProc() *fakeProc { return &fakeProc{done: make(chan struct{})} }

func (f *fakeProc) Stop() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.stopped {
		f.stopped = true
		close(f.done)
	}
	return nil
}

func (f *fakeProc) Wait() error {
	<-f.done
	return nil
}

type mockRunner struct {
	bins       map[string]string
	started    []startedCall
	cmdsOut    []string
	procs      []*fakeProc
	xrandrText string
	hasDRM     bool
}

func (m *mockRunner) LookPath(name string) (string, error) {
	if p, ok := m.bins[name]; ok {
		return p, nil
	}
	return "", errors.New("not found")
}

func (m *mockRunner) Start(bin string, args []string, env []string) (ProcessHandle, error) {
	m.started = append(m.started, startedCall{bin: bin, args: append([]string(nil), args...)})
	fp := newFakeProc()
	m.procs = append(m.procs, fp)
	return fp, nil
}

func (m *mockRunner) Output(bin string, args []string) (string, error) {
	m.cmdsOut = append(m.cmdsOut, bin+" "+strings.Join(args, " "))
	if strings.Contains(bin, "xrandr") && len(args) > 0 && args[0] == "--query" {
		return m.xrandrText, nil
	}
	if strings.Contains(bin, "yt-dlp") {
		return "https://cdn.example/video1080.mp4\n", nil
	}
	return "", nil
}

func (m *mockRunner) HasDRM() bool { return m.hasDRM }

const sampleXrandr = `Screen 0: minimum 320 x 200, current 1920 x 1080, maximum 16384 x 16384
HDMI-1 connected primary 1920x1080+0+0 (normal left inverted right x axis y axis) 700mm x 390mm
   1920x1080     60.00*+  50.00
   1280x720      60.00    50.00
DP-1 disconnected
`

func TestParseXrandrAndWidevineHDMI720pSwitch(t *testing.T) {
	out, mode, has720 := ParseXrandrActive(sampleXrandr)
	if out != "HDMI-1" || mode != "1920x1080" || !has720 {
		t.Fatalf("unexpected parse: out=%q mode=%q has720=%v", out, mode, has720)
	}

	mr := &mockRunner{
		bins: map[string]string{
			"brave-browser": "/usr/local/bin/brave-browser",
			"xrandr":        "/usr/local/bin/xrandr",
		},
		xrandrText: sampleXrandr,
	}
	ln := NewLauncher(t.TempDir())
	ln.Runner = mr

	stPath := filepath.Join(t.TempDir(), "state.json")
	_, _, err := CreateCustomApp("https://stream.example.org", "MiStream", "#E50914", stPath)
	if err != nil {
		t.Fatal(err)
	}
	appsList := Catalog(stPath)
	customID := ""
	for _, a := range appsList {
		if a.Name == "MiStream" {
			customID = a.ID
			break
		}
	}
	if customID == "" {
		t.Fatalf("expected MiStream in catalog")
	}

	app, err := ln.LaunchAppWithState(customID, "", stPath, true)
	if err != nil {
		t.Fatal(err)
	}
	if app.ID != customID || !ln.Session().Active {
		t.Fatalf("unexpected active session: %+v", ln.Session())
	}
	if len(mr.started) != 1 || !strings.Contains(strings.Join(mr.started[0].args, " "), "--app=https://stream.example.org") {
		t.Fatalf("expected brave --app=stream.example.org, got: %+v", mr.started)
	}
	joinedArgs := strings.Join(mr.started[0].args, " ")
	if !strings.Contains(joinedArgs, "--window-size=1920,1080") || !strings.Contains(joinedArgs, "--start-fullscreen") {
		t.Fatalf("expected full 1920x1080 fullscreen flags, got: %s", joinedArgs)
	}

	// Single-instance check
	if !ln.Stop() {
		t.Fatalf("expected Stop() to return true")
	}
	if !mr.procs[0].stopped {
		t.Fatalf("expected process stopped")
	}
}

func TestSingleInstanceAndYouTubeMPVWithVAAPI(t *testing.T) {
	mr := &mockRunner{
		bins: map[string]string{
			"brave-browser": "/usr/local/bin/brave-browser",
			"mpv":           "/usr/local/bin/mpv",
			"yt-dlp":        "/usr/local/bin/yt-dlp",
		},
		hasDRM: true,
	}
	ln := NewLauncher(t.TempDir())
	ln.Runner = mr

	if _, err := ln.LaunchApp("browser", "", false); err != nil {
		t.Fatal(err)
	}
	braveArgs := strings.Join(mr.started[0].args, " ")
	if !strings.Contains(braveArgs, "--process-per-site") || !strings.Contains(braveArgs, "--enable-features=VaapiVideoDecoder") {
		t.Fatalf("expected Brave low-RAM + VA-API flags on DRM, got: %s", braveArgs)
	}
	// Launch video watch URL -> stops previous Brave instance and runs mpv w/ vaapi + resolved stream URL
	if err := ln.PlayVideoURL("https://www.youtube.com/watch?v=dQw4w9WgXcQ", "Demo"); err != nil {
		t.Fatal(err)
	}
	if !mr.procs[0].stopped {
		t.Fatalf("expected first brave process killed on second launch")
	}
	if len(mr.started) != 2 || mr.started[1].bin != "/usr/local/bin/mpv" {
		t.Fatalf("expected mpv launch, got %+v", mr.started)
	}
	mpvArgs := strings.Join(mr.started[1].args, " ")
	if !strings.Contains(mpvArgs, "--hwdec=vaapi") || !strings.Contains(mpvArgs, "https://cdn.example/video1080.mp4") {
		t.Fatalf("expected vaapi + resolved URL, got %s", mpvArgs)
	}
	ln.Stop()
}

func TestCatalogReorderCustomAppAndFavicon(t *testing.T) {
	var iconBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 56, G: 189, B: 248, A: 255})
		}
	}
	_ = png.Encode(&iconBuf, img)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/brand.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(iconBuf.Bytes())
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><head><title>MiCanal Web</title><link rel="icon" href="/brand.png"></head><body></body></html>`))
		}
	}))
	defer srv.Close()

	stPath := filepath.Join(t.TempDir(), "state.json")
	capp, _, err := CreateCustomApp(srv.URL, "", "#22C55E", stPath)
	if err != nil {
		t.Fatalf("CreateCustomApp failed: %v", err)
	}
	if capp.Name != "MiCanal Web" || capp.IconPath == "" {
		t.Fatalf("unexpected custom app: %+v", capp)
	}
	if _, err := os.Stat(capp.IconPath); err != nil {
		t.Fatalf("expected extracted favicon file at %s: %v", capp.IconPath, err)
	}

	_ = state.SaveAppOrder(stPath, []string{capp.ID, "browser"})
	cat := Catalog(stPath)
	if len(cat) < 4 || cat[0].ID != capp.ID || !cat[0].Custom || cat[1].ID != "browser" {
		t.Fatalf("unexpected reordered catalog: %+v", cat[:min(3, len(cat))])
	}
	if !strings.Contains(BraveExtensionsPolicy, "cjpalhdlnbpafiamejdnhcphjbkeiagm") {
		t.Fatalf("expected uBlock Origin in BraveExtensionsPolicy")
	}
	if !strings.Contains(BraveExtensionsPolicy, `"BraveP3AEnabled": false`) {
		t.Fatalf("expected BraveP3AEnabled disabled in BraveExtensionsPolicy")
	}
}

func TestNativeAppInstallerAndManifestImport(t *testing.T) {
	tmp := t.TempDir()
	prof := filepath.Join(tmp, "browser")
	stPath := filepath.Join(tmp, "state.json")
	appBin := filepath.Join(tmp, "DemoPlayer.AppImage")
	_ = os.WriteFile(appBin, []byte("#!/bin/sh\necho ok\n"), 0o644)

	nat, _, err := InstallNativeApp(appBin, "Demo Player", "#22C55E", stPath)
	if err != nil {
		t.Fatalf("InstallNativeApp failed: %v", err)
	}
	if nat.Kind != "native" || nat.ExecPath == "" {
		t.Fatalf("unexpected native app entry: %+v", nat)
	}

	// Manifest import test
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"name":"Radio Libre","url":"https://radio.example.org","kind":"webapp"}]`))
	}))
	defer srv.Close()
	added, _, err := ImportManifestURL(srv.URL, stPath, srv.Client())
	if err != nil || added != 1 {
		t.Fatalf("expected 1 manifest app added, got %d err=%v", added, err)
	}

	mr := &mockRunner{
		bins: map[string]string{
			"brave-browser": "/usr/local/bin/brave-browser",
		},
		hasDRM: true,
	}
	ln := NewLauncher(tmp)
	ln.ProfileDir = prof
	ln.Runner = mr

	if _, err := ln.LaunchAppWithState(nat.ID, "", stPath, false); err != nil {
		t.Fatal(err)
	}
	if ln.Session().ID != nat.ID || mr.started[0].bin != nat.ExecPath {
		t.Fatalf("expected native launch %s, got session=%+v started=%+v", nat.ExecPath, ln.Session(), mr.started)
	}
	ln.Stop()

	if _, err := ln.LaunchApp("browser", "", false); err != nil {
		t.Fatal(err)
	}
	rawLS, err := os.ReadFile(filepath.Join(prof, "Local State"))
	if err != nil || !strings.Contains(string(rawLS), `"notice_acknowledged":true`) || !strings.Contains(string(rawLS), `"widevine_opted_in":true`) {
		t.Fatalf("expected Local State P3A + Widevine suppression, err=%v raw=%s", err, string(rawLS))
	}
}

func TestImportBundleAppsBiosConfigAndRoms(t *testing.T) {
	tmp := t.TempDir()
	stPath := filepath.Join(tmp, "state.json")
	arcDir := filepath.Join(tmp, "arcade")
	repo := arcade.NewRepository(arcDir, filepath.Join(tmp, "cores"))

	bundleDir := filepath.Join(tmp, "usb", "AegisBundle")
	_ = os.MkdirAll(filepath.Join(bundleDir, "bios"), 0o755)
	_ = os.MkdirAll(filepath.Join(bundleDir, "roms", "nes"), 0o755)
	_ = os.MkdirAll(filepath.Join(bundleDir, "apps"), 0o755)
	_ = os.WriteFile(filepath.Join(bundleDir, "bios", "neogeo.zip"), []byte("NEOBIOS"), 0o644)
	_ = os.WriteFile(filepath.Join(bundleDir, "roms", "nes", "Demo.nes"), []byte("NES"), 0o644)
	_ = os.WriteFile(filepath.Join(bundleDir, "apps", "myplayer"), []byte("#!/bin/sh\necho hi\n"), 0o644)

	manifest := `{
		"name": "Pack Demo",
		"apps": [
			{"name": "MiPlayer", "kind": "native", "package": "apps/myplayer", "color": "#EF4444"},
			{"name": "WebDemo", "kind": "webapp", "url": "https://stream.example.org", "color": "#38BDF8"}
		],
		"config": {
			"ui_theme": "amber",
			"osk_mode": "auto"
		},
		"bios_dir": "bios",
		"roms_dir": "roms"
	}`
	_ = os.WriteFile(filepath.Join(bundleDir, "aegis_bundle.json"), []byte(manifest), 0o644)

	resetPending()
	usb := []string{filepath.Join(tmp, "usb")}
	// A USB bundle brings ROMs and BIOS in at once, but apps and settings wait for the user.
	if cnt := AutoImportUSBBundles(usb, stPath, repo); cnt != 0 {
		t.Fatalf("a bundle with apps must wait for confirmation, got count %d", cnt)
	}
	if !repo.IsBiosPresent("neogeo.zip", "") {
		t.Fatalf("expected neogeo.zip copied to bios dir")
	}
	if len(repo.ScanGames()) != 1 {
		t.Fatalf("expected 1 imported ROM, got %+v", repo.ScanGames())
	}
	st := state.Load(stPath)
	if st.UITheme == "amber" || len(st.CustomApps) != 0 {
		t.Fatalf("apps and settings must not apply before confirmation: %+v", st)
	}
	pend := ListPending()
	if len(pend) != 1 || len(pend[0].Apps) != 2 || len(pend[0].ConfigKeys) != 2 {
		t.Fatalf("expected 1 pending request with 2 apps and 2 settings, got %+v", pend)
	}
	// Scanning again must not queue it twice nor redo the ROM import.
	_ = AutoImportUSBBundles(usb, stPath, repo)
	if len(ListPending()) != 1 {
		t.Fatalf("pending request duplicated: %+v", ListPending())
	}

	rep, err := ApprovePending(pend[0].ID, stPath, repo)
	if err != nil || rep.Failed != 0 || rep.AppsAdded != 2 || !rep.ConfigSaved {
		t.Fatalf("approve failed: %+v err=%v", rep, err)
	}
	st = state.Load(stPath)
	if st.UITheme != "amber" || len(st.CustomApps) != 2 {
		t.Fatalf("unexpected imported state: %+v", st)
	}
	if len(ListPending()) != 0 {
		t.Fatalf("approved request must leave the list")
	}
	// The bundle is closed now: a new scan does nothing.
	if cnt := AutoImportUSBBundles(usb, stPath, repo); cnt != 0 || len(ListPending()) != 0 {
		t.Fatalf("expected nothing after approval, got count=%d pending=%+v", cnt, ListPending())
	}
}
