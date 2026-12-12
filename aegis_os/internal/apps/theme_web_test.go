package apps

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aegis/internal/state"
)

func themeServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	sp := filepath.Join(t.TempDir(), "state.json")
	state.SaveAtomic(state.Load(sp), sp)
	mux := http.NewServeMux()
	RegisterThemeRoutes(mux, sp, nil)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, sp
}

func postJSON(t *testing.T, url, body string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestThemeEditorApplyRefuseUndoAndExport(t *testing.T) {
	srv, sp := themeServer(t)

	// Changes need POST.
	resp, _ := http.Get(srv.URL + "/api/theme/apply")
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET apply must be refused, got %d", resp.StatusCode)
	}

	// White background: the TV text (white) would not be readable -> refused, nothing saved.
	code, out := postJSON(t, srv.URL+"/api/theme/apply", `{"name":"Blanco","bg_top":"#ffffff","bg_bottom":"#ffffff"}`)
	if code != http.StatusBadRequest || out["ok"] != false || out["checks"] == nil {
		t.Fatalf("unreadable theme must be refused with the checks: %d %v", code, out)
	}
	if state.Load(sp).CustomTheme != nil {
		t.Fatal("refused theme must not be saved")
	}
	// Bad color text is refused too.
	if code, _ := postJSON(t, srv.URL+"/api/theme/apply", `{"primary":"rojo"}`); code != http.StatusBadRequest {
		t.Fatalf("bad hex must be refused, got %d", code)
	}

	// The check endpoint measures without saving.
	code, out = postJSON(t, srv.URL+"/api/theme/check", `{"bg_top":"#ffffff"}`)
	if code != 200 || out["ok"] != true || state.Load(sp).CustomTheme != nil {
		t.Fatalf("check must answer and not save: %d %v", code, out)
	}

	// A gallery theme is accepted and becomes active.
	g := ThemeGallery[0].Colors
	b, _ := json.Marshal(g)
	code, out = postJSON(t, srv.URL+"/api/theme/apply", string(b))
	if code != 200 || out["ok"] != true {
		t.Fatalf("gallery theme refused: %d %v", code, out)
	}
	cur := state.Load(sp)
	if cur.UITheme != "custom" || cur.CustomTheme == nil || cur.CustomTheme.Name != g.Name {
		t.Fatalf("theme not active: %+v", cur)
	}

	// Export gives an importable package.
	resp, err := http.Get(srv.URL + "/api/theme/export")
	if err != nil {
		t.Fatal(err)
	}
	var bundle struct {
		Name   string `json:"name"`
		Config struct {
			CustomTheme state.ThemeColors `json:"custom_theme"`
		} `json:"config"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&bundle)
	resp.Body.Close()
	if bundle.Config.CustomTheme.Primary != g.Primary || !strings.Contains(resp.Header.Get("Content-Disposition"), "aegis_bundle.json") {
		t.Fatalf("bad export: %+v", bundle)
	}

	// Undo goes back to the theme before (the default one).
	if code, _ := postJSON(t, srv.URL+"/api/theme/undo", `{}`); code != 200 {
		t.Fatalf("undo failed: %d", code)
	}
	if cur := state.Load(sp); cur.UITheme != "aegis" || cur.CustomTheme != nil {
		t.Fatalf("undo did not restore: %+v", cur)
	}
	if code, out := postJSON(t, srv.URL+"/api/theme/undo", `{}`); code != 400 || out["error"] != "no_backup" {
		t.Fatalf("second undo must say no_backup: %d %v", code, out)
	}

	// Built-in themes and size.
	if code, _ := postJSON(t, srv.URL+"/api/theme/builtin", `{"id":"emerald"}`); code != 200 || state.Load(sp).UITheme != "emerald" {
		t.Fatal("builtin theme not applied")
	}
	if code, _ := postJSON(t, srv.URL+"/api/theme/builtin", `{"id":"neon"}`); code != 400 {
		t.Fatal("unknown builtin must be refused")
	}
	if code, _ := postJSON(t, srv.URL+"/api/theme/scale", `{"pct":125}`); code != 200 || state.Load(sp).UIScalePct != 125 {
		t.Fatal("size 125 not applied")
	}
	if code, _ := postJSON(t, srv.URL+"/api/theme/scale", `{"pct":127}`); code != 400 {
		t.Fatal("size 127 must be refused")
	}
}

func TestThemeEditorPageIsSafe(t *testing.T) {
	if strings.Contains(themeEditorHTML, "innerHTML") {
		t.Fatal("the editor must not use innerHTML (theme names come from data)")
	}
	srv, _ := themeServer(t)
	resp, err := http.Get(srv.URL + "/theme")
	if err != nil || resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("page not served: %v %v", err, resp)
	}
	resp.Body.Close()
}

// The gallery offered on the web and the packages in themes/ must be the same themes.
func TestGalleryMatchesShippedThemeFiles(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range ThemeGallery {
		raw, err := os.ReadFile(filepath.Join("..", "..", "themes", p.ID, "aegis_bundle.json"))
		if err != nil {
			t.Fatalf("gallery theme %s has no themes/%s/aegis_bundle.json: %v", p.ID, p.ID, err)
		}
		var b struct {
			Description string `json:"description"`
			Config      struct {
				CustomTheme state.ThemeColors `json:"custom_theme"`
			} `json:"config"`
		}
		if err := json.Unmarshal(raw, &b); err != nil {
			t.Fatal(err)
		}
		if b.Config.CustomTheme != p.Colors || b.Description != p.Description {
			t.Fatalf("themes/%s differs from the gallery:\nfile    %+v\ngallery %+v", p.ID, b.Config.CustomTheme, p.Colors)
		}
		if _, _, err := state.SaveCustomTheme(filepath.Join(t.TempDir(), "s.json"), p.Colors); err != nil {
			t.Fatalf("gallery theme %s must pass the TV readability rules: %v", p.ID, err)
		}
		seen[p.ID] = true
	}
	dirs, _ := filepath.Glob(filepath.Join("..", "..", "themes", "*"))
	for _, d := range dirs {
		if !seen[filepath.Base(d)] {
			t.Fatalf("themes/%s is not in the web gallery", filepath.Base(d))
		}
	}
}
