package remote

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPINIsOffByDefaultSoNothingAsksForIt(t *testing.T) {
	// No PINRequired in the config: the default.
	s, err := NewServer(Config{StateDir: t.TempDir(), AssetsDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	h := authedMux(s)
	for _, path := range []string{"/apps", "/api/apps/export"} {
		rec := do(h, http.MethodGet, path, "192.168.1.80:1", "", nil)
		if rec.Code != http.StatusOK {
			t.Errorf("%s must open without a PIN by default, got %d", path, rec.Code)
		}
	}
	// The PIN stays hidden from the web even when it is not asked for.
	rec := do(h, http.MethodGet, "/", "192.168.1.80:1", "", nil)
	if strings.Contains(rec.Body.String(), s.GetPIN()) {
		t.Errorf("the landing page must not print the PIN")
	}
}

func TestSecuritySwitchTurnsThePINOnAndOff(t *testing.T) {
	var on atomic.Bool
	s, err := NewServer(Config{
		StateDir:       t.TempDir(),
		AssetsDir:      t.TempDir(),
		PINRequired:    func() bool { return on.Load() },
		SetPINRequired: func(v bool) { on.Store(v) },
	})
	if err != nil {
		t.Fatal(err)
	}
	h := authedMux2(s)
	const phone = "192.168.1.90:1"

	rec := do(h, http.MethodGet, "/api/security", phone, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"require_pin":false`) {
		t.Fatalf("the switch starts off: %d %s", rec.Code, rec.Body.String())
	}

	// A phone turns it on: it gets a session at once and keeps access; another device is asked for the PIN.
	rec = do(h, http.MethodPost, "/api/security", phone, `{"require_pin":true}`, nil)
	cookie := sessionOf(rec)
	if !on.Load() || cookie == nil {
		t.Fatalf("turning the PIN on must work and keep the phone logged in: on=%v cookie=%v", on.Load(), cookie)
	}
	if rec := do(h, http.MethodGet, "/apps", phone, "", cookie); rec.Code != http.StatusOK {
		t.Fatalf("the phone that turned it on keeps access: %d", rec.Code)
	}
	if rec := do(h, http.MethodGet, "/apps", "192.168.1.91:1", "", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("another device must be asked for the PIN: %d", rec.Code)
	}
	// An unknown device cannot switch it off.
	if rec := do(h, http.MethodPost, "/api/security", "192.168.1.91:1", `{"require_pin":false}`, nil); rec.Code != http.StatusUnauthorized || !on.Load() {
		t.Fatalf("only a logged in browser or the TV may turn the PIN off: %d on=%v", rec.Code, on.Load())
	}
	if rec := do(h, http.MethodPost, "/api/security", phone, `{"require_pin":false}`, cookie); rec.Code != http.StatusOK || on.Load() {
		t.Fatalf("a logged in browser can turn it off: %d on=%v", rec.Code, on.Load())
	}
}

// authedMux2 is authedMux plus the security switch.
func authedMux2(s *Server) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleLanding)
	mux.HandleFunc("/login", s.handleLogin)
	mux.HandleFunc("/api/security", s.handleSecurity)
	mux.HandleFunc("/apps", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("APPS")) })
	return s.requireAuth(mux)
}

func TestTCPRemoteAcceptsEmptyPINOnlyWhileThePINIsOptional(t *testing.T) {
	var on atomic.Bool
	sink := &recordedSink{}
	srv, err := NewServer(Config{
		StateDir:      t.TempDir(),
		AssetsDir:     t.TempDir(),
		HTTPAddr:      fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t)),
		TCPAddr:       fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t)),
		DiscoveryAddr: fmt.Sprintf("127.0.0.1:%d", freeUDPPort(t)),
		RetroUDPAddr:  "127.0.0.1:9",
		Sink:          sink,
		PINRequired:   func() bool { return on.Load() },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	addr := fmt.Sprintf("127.0.0.1:%d", srv.Snapshot().TCPPort)

	try := func(pin string) string {
		conn, err := net.Dial("tcp4", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		_, _ = conn.Write([]byte(fmt.Sprintf(`{"cmd":"auth","pin":"%s"}`+"\n", pin)))
		line, _ := bufio.NewReader(conn).ReadString('\n')
		return line
	}
	if got := try(""); !strings.Contains(got, `"ok":true`) {
		t.Fatalf("with the PIN off an empty PIN pairs: %s", got)
	}
	on.Store(true)
	if got := try(""); !strings.Contains(got, "invalid_pin") {
		t.Fatalf("with the PIN on an empty PIN must be refused: %s", got)
	}
	if got := try(srv.GetPIN()); !strings.Contains(got, `"ok":true`) {
		t.Fatalf("with the PIN on the right PIN still pairs: %s", got)
	}
}
