package remote

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aegis/internal/qr"
)

// W5: the pairing QR says aegisremote://pair?host=&port=&pin= (APK 1.2). The APK 1.1.0 contract fields stay as they were.
func TestSnapshotPairQR(t *testing.T) {
	fakePrivateIP(t, "192.168.1.20")
	s, err := NewServer(Config{StateDir: t.TempDir(), TCPAddr: "127.0.0.1:18766"})
	if err != nil {
		t.Fatal(err)
	}
	snap := s.Snapshot()
	want := fmt.Sprintf("aegisremote://pair?host=%s&port=%d&pin=%s", "192.168.1.20", snap.TCPPort, snap.PIN)
	if snap.TCPPort == 0 || snap.PairURL != want {
		t.Fatalf("pair_url=%q want %q", snap.PairURL, want)
	}
	sz, bits, _ := qr.Encode(want)
	if snap.PairQRSize != sz || snap.PairQRBits != bits || len(bits) != sz*sz {
		t.Fatalf("pair QR differs from qr.Encode(pair_url)")
	}
	if snap.PairQRBits == snap.QRBits {
		t.Fatalf("pair QR must differ from the landing QR")
	}
	b, _ := json.Marshal(snap)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	for _, k := range []string{"pin", "ip", "http_port", "tcp_port", "protocol_version", "pin_enabled", "qr_size", "qr_bits", "pair_url", "pair_qr_size", "pair_qr_bits"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("missing field %s", k)
		}
	}
	if m["protocol_version"] != float64(ProtocolVersion) {
		t.Fatalf("protocol version must not change for an additive field")
	}
	// A new PIN changes the pair URL and its QR.
	old := snap.PairQRBits
	s.RegeneratePIN()
	again := s.Snapshot()
	if again.PairQRBits == old || !strings.Contains(again.PairURL, "pin="+again.PIN) {
		t.Fatalf("pair QR must follow the PIN: %q", again.PairURL)
	}
}

// W5: /pair needs no login, repeats only the PIN of the link, and rejects a link without a good PIN.
func TestPairPage(t *testing.T) {
	s, err := NewServer(Config{StateDir: t.TempDir(), TCPAddr: "127.0.0.1:18766", PINRequired: func() bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	get := func(target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", target, nil)
		req.Host = "192.168.1.50:8765"
		req.RemoteAddr = "192.168.1.9:5555" // not loopback: the PIN gate applies to any other page
		rec := httptest.NewRecorder()
		s.requireAuth(http.HandlerFunc(s.handlePair)).ServeHTTP(rec, req)
		return rec
	}
	ok := get("/pair?pin=1234&port=8766")
	body := ok.Body.String()
	if ok.Code != 200 || !strings.Contains(body, "aegisremote://pair?host=192.168.1.50&amp;port=8766&amp;pin=1234") || !strings.Contains(body, "/AegisRemote.apk") {
		t.Fatalf("pair page: %d %s", ok.Code, body)
	}
	if pin := s.GetPIN(); pin != "1234" && strings.Contains(body, pin) {
		t.Fatal("the page must not show the TV's own PIN")
	}
	// W5 fix: no pin (or a bad one) gives a link without pin; the page never prints the TV's PIN.
	for _, odd := range []string{"/pair", "/pair?pin=12", "/pair?pin=12ab"} {
		r := get(odd)
		if r.Code != 200 || strings.Contains(r.Body.String(), "pin=") {
			t.Fatalf("%s: code %d %s", odd, r.Code, r.Body.String())
		}
	}
	// A name is not a private IPv4: the link uses the TV's own address, or a clear text without one.
	fakePrivateIP(t, "192.168.1.20")
	req := httptest.NewRequest("GET", "/pair", nil)
	req.Host = "aegis.local:8765"
	rec := httptest.NewRecorder()
	s.handlePair(rec, req)
	if b := rec.Body.String(); rec.Code != 200 || !strings.Contains(b, "host=192.168.1.20") || strings.Contains(b, "aegis.local") {
		t.Fatalf("name host: %d %s", rec.Code, b)
	}
	fakePrivateIP(t, "")
	rec = httptest.NewRecorder()
	s.handlePair(rec, req)
	if rec.Code != 400 {
		t.Fatalf("no address: %d", rec.Code)
	}
}

// W5 fix M-1: /api/status from another machine carries no PIN, no pair link and no pair QR.
func TestAPIStatusHidesPairFromOthers(t *testing.T) {
	fakePrivateIP(t, "192.168.1.20")
	s, err := NewServer(Config{StateDir: t.TempDir(), TCPAddr: "127.0.0.1:18766"})
	if err != nil {
		t.Fatal(err)
	}
	get := func(remote string) RemoteSnapshot {
		req := httptest.NewRequest("GET", "/api/status", nil)
		req.RemoteAddr = remote
		rec := httptest.NewRecorder()
		s.handleAPIStatus(rec, req)
		var sn RemoteSnapshot
		_ = json.Unmarshal(rec.Body.Bytes(), &sn)
		return sn
	}
	o := get("192.168.1.9:5555")
	if o.PIN != "" || o.PairURL != "" || o.PairQRSize != 0 || o.PairQRBits != "" {
		t.Fatalf("leak to another machine: %+v", o)
	}
	if l := get("127.0.0.1:5555"); l.PIN == "" || l.PairURL == "" {
		t.Fatalf("the TV itself must see them")
	}
}
