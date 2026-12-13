package remote

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func landingBody(t *testing.T, assets string) string {
	t.Helper()
	fakePrivateIP(t, "192.168.1.20")
	s, err := NewServer(Config{StateDir: t.TempDir(), AssetsDir: assets})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.handleLanding(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	return rec.Body.String()
}

func TestLandingShowsAPKButtonFirst(t *testing.T) {
	assets := t.TempDir()
	if err := os.WriteFile(filepath.Join(assets, "AegisRemote.apk"), []byte("PK"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := landingBody(t, assets)
	btn := strings.Index(b, "Descargar app AegisRemote (APK)")
	if btn < 0 || !strings.Contains(b, "href='/AegisRemote.apk'") {
		t.Fatalf("APK button missing")
	}
	if btn > strings.Index(b, "href='/apps'") {
		t.Fatalf("APK button must come before the other buttons")
	}
	if !strings.Contains(b, "permite instalar apps desconocidas para el navegador") {
		t.Fatalf("install hint missing")
	}
	// 0.9.0: APK 1.2.4 has a new signature; the old app must be uninstalled first (es + en, next to the button)
	sig := strings.Index(b, "desinstálala primero (la firma cambió)")
	if sig < btn || !strings.Contains(b, "uninstall it first (the signature changed)") {
		t.Fatalf("signature notice missing or before the button")
	}
}

func TestLandingWithoutAPKShowsNotice(t *testing.T) {
	b := landingBody(t, t.TempDir())
	if strings.Contains(b, "Descargar app AegisRemote") || strings.Contains(b, "href='/AegisRemote.apk'") {
		t.Fatalf("button must not show without an APK")
	}
	if !strings.Contains(b, "no esta en esta TV") {
		t.Fatalf("notice missing")
	}
}

func TestLandingUsesPaletteVariables(t *testing.T) {
	b := landingBody(t, t.TempDir())
	for _, want := range []string{"--accent:#E07A5F", "prefers-color-scheme:light", "min-height:48px"} {
		if !strings.Contains(b, want) {
			t.Errorf("landing lacks %q", want)
		}
	}
}
