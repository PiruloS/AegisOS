package remote

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func protectedMux(s *Server, paths []string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleLanding)
	mux.HandleFunc("/login", s.handleLogin)
	mux.HandleFunc("/api/status", s.handleAPIStatus)
	for _, p := range paths {
		switch p {
		case "/", "/login", "/api/status":
			continue
		}
		mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("STUB")) })
	}
	return s.protect(mux)
}

func doHdr(h http.Handler, method, target, remote, body string, cookie *http.Cookie, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.RemoteAddr = remote
	req.Host = "192.168.1.5:8765"
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// T-2: every route found in the source tree must ask for a login (401 or a redirect) with the PIN on, except the
// three that a phone needs before it can pair. A new route that slips past requireAuth fails here.
func TestEveryRouteNeedsLoginWhenPINIsOn(t *testing.T) {
	re := regexp.MustCompile(`Handle(?:Func)?\("(/[^"]*)"`)
	seen := map[string]bool{"/AegisRemote.apk": true, "/pair": true}
	root := filepath.Join("..", "..")
	for _, dir := range []string{"internal", "cmd"} {
		_ = filepath.Walk(filepath.Join(root, dir), func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			b, _ := os.ReadFile(p)
			for _, m := range re.FindAllStringSubmatch(string(b), -1) {
				seen[m[1]] = true
			}
			return nil
		})
	}
	if len(seen) < 15 {
		t.Fatalf("route scan found only %d routes; the walk is broken", len(seen))
	}
	open := map[string]bool{"/login": true, "/AegisRemote.apk": true, "/pair": true}
	s := newAuthServer(t)
	var paths []string
	for p := range seen {
		paths = append(paths, p)
	}
	h := protectedMux(s, paths)
	for p := range seen {
		if open[p] {
			continue
		}
		for _, m := range []string{http.MethodGet, http.MethodPost} {
			rec := doHdr(h, m, p, "192.168.1.60:5000", "", nil, nil)
			if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusSeeOther && rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s answered %d without a login", m, p, rec.Code)
			}
			if rec.Code == http.StatusOK {
				t.Errorf("%s %s is open", m, p)
			}
		}
	}
}

// Compatibility: the pairing and login steps the 1.2.x phone app and the current pages use keep working.
func TestOldClientFlowStillWorks(t *testing.T) {
	s := newAuthServer(t)
	h := protectedMux(s, nil)
	phone := "192.168.1.60:5000"
	if rec := doHdr(h, http.MethodGet, "/", phone, "", nil, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("landing without login: %d", rec.Code)
	}
	form := url.Values{"pin": {s.GetPIN()}, "next": {"/"}}.Encode()
	// app: no Origin; browser page: same-host Origin and Referer
	for _, hdr := range []map[string]string{nil, {"Origin": "http://192.168.1.5:8765", "Referer": "http://192.168.1.5:8765/login"}} {
		rec := doHdr(h, http.MethodPost, "/login", phone, form, nil, hdr)
		c := sessionOf(rec)
		if rec.Code != http.StatusSeeOther || c == nil {
			t.Fatalf("login failed: %d %v", rec.Code, hdr)
		}
		if rec := doHdr(h, http.MethodGet, "/api/status", phone, "", c, hdr); rec.Code != http.StatusOK {
			t.Fatalf("status with session: %d", rec.Code)
		}
	}
}

func TestCrossSiteRequestsAreRefused(t *testing.T) {
	s := newAuthServer(t)
	s.cfg.PINRequired = func() bool { return false } // worst case: no PIN
	h := protectedMux(s, []string{"/api/hw/bt/power", "/api/hw/autodetect"})
	evil := map[string]string{"Origin": "http://evil.example"}
	if rec := doHdr(h, http.MethodPost, "/api/hw/bt/power", "192.168.1.60:1", "{}", nil, evil); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site POST: %d", rec.Code)
	}
	if rec := doHdr(h, http.MethodPost, "/api/hw/bt/power", "192.168.1.60:1", "{}", nil, map[string]string{"Origin": "null"}); rec.Code != http.StatusForbidden {
		t.Fatalf("Origin null POST: %d", rec.Code)
	}
	if rec := doHdr(h, http.MethodGet, "/api/hw/bt/power", "192.168.1.60:1", "", nil, map[string]string{"Referer": "http://evil.example/x"}); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site GET with Referer: %d", rec.Code)
	}
	if rec := doHdr(h, http.MethodGet, "/api/hw/autodetect", "192.168.1.60:1", "", nil, nil); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("state change by GET: %d", rec.Code)
	}
	ok := map[string]string{"Origin": "http://192.168.1.5:8765"}
	if rec := doHdr(h, http.MethodPost, "/api/hw/autodetect", "192.168.1.60:1", "{}", nil, ok); rec.Code != http.StatusOK {
		t.Fatalf("same-site POST: %d", rec.Code)
	}
	if rec := doHdr(h, http.MethodPost, "/api/hw/autodetect", "192.168.1.60:1", "{}", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("app POST without Origin: %d", rec.Code)
	}
}

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	s := newAuthServer(t)
	h := protectedMux(s, nil)
	for _, p := range []string{"/login", "/", "/api/status"} {
		rec := doHdr(h, http.MethodGet, p, "192.168.1.60:1", "", nil, nil)
		for _, k := range []string{"Content-Security-Policy", "X-Frame-Options", "X-Content-Type-Options"} {
			if rec.Header().Get(k) == "" {
				t.Errorf("%s missing %s", p, k)
			}
		}
	}
}

func TestGlobalLimiterLocksEveryoneAndGrows(t *testing.T) {
	l := newAuthLimiter()
	for i := 0; i < globalFailMax; i++ {
		l.fail("10.0.0." + string(rune('a'+i))) // ten different addresses, one failure each
	}
	if !l.blocked("10.9.9.9") {
		t.Fatal("ten wrong PINs in a minute must lock a fresh address too")
	}
	first := l.lockUntil.Sub(time.Now())
	l.lockUntil = time.Time{} // the lock ran out
	for i := 0; i < globalFailMax; i++ {
		l.fail("10.1.0." + string(rune('a'+i)))
	}
	if second := l.lockUntil.Sub(time.Now()); second < first+30*time.Second {
		t.Fatalf("the lock must grow: %v then %v", first, second)
	}
}

func TestLimiterKeepsAtMostMaxKeys(t *testing.T) {
	l := newAuthLimiter()
	for i := 0; i < maxLimiterKeys*2; i++ {
		l.fail(strings.Repeat("x", 1) + time.Duration(i).String())
		l.lockUntil = time.Time{}
		l.global = nil
	}
	if len(l.fails) > maxLimiterKeys {
		t.Fatalf("limiter holds %d keys", len(l.fails))
	}
}

func TestSessionRenewsOnUse(t *testing.T) {
	w := newWebSessions()
	tok := w.create()
	w.mu.Lock()
	w.tokens[tok] = time.Now().Add(time.Minute)
	w.mu.Unlock()
	if !w.valid(tok) {
		t.Fatal("session should be valid")
	}
	w.mu.Lock()
	left := time.Until(w.tokens[tok])
	w.mu.Unlock()
	if left < sessionTTL-time.Minute {
		t.Fatalf("use must renew the session, %v left", left)
	}
	if sessionTTL != 2*time.Hour {
		t.Fatal("session length is 2 h")
	}
}
