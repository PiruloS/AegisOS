package remote

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type recordedSink struct {
	mu       sync.Mutex
	moves    [][2]int32
	wheels   []int32
	clicks   []int
	btns     [][2]int
	padBtns  [][3]int
	padHats  [][3]int32
	padAxes  [][3]int32
	padAxes2 [][3]int32
	released []int
	keyTaps  []uint16
	chords   []struct {
		shift bool
		code  uint16
	}
	combos []keyCombo
}

func (r *recordedSink) MoveMouse(dx, dy int32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.moves = append(r.moves, [2]int32{dx, dy})
}
func (r *recordedSink) MouseWheel(dy int32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.wheels = append(r.wheels, dy)
}
func (r *recordedSink) MouseBtn(btn int, down bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := 0
	if down {
		d = 1
	}
	r.btns = append(r.btns, [2]int{btn, d})
}
func (r *recordedSink) MouseClick(btn int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clicks = append(r.clicks, btn)
}
func (r *recordedSink) PadBtn(slot int, code uint16, down bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := 0
	if down {
		d = 1
	}
	r.padBtns = append(r.padBtns, [3]int{slot, int(code), d})
}
func (r *recordedSink) PadHat(slot int, hx, hy int32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.padHats = append(r.padHats, [3]int32{int32(slot), hx, hy})
}
func (r *recordedSink) PadAxis(slot int, ax, ay int32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.padAxes = append(r.padAxes, [3]int32{int32(slot), ax, ay})
}
func (r *recordedSink) PadAxis2(slot int, rx, ry int32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.padAxes2 = append(r.padAxes2, [3]int32{int32(slot), rx, ry})
}
func (r *recordedSink) PadReleaseAll(slot int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.released = append(r.released, slot)
}
func (r *recordedSink) KeyTap(code uint16) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keyTaps = append(r.keyTaps, code)
}
func (r *recordedSink) KeyChord(shift bool, code uint16) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.chords = append(r.chords, struct {
		shift bool
		code  uint16
	}{shift, code})
}
func (r *recordedSink) KeyCombo(mods []uint16, code uint16) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.combos = append(r.combos, keyCombo{mods: append([]uint16(nil), mods...), code: code})
}
func (r *recordedSink) Close() {}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return p
}

func freeUDPPort(t *testing.T) int {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := pc.LocalAddr().(*net.UDPAddr).Port
	_ = pc.Close()
	return p
}

func TestRemoteProtocolEndToEnd(t *testing.T) {
	stateDir := t.TempDir()
	assetsDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(assetsDir, "AegisRemote.apk"), []byte("FAKEAPK"), 0o644)

	retroSock, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer retroSock.Close()

	httpPort := freeTCPPort(t)
	tcpPort := freeTCPPort(t)
	discPort := freeUDPPort(t)

	sink := &recordedSink{}
	srv, err := NewServer(Config{
		StateDir:      stateDir,
		AssetsDir:     assetsDir,
		HTTPAddr:      fmt.Sprintf("127.0.0.1:%d", httpPort),
		TCPAddr:       fmt.Sprintf("127.0.0.1:%d", tcpPort),
		DiscoveryAddr: fmt.Sprintf("127.0.0.1:%d", discPort),
		RetroUDPAddr:  retroSock.LocalAddr().String(),
		EnableMDNS:    false,
		Sink:          sink,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	pin := srv.GetPIN()
	if len(pin) != 4 {
		t.Fatalf("expected 4-digit PIN, got %q", pin)
	}

	// 1. UDP Discovery
	dc, err := net.Dial("udp4", fmt.Sprintf("127.0.0.1:%d", discPort))
	if err != nil {
		t.Fatal(err)
	}
	_ = dc.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = dc.Write([]byte(DiscoveryMagic))
	buf := make([]byte, 512)
	n, err := dc.Read(buf)
	_ = dc.Close()
	if err != nil {
		t.Fatal(err)
	}
	var discResp map[string]any
	if err := json.Unmarshal(buf[:n], &discResp); err != nil {
		t.Fatal(err)
	}
	if discResp["app"] != "aegis_remote" || int(discResp["port"].(float64)) != tcpPort {
		t.Fatalf("unexpected discovery reply: %v", discResp)
	}

	// 2. HTTP Landing & APK
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/", httpPort))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	// The PIN is shown on the TV only: the web page must never print it.
	if strings.Contains(string(body), pin) {
		t.Fatalf("landing HTML must not reveal the PIN %s", pin)
	}

	// 3. TCP auth + commands + RetroArch UDP
	conn, err := net.Dial("tcp4", fmt.Sprintf("127.0.0.1:%d", tcpPort))
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	br := bufio.NewReader(conn)

	// Unauthed ping rejected
	_, _ = conn.Write([]byte(`{"cmd":"ping"}` + "\n"))
	line, _ := br.ReadString('\n')
	if !strings.Contains(line, "unauthorized") {
		t.Fatalf("expected unauthorized, got %s", line)
	}

	// Auth with real PIN
	_, _ = conn.Write([]byte(fmt.Sprintf(`{"cmd":"auth","pin":"%s"}`+"\n", pin)))
	authLine, _ := br.ReadString('\n')
	consLine, _ := br.ReadString('\n')
	if !strings.Contains(authLine, `"player":1`) || !strings.Contains(consLine, `"console"`) {
		t.Fatalf("bad auth handshake: %s / %s", authLine, consLine)
	}

	// Mouse, Pad, Key, Media, Text, Launch, Mode, Retro
	cmds := []string{
		`{"cmd":"ping"}`,
		`{"cmd":"mouse_move","dx":12,"dy":-8}`,
		`{"cmd":"mouse_btn","btn":0,"click":true}`,
		`{"cmd":"mouse_wheel","dy":-2}`,
		`{"cmd":"pad_btn","code":304,"down":true}`,
		`{"cmd":"pad_hat","hx":-1,"hy":0}`,
		`{"cmd":"pad_axis","x":12000,"y":-12000}`,
		`{"cmd":"key","code":19}`,
		`{"cmd":"media","action":"play_pause"}`,
		`{"cmd":"text_live","op":"char","value":"Áb"}`,
		`{"cmd":"launch","pkg":"com.golite.gnulatv"}`,
		`{"cmd":"mode","value":"arcade"}`,
		`{"cmd":"retro","action":"SAVE_STATE"}`,
	}
	for _, c := range cmds {
		_, _ = conn.Write([]byte(c + "\n"))
	}
	// Read pong + acks until timeout isn't needed; wait briefly then close
	time.Sleep(100 * time.Millisecond)
	_ = conn.Close()
	time.Sleep(80 * time.Millisecond)

	// Verify UDP AGMV low-latency gyro packet works seamlessly
	discAddr, err := net.ResolveUDPAddr("udp4", fmt.Sprintf("127.0.0.1:%d", srv.Snapshot().DiscoveryPort))
	if err != nil {
		t.Fatal(err)
	}
	gSock, err := net.DialUDP("udp4", nil, discAddr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = gSock.Write([]byte(fmt.Sprintf("AGMV:%s:25:-15", pin)))
	_ = gSock.Close()
	time.Sleep(60 * time.Millisecond)

	// Verify RetroArch UDP 55355 packet
	_ = retroSock.SetReadDeadline(time.Now().Add(time.Second))
	rbuf := make([]byte, 64)
	rn, _, err := retroSock.ReadFrom(rbuf)
	if err != nil || string(rbuf[:rn]) != "SAVE_STATE" {
		t.Fatalf("expected SAVE_STATE over UDP, got %q err=%v", string(rbuf[:rn]), err)
	}

	// Verify sink records + cleanup on disconnect
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.moves) != 2 || sink.moves[0] != [2]int32{12, -8} || sink.moves[1] != [2]int32{25, -15} {
		t.Fatalf("moves mismatch: %v", sink.moves)
	}
	if len(sink.clicks) != 1 || sink.clicks[0] != 0 {
		t.Fatalf("clicks mismatch: %v", sink.clicks)
	}
	// The hat to the left also presses BTN_DPAD_LEFT (546): SDL reads the d-pad from those buttons.
	if len(sink.padBtns) != 2 || sink.padBtns[0] != [3]int{1, 304, 1} || sink.padBtns[1] != [3]int{1, 546, 1} {
		t.Fatalf("padBtns mismatch: %v", sink.padBtns)
	}
	if len(sink.released) != 1 || sink.released[0] != 1 {
		t.Fatalf("expected slot 1 released on disconnect, got %v", sink.released)
	}
	if len(sink.chords) != 2 || !sink.chords[0].shift || sink.chords[1].shift {
		t.Fatalf("expected 'Áb' chords [shift+A, b], got %+v", sink.chords)
	}
}

func TestMDNSBuilderAndKeymap(t *testing.T) {
	if code, ok := AndroidKeyToLinux(19); !ok || code != 103 {
		t.Fatalf("DPAD_UP mismatch: %d %v", code, ok)
	}
	if pkg := MapLaunchPackage("com.phlox.tvwebbrowser"); pkg != "browser" {
		t.Fatalf("pkg map mismatch: %s", pkg)
	}

	// Build minimal DNS query for _aegisremote._tcp.local.
	var q [12]byte
	q[5] = 1
	pkt := append(q[:], encodeDNSName("_aegisremote._tcp.local.")...)
	pkt = append(pkt, 0, 12, 0, 1)
	resp, ok := BuildMDNSResponse(pkt, net.IPv4(192, 168, 1, 50), 8766)
	if !ok || len(resp) < 30 {
		t.Fatalf("expected valid mDNS response, ok=%v len=%d", ok, len(resp))
	}
}
