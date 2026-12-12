package remote

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestServesAPIFromAssetsWithoutPIN(t *testing.T) {
	assets := t.TempDir()
	apk := bytes.Repeat([]byte("PK-aegis-apk-"), 5000)
	if err := os.WriteFile(filepath.Join(assets, "AegisRemote.apk"), apk, 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(Config{StateDir: t.TempDir(), AssetsDir: assets, PINRequired: func() bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleLanding)
	mux.HandleFunc("/AegisRemote.apk", s.handleAPK)
	h := s.requireAuth(mux)
	const phone = "192.168.1.50:50000"

	rec := do(h, http.MethodGet, "/AegisRemote.apk", phone, "", nil) // PIN is on, no cookie
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/vnd.android.package-archive" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("bad APK reply: %d %v", rec.Code, rec.Header())
	}
	if len(rec.Body.Bytes()) != len(apk) || sha256.Sum256(rec.Body.Bytes()) != sha256.Sum256(apk) {
		t.Fatalf("APK size/SHA-256 differ: got %d bytes, want %d", rec.Body.Len(), len(apk))
	}
	rec = do(h, http.MethodHead, "/AegisRemote.apk", phone, "", nil)
	if rec.Code != 200 || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != fmt.Sprint(len(apk)) {
		t.Fatalf("HEAD: %d len=%d cl=%q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Length"))
	}
	req, _ := http.NewRequest(http.MethodGet, "/AegisRemote.apk", nil)
	req.RemoteAddr = phone
	req.Header.Set("Range", "bytes=5-14")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusPartialContent || !bytes.Equal(rr.Body.Bytes(), apk[5:15]) {
		t.Fatalf("Range: %d %q", rr.Code, rr.Body.String())
	}
}

func TestAPKMissingGives404Text(t *testing.T) {
	s, _ := NewServer(Config{StateDir: t.TempDir(), AssetsDir: t.TempDir()})
	rec := do(http.HandlerFunc(s.handleAPK), http.MethodGet, "/AegisRemote.apk", "192.168.1.50:1", "", nil)
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), "AegisRemote.apk") || strings.Contains(strings.ToLower(rec.Body.String()), "<html") {
		t.Fatalf("missing APK must be a plain 404: %d %q", rec.Code, rec.Body.String())
	}
}

// TestAPK110Contract pins what the APK 1.1.0 and the TV rely on: the auth reply, the status fields and the commands.
func TestAPK110Contract(t *testing.T) {
	tcpPort, discPort, httpPort := freeTCPPort(t), freeUDPPort(t), freeTCPPort(t)
	on := false
	s, err := NewServer(Config{
		StateDir: t.TempDir(), AssetsDir: t.TempDir(),
		HTTPAddr:      fmt.Sprintf("127.0.0.1:%d", httpPort),
		TCPAddr:       fmt.Sprintf("127.0.0.1:%d", tcpPort),
		DiscoveryAddr: fmt.Sprintf("127.0.0.1:%d", discPort),
		Sink:          &recordedSink{},
		PINRequired:   func() bool { return on },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	status := func() map[string]any {
		resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/status", httpPort))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := status()
	for _, k := range []string{"pin", "ip", "http_port", "tcp_port", "discovery_port", "connected_count", "active_mode", "active_console", "protocol_version", "pin_enabled"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("/api/status lost field %q: %v", k, m)
		}
	}
	if m["protocol_version"] != float64(3) || m["pin_enabled"] != false {
		t.Fatalf("protocol_version/pin_enabled: %v %v", m["protocol_version"], m["pin_enabled"])
	}
	on = true
	if status()["pin_enabled"] != true {
		t.Fatal("pin_enabled must follow the PIN switch")
	}

	conn, err := net.Dial("tcp4", fmt.Sprintf("127.0.0.1:%d", tcpPort))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	br := bufio.NewReader(conn)
	_, _ = fmt.Fprintf(conn, `{"cmd":"auth","pin":"%s","player":2}`+"\n", s.GetPIN())
	line, _ := br.ReadString('\n')
	var auth map[string]any
	if json.Unmarshal([]byte(line), &auth) != nil || auth["ok"] != true || auth["cmd"] != "auth" || auth["version"] != float64(3) || auth["player"] != float64(2) {
		t.Fatalf("auth reply changed: %s", line)
	}
	if line, _ = br.ReadString('\n'); !strings.Contains(line, `"event":"console"`) || !strings.Contains(line, `"system"`) {
		t.Fatalf("console event changed: %s", line)
	}
	_, _ = conn.Write([]byte(`{"cmd":"ping"}` + "\n"))
	if line, _ = br.ReadString('\n'); !strings.Contains(line, `"cmd":"pong"`) {
		t.Fatalf("pong changed: %s", line)
	}
	for _, c := range []string{"mouse_move", "mouse_btn", "mouse_wheel", "pad_btn", "pad_hat", "pad_axis", "key", "media", "text_live", "launch", "mode", "retro"} {
		if !strings.Contains(sourceOfCommands(t), `case "`+c+`"`) {
			t.Fatalf("command %q is no longer handled", c)
		}
	}
}

func sourceOfCommands(t *testing.T) string {
	b, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPINFileIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix file modes do not apply on Windows")
	}
	dir := filepath.Join(t.TempDir(), "state")
	s, err := NewServer(Config{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(s.pinFile()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("PIN file mode: %v %v", fi, err)
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Fatalf("state dir mode: %v", fi.Mode().Perm())
	}
	// An old 0644 file is tightened when the PIN is saved again.
	_ = os.Chmod(s.pinFile(), 0o644)
	s.RegeneratePIN()
	if fi, _ := os.Stat(s.pinFile()); fi.Mode().Perm() != 0o600 {
		t.Fatalf("PIN file mode after regenerate: %v", fi.Mode().Perm())
	}
}
