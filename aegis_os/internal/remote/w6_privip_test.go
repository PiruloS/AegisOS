package remote

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakePrivateIP makes the server think the TV has this address (or none, with "") until the test ends.
func fakePrivateIP(t *testing.T, ip string) {
	old := privateIP
	privateIP = func() net.IP { return net.ParseIP(ip) }
	t.Cleanup(func() { privateIP = old })
}

func TestFirstPrivateIPv4(t *testing.T) {
	for _, s := range []string{"10.0.0.5", "172.16.1.1", "172.31.255.1", "192.168.1.9", "169.254.3.4"} {
		if !isPrivateIPv4(net.ParseIP(s)) {
			t.Errorf("%s should be private", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "172.32.0.1", "172.15.0.1", "127.0.0.1", "0.0.0.0", "::1", "2001:db8::1", "100.64.0.1"} {
		if isPrivateIPv4(net.ParseIP(s)) {
			t.Errorf("%s should not be private", s)
		}
	}
	got := firstPrivateIPv4([]net.IP{net.ParseIP("8.8.8.8"), net.ParseIP("fe80::1"), net.ParseIP("192.168.0.7")})
	if got == nil || got.String() != "192.168.0.7" {
		t.Fatalf("got %v", got)
	}
	if firstPrivateIPv4([]net.IP{net.ParseIP("8.8.8.8")}) != nil || firstPrivateIPv4(nil) != nil {
		t.Fatal("public only or empty must give nil")
	}
}

// Without a private IPv4 the TV publishes no pair_* and no apk_url; the PIN and the IP stay for the screen.
func TestNoPairWithoutPrivateIP(t *testing.T) {
	assets := t.TempDir()
	if err := os.WriteFile(filepath.Join(assets, "AegisRemote.apk"), []byte("PK"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakePrivateIP(t, "")
	s, err := NewServer(Config{StateDir: t.TempDir(), AssetsDir: assets, TCPAddr: "127.0.0.1:18766"})
	if err != nil {
		t.Fatal(err)
	}
	snap := s.Snapshot()
	if snap.PairURL != "" || snap.PairQRBits != "" || snap.PairQRSize != 0 || snap.APKURL != "" || snap.APKQRBits != "" {
		t.Fatalf("must not publish pair/apk without a private IP: %+v", snap)
	}
	if snap.PIN == "" || snap.IP == "" {
		t.Fatalf("PIN and IP must stay: pin=%q ip=%q", snap.PIN, snap.IP)
	}
	// With a private IP the link carries it, not LocalIP().
	fakePrivateIP(t, "10.1.2.3")
	snap = s.Snapshot()
	if !strings.HasPrefix(snap.PairURL, "aegisremote://pair?host=10.1.2.3&") || !strings.HasPrefix(snap.APKURL, "http://10.1.2.3:") {
		t.Fatalf("private IP not used: %q %q", snap.PairURL, snap.APKURL)
	}
}
