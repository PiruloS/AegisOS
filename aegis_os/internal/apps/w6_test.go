package apps

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aegis/internal/arcade"
	"aegis/internal/state"
)

type failTransport struct{}

func (failTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("offline")
}

// noNet makes the favicon lookup fail at once, so tests never touch the network.
func noNet(t *testing.T) {
	t.Helper()
	old := faviconClient
	faviconClient = &http.Client{Transport: failTransport{}}
	t.Cleanup(func() { faviconClient = old })
}

func TestOldStateWithoutNewFieldsLoads(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	old := `{"custom_apps":[{"id":"web_1","name":"Old","short":"OLD","tag":"Web App","color":"#111111","url":"https://old.example"}]}`
	if err := os.WriteFile(p, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	var found *AppEntry
	for _, a := range Catalog(p) {
		if a.ID == "web_1" {
			a := a
			found = &a
		}
	}
	if found == nil || found.Kind != "webapp" || found.Widevine720p {
		t.Fatalf("old app: %+v", found)
	}
	// omitempty: saving an old app does not add the new keys.
	st := state.Load(p)
	if err := state.SaveAtomic(st, p); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "widevine_720p") {
		t.Fatalf("widevine_720p written for an old app: %s", b)
	}
}

func TestCreateCustomAppKindAndWidevine(t *testing.T) {
	noNet(t)
	p := filepath.Join(t.TempDir(), "state.json")
	capp, _, err := CreateCustomApp("https://www.netflix.com", "Netflix", "#E50914", p, CustomAppOpts{Widevine720p: true})
	if err != nil || !capp.Widevine720p || capp.Kind != "" {
		t.Fatalf("netflix: %+v %v", capp, err)
	}
	yt, _, err := CreateCustomApp("https://www.youtube.com/tv", "YouTube", "", p, CustomAppOpts{Kind: "YouTube"})
	if err != nil || yt.Kind != "youtube" {
		t.Fatalf("youtube: %+v %v", yt, err)
	}
	got := map[string]AppEntry{}
	for _, a := range Catalog(p) {
		got[a.ID] = a
	}
	if a := got[capp.ID]; !a.Widevine720p || a.Kind != "webapp" {
		t.Fatalf("catalog netflix: %+v", a)
	}
	if a := got[yt.ID]; a.Kind != "youtube" || a.Widevine720p {
		t.Fatalf("catalog youtube: %+v", a)
	}
	if _, _, err := CreateCustomApp("https://x.example", "X", "", p, CustomAppOpts{Kind: "native"}); err == nil || err.Error() != "invalid_kind" {
		t.Fatalf("native must be refused, got %v", err)
	}
}

func TestCreateCustomAppURLRules(t *testing.T) {
	noNet(t)
	p := filepath.Join(t.TempDir(), "state.json")
	if _, _, err := CreateCustomApp("http://example.com/x", "X", "", p); err == nil || err.Error() != "url_requires_https" {
		t.Fatalf("public http must be refused, got %v", err)
	}
	if _, _, err := CreateCustomApp("http://192.168.1.5:8080", "Casa", "", p); err != nil {
		t.Fatalf("local http must pass: %v", err)
	}
	if _, _, err := CreateCustomApp("ftp://example.com", "F", "", p); err == nil {
		t.Fatal("ftp must be refused")
	}
	if _, _, err := CreateCustomApp("", "E", "", p); err == nil {
		t.Fatal("empty url must be refused")
	}
}

func TestStreamingTemplates(t *testing.T) {
	want := map[string]struct {
		kind string
		wv   bool
		url  string
	}{
		"YouTube":     {"youtube", false, "https://www.youtube.com/tv"},
		"Netflix":     {"webapp", true, ""},
		"Disney+":     {"webapp", true, ""},
		"Max":         {"webapp", true, ""},
		"Prime Video": {"webapp", true, ""},
		"Crunchyroll": {"webapp", false, ""},
		"Pluto TV":    {"webapp", false, ""},
		"Twitch":      {"webapp", false, ""}, "Spotify": {"webapp", false, ""}, "YouTube Music": {"webapp", false, ""}, "Kick": {"webapp", false, ""},
		"Apple TV+": {"webapp", false, ""}, "Paramount+": {"webapp", false, ""}, "Stremio": {"webapp", false, ""},
	}
	tpl := StreamingTemplates()
	if len(tpl) != 14 {
		t.Fatalf("want 14 templates, got %d", len(tpl))
	}
	for _, e := range tpl {
		w, ok := want[e.Name]
		if !ok || e.Kind != w.kind || e.Widevine720p != w.wv || (w.url != "" && e.URL != w.url) {
			t.Fatalf("template %s: %+v", e.Name, e)
		}
		if !strings.HasPrefix(e.URL, "https://") || !strings.HasPrefix(e.Color, "#") {
			t.Fatalf("template %s url/color: %+v", e.Name, e)
		}
	}
}

func TestAddStreamingAppsNoNetworkAndIdempotent(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	// Nothing is installed by itself.
	for _, a := range Catalog(p) {
		if strings.HasPrefix(a.ID, "stream_") {
			t.Fatalf("template installed on its own: %s", a.ID)
		}
	}
	added, _ := AddStreamingApps(p)
	if len(added) != 14 {
		t.Fatalf("added %v", added)
	}
	again, _ := AddStreamingApps(p)
	if len(again) != 0 {
		t.Fatalf("second call added %v", again)
	}
	n := 0
	for _, a := range Catalog(p) {
		if a.ID == "stream_netflix" && (!a.Widevine720p || a.Kind != "webapp") {
			t.Fatalf("netflix: %+v", a)
		}
		if a.ID == "stream_youtube" && a.Kind != "youtube" {
			t.Fatalf("youtube: %+v", a)
		}
		if strings.HasPrefix(a.ID, "stream_") {
			n++
		}
	}
	if n != 14 {
		t.Fatalf("catalog has %d streaming apps", n)
	}
}

func TestImportOldBundleWithSevenApps(t *testing.T) {
	noNet(t)
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "usb", "AegisBundle")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Old bundle: no widevine_720p key anywhere.
	manifest := `{"name":"Viejo","apps":[
{"name":"YouTube","kind":"youtube","url":"https://www.youtube.com/tv","color":"#FF0000"},
{"name":"Netflix","kind":"webapp","url":"https://www.netflix.com","color":"#E50914"},
{"name":"Disney+","kind":"webapp","url":"https://www.disneyplus.com","color":"#113CCF"},
{"name":"Max","kind":"webapp","url":"https://play.max.com","color":"#002BE7"},
{"name":"Prime Video","kind":"webapp","url":"https://www.primevideo.com","color":"#00A8E1"},
{"name":"Crunchyroll","kind":"webapp","url":"https://www.crunchyroll.com","color":"#F47521"},
{"name":"Pluto TV","kind":"webapp","url":"https://pluto.tv","color":"#FFD400"}]}`
	if err := os.WriteFile(filepath.Join(dir, "aegis_bundle.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	sp := filepath.Join(tmp, "state.json")
	repo := arcade.NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	rep, err := ImportBundle(dir, sp, repo, false)
	if err != nil {
		t.Fatal(err)
	}
	if rep.AppsAdded != 7 || rep.Failed != 0 {
		t.Fatalf("report: %+v", rep)
	}
	byName := map[string]AppEntry{}
	for _, a := range Catalog(sp) {
		byName[a.Name] = a
	}
	for name, wv := range map[string]bool{"Netflix": true, "Disney+": true, "Max": true, "Prime Video": true, "Crunchyroll": false, "Pluto TV": false, "YouTube": false} {
		a, ok := byName[name]
		if !ok || a.Widevine720p != wv {
			t.Fatalf("%s: %+v", name, a)
		}
	}
	if byName["YouTube"].Kind != "youtube" || byName["Netflix"].Kind != "webapp" || byName["Netflix"].ColorHex != "#E50914" {
		t.Fatalf("kind/color lost: %+v %+v", byName["YouTube"], byName["Netflix"])
	}
}

func TestExportKeepsKindAndWidevine(t *testing.T) {
	e := ManifestAppEntry{Kind: "youtube", Widevine720p: true}
	if webKind(e.Kind) != "youtube" || webKind("native") != "webapp" || webKind("") != "webapp" {
		t.Fatal("webKind")
	}
}

func TestBrowserEarlyExitPublishesLaunchError(t *testing.T) {
	noNet(t)
	sp := filepath.Join(t.TempDir(), "state.json")
	AddStreamingApps(sp)
	mr := &mockRunner{bins: map[string]string{"brave-browser": "/usr/bin/brave-browser"}}
	ln := NewLauncher(t.TempDir())
	ln.Runner = mr
	if ln.LastLaunchError() != nil {
		t.Fatal("error before any launch")
	}
	if _, err := ln.LaunchAppWithState("stream_pluto", "", sp, false); err != nil {
		t.Fatal(err)
	}
	_ = mr.procs[0].Stop() // the browser ends by itself
	var le *LaunchError
	for i := 0; i < 100 && le == nil; i++ {
		time.Sleep(10 * time.Millisecond)
		le = ln.LastLaunchError()
	}
	if le == nil || le.Code != LaunchBrowserExited || le.AppID != "stream_pluto" || le.Title == "" || le.Msg == "" || le.TitleEN == "" || le.MsgEN == "" {
		t.Fatalf("launch error: %+v", le)
	}
	first := le.Seq
	if _, err := ln.LaunchAppWithState("stream_pluto", "", sp, false); err != nil {
		t.Fatal(err)
	}
	_ = mr.procs[1].Stop()
	for i := 0; i < 100 && ln.LastLaunchError().Seq == first; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if ln.LastLaunchError().Seq != first+1 {
		t.Fatalf("seq did not grow: %d -> %d", first, ln.LastLaunchError().Seq)
	}
}

func TestNoLaunchErrorWhenStoppedOrLate(t *testing.T) {
	noNet(t)
	sp := filepath.Join(t.TempDir(), "state.json")
	AddStreamingApps(sp)
	mr := &mockRunner{bins: map[string]string{"brave-browser": "/usr/bin/brave-browser"}}
	ln := NewLauncher(t.TempDir())
	ln.Runner = mr
	if _, err := ln.LaunchAppWithState("stream_pluto", "", sp, false); err != nil {
		t.Fatal(err)
	}
	ln.Stop() // asked by the user
	time.Sleep(100 * time.Millisecond)
	if ln.LastLaunchError() != nil {
		t.Fatalf("Stop must not be an error: %+v", ln.LastLaunchError())
	}
	old := earlyExitWindow
	earlyExitWindow = 20 * time.Millisecond
	t.Cleanup(func() { earlyExitWindow = old })
	if _, err := ln.LaunchAppWithState("stream_pluto", "", sp, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	_ = mr.procs[1].Stop() // ends after the window
	time.Sleep(100 * time.Millisecond)
	if ln.LastLaunchError() != nil {
		t.Fatalf("late exit must not be an error: %+v", ln.LastLaunchError())
	}
}
