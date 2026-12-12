package remote

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aegis/internal/arcade"
)

// The phone app sends a game the same way as FileSender.java: raw body, X-Filename, system=auto. With the PIN on
// the first try gets 401, then it logs in with the remote's PIN and sends again with the session cookie.
func TestPhoneSendsAGameWithThePINOn(t *testing.T) {
	s := newAuthServer(t)
	dir := t.TempDir()
	repo := arcade.NewRepository(filepath.Join(dir, "arcade"), filepath.Join(dir, "cores"))
	mux := http.NewServeMux()
	mux.HandleFunc("/login", s.handleLogin)
	(&arcade.WebManager{Repo: repo}).RegisterRoutes(mux)
	h := s.requireAuth(mux)
	const phone = "192.168.1.60:50000"

	upload := func(c *http.Cookie) (int, map[string]any) {
		rec := do(h, http.MethodPost, "/api/arcade/upload?target=rom&system=auto", phone, "NES\x1a data", c)
		// do() sets a form content type for POST; the handler reads the raw body anyway.
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	// X-Filename is set through a small wrapper, like the app does.
	h = withHeader(h, "X-Filename", url.PathEscape("Super Mario Bros.nes"))

	if code, out := upload(nil); code != http.StatusUnauthorized || out["error"] != "login_required" {
		t.Fatalf("without login the upload must answer 401: %d %v", code, out)
	}
	login := do(h, http.MethodPost, "/login", phone, url.Values{"pin": {s.GetPIN()}, "next": {"/"}}.Encode(), nil)
	c := sessionOf(login)
	if c == nil {
		t.Fatalf("login with the remote PIN must give the session cookie: %d", login.Code)
	}
	if code, out := upload(c); code != http.StatusOK || out["system"] != "nes" {
		t.Fatalf("with the cookie the game must be stored: %d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(repo.RomsDir(), "nes", "Super Mario Bros.nes")); err != nil {
		t.Fatal("game not on disk")
	}
	if !strings.Contains(login.Header().Get("Set-Cookie"), sessionCookie+"=") {
		t.Fatal("the cookie must be named as the app expects (aegis_session)")
	}
}

func withHeader(h http.Handler, k, v string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set(k, v)
		h.ServeHTTP(w, r)
	})
}
