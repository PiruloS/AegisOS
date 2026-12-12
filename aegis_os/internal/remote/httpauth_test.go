package remote

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func newAuthServer(t *testing.T) *Server {
	t.Helper()
	srv, err := NewServer(Config{StateDir: t.TempDir(), AssetsDir: t.TempDir(),
		PINRequired: func() bool { return true }}) // the PIN is off by default; these tests turn it on
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

// do sends one request through the auth wrapper as if it came from remoteAddr.
func do(h http.Handler, method, target, remoteAddr, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.RemoteAddr = remoteAddr
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func authedMux(s *Server) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleLanding)
	mux.HandleFunc("/login", s.handleLogin)
	mux.HandleFunc("/api/status", s.handleAPIStatus)
	mux.HandleFunc("/apps", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("APPS")) })
	mux.HandleFunc("/api/apps/export", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("EXPORT")) })
	return s.requireAuth(mux)
}

func sessionOf(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie {
			return c
		}
	}
	return nil
}

func TestPagesNeedPINFromOtherDevicesButNotFromTheTV(t *testing.T) {
	s := newAuthServer(t)
	h := authedMux(s)
	const phone = "192.168.1.50:50000"

	rec := do(h, http.MethodGet, "/apps", phone, "", nil)
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login?next=") {
		t.Fatalf("a page must redirect to the login: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	rec = do(h, http.MethodGet, "/api/apps/export", phone, "", nil)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "login_required") || strings.Contains(rec.Body.String(), "EXPORT") {
		t.Fatalf("an API must answer 401 and give nothing: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(h, http.MethodGet, "/login", phone, "", nil); rec.Code != http.StatusOK {
		t.Fatalf("the login page must be reachable: %d", rec.Code)
	}
	if rec := do(h, http.MethodGet, "/apps", "127.0.0.1:40000", "", nil); rec.Code != http.StatusOK || rec.Body.String() != "APPS" {
		t.Fatalf("the TV itself needs no login: %d %s", rec.Code, rec.Body.String())
	}
}

func TestLoginWithPINGivesASessionCookie(t *testing.T) {
	s := newAuthServer(t)
	h := authedMux(s)
	const phone = "192.168.1.51:50000"

	bad := do(h, http.MethodPost, "/login", phone, "pin=0000&next=%2Fapps", nil)
	if bad.Code != http.StatusUnauthorized || sessionOf(bad) != nil {
		t.Fatalf("a wrong PIN must not log in: %d", bad.Code)
	}

	form := url.Values{"pin": {s.GetPIN()}, "next": {"/apps"}}.Encode()
	ok := do(h, http.MethodPost, "/login", phone, form, nil)
	c := sessionOf(ok)
	if ok.Code != http.StatusSeeOther || ok.Header().Get("Location") != "/apps" || c == nil {
		t.Fatalf("the right PIN must log in: %d %s", ok.Code, ok.Header().Get("Location"))
	}
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Errorf("the cookie must be HttpOnly and SameSite=Strict: %+v", c)
	}
	if rec := do(h, http.MethodGet, "/apps", phone, "", c); rec.Code != http.StatusOK || rec.Body.String() != "APPS" {
		t.Fatalf("a logged in browser must reach the page: %d", rec.Code)
	}
	if rec := do(h, http.MethodGet, "/apps", phone, "", &http.Cookie{Name: sessionCookie, Value: "forged"}); rec.Code != http.StatusSeeOther {
		t.Fatalf("a forged cookie must not work: %d", rec.Code)
	}

	// A new PIN logs every browser out.
	s.RegeneratePIN()
	if rec := do(h, http.MethodGet, "/apps", phone, "", c); rec.Code != http.StatusSeeOther {
		t.Fatalf("an old session must die with the old PIN: %d", rec.Code)
	}
}

func TestLoginCannotRedirectToAnotherSite(t *testing.T) {
	s := newAuthServer(t)
	h := authedMux(s)
	for _, next := range []string{"//evil.example", "https://evil.example", `/\evil.example`, ""} {
		form := url.Values{"pin": {s.GetPIN()}, "next": {next}}.Encode()
		rec := do(h, http.MethodPost, "/login", "192.168.1.52:1", form, nil)
		if loc := rec.Header().Get("Location"); loc != "/" {
			t.Errorf("next=%q must fall back to /, got %q", next, loc)
		}
	}
}

func TestWrongPINsAreThrottledEvenWithTheRightOneAfterwards(t *testing.T) {
	s := newAuthServer(t)
	h := authedMux(s)
	const attacker = "192.168.1.60:1234"
	for i := 0; i < maxLoginFails; i++ {
		if rec := do(h, http.MethodPost, "/login", attacker, "pin=1", nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("try %d: %d", i, rec.Code)
		}
	}
	right := url.Values{"pin": {s.GetPIN()}}.Encode()
	if rec := do(h, http.MethodPost, "/login", attacker, right, nil); rec.Code != http.StatusTooManyRequests || sessionOf(rec) != nil {
		t.Fatalf("the blocked address must wait, even with the right PIN: %d", rec.Code)
	}
	// Another device is not affected.
	if rec := do(h, http.MethodPost, "/login", "192.168.1.61:1", right, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("the block is per address: %d", rec.Code)
	}
}

func TestPINNeverLeavesTheTV(t *testing.T) {
	s := newAuthServer(t)
	h := authedMux(s)
	form := url.Values{"pin": {s.GetPIN()}}.Encode()
	cookie := sessionOf(do(h, http.MethodPost, "/login", "192.168.1.70:1", form, nil))
	if cookie == nil {
		t.Fatal("login failed")
	}
	rec := do(h, http.MethodGet, "/", "192.168.1.70:1", "", cookie)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), s.GetPIN()) {
		t.Fatalf("the landing page must not print the PIN: %d", rec.Code)
	}
	var snap map[string]any
	rec = do(h, http.MethodGet, "/api/status", "192.168.1.70:1", "", cookie)
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil || snap["pin"] != "" {
		t.Fatalf("/api/status must hide the PIN from other devices: %v %v", snap["pin"], err)
	}
	rec = do(h, http.MethodGet, "/api/status", "127.0.0.1:1", "", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil || snap["pin"] != s.GetPIN() {
		t.Fatalf("the TV itself may read the PIN: %v %v", snap["pin"], err)
	}
}

func TestTCPRemoteBlocksRepeatedWrongPINs(t *testing.T) {
	srv, _ := newPadServer(t)
	addr := fmt.Sprintf("127.0.0.1:%d", srv.Snapshot().TCPPort)
	wrong := func() string {
		conn, err := net.Dial("tcp4", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		br := bufio.NewReader(conn)
		last := ""
		for i := 0; i < 3; i++ {
			_, _ = conn.Write([]byte(`{"cmd":"auth","pin":"0001"}` + "\n"))
			line, err := br.ReadString('\n')
			if err != nil {
				break
			}
			last = line
		}
		return last
	}
	wrong() // 3 failures
	wrong() // 6 in total: past the limit
	conn, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	_, _ = conn.Write([]byte(fmt.Sprintf(`{"cmd":"auth","pin":"%s"}`+"\n", srv.GetPIN())))
	line, _ := bufio.NewReader(conn).ReadString('\n')
	if !strings.Contains(line, "too_many_attempts") {
		t.Fatalf("an address that guessed wrong too often must be refused even with the right PIN, got %q", line)
	}
}
