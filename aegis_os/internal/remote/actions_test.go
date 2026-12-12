package remote

import (
	"bufio"
	"fmt"
	"net"
	"regexp"
	"strings"
	"testing"
	"time"

	"aegis/internal/uinput"
)

func TestRetroActionsAreSafeAndComplete(t *testing.T) {
	nameRe := regexp.MustCompile(`^[A-Z][A-Z_]+$`)
	for _, a := range RetroActions() {
		if !nameRe.MatchString(a) || !ValidateRetroAction(a) {
			t.Errorf("bad retro action %q", a)
		}
	}
	// What the phone's emulator tools panel offers must all be accepted.
	for _, a := range []string{
		"PAUSE_TOGGLE", "RESET", "FRAMEADVANCE", "CLOSE_CONTENT", "QUIT",
		"SAVE_STATE", "LOAD_STATE", "STATE_SLOT_PLUS", "STATE_SLOT_MINUS",
		"FAST_FORWARD", "SLOWMOTION", "REWIND",
		"DISK_EJECT_TOGGLE", "DISK_NEXT", "DISK_PREV",
		"MENU_TOGGLE", "MENU_UP", "MENU_DOWN", "MENU_LEFT", "MENU_RIGHT", "MENU_A", "MENU_B",
		"SCREENSHOT", "MUTE", "VOLUME_UP", "VOLUME_DOWN", "SHADER_TOGGLE", "SHADER_NEXT", "SHADER_PREV", "FPS_TOGGLE", "OVERLAY_NEXT",
		"TURBO_FIRE_TOGGLE", "CHEAT_TOGGLE", "CHEAT_INDEX_PLUS", "CHEAT_INDEX_MINUS", "SAVE_FILES", "GAME_FOCUS_TOGGLE",
	} {
		if !ValidateRetroAction(a) {
			t.Errorf("%s must be allowed", a)
		}
	}
	// Commands that take arguments, touch memory, record or stream must stay refused.
	for _, a := range []string{"LOAD_CORE", "WRITE_CORE_MEMORY", "READ_CORE_RAM", "SET_SHADER", "SHOW_MSG", "RECORDING_TOGGLE",
		"STREAMING_TOGGLE", "NETPLAY_HOST_TOGGLE", "FAST_FORWARD_HOLD", "save_state", "SAVE_STATE;evil", ""} {
		if ValidateRetroAction(a) {
			t.Errorf("%q must be refused", a)
		}
	}
}

func TestBrowserActionsMapToEnabledKeys(t *testing.T) {
	enabled := map[uint16]bool{}
	for _, k := range uinput.KeyboardKeys {
		enabled[k] = true
	}
	for _, name := range BrowserActions() {
		mods, code, ok := BrowserAction(name)
		if !ok || code == 0 {
			t.Errorf("%s: not resolved", name)
			continue
		}
		// A key the virtual keyboard does not declare is silently dropped by the kernel.
		for _, k := range append(append([]uint16{}, mods...), code) {
			if !enabled[k] {
				t.Errorf("%s uses key %d, which uinput.KeyboardKeys does not enable", name, k)
			}
		}
	}
	mods, code, ok := BrowserAction(" Back ")
	if !ok || code != 105 || len(mods) != 1 || mods[0] != 56 {
		t.Errorf("back must be Alt+Left: %v %d %v", mods, code, ok)
	}
	mods, code, _ = BrowserAction("prev_tab")
	if len(mods) != 2 || mods[0] != 29 || mods[1] != 42 || code != 15 {
		t.Errorf("prev_tab must be Ctrl+Shift+Tab: %v %d", mods, code)
	}
	if _, _, ok := BrowserAction("format_disk"); ok {
		t.Errorf("unknown actions must be refused")
	}
}

func TestBrowserAndRetroOverTheWire(t *testing.T) {
	retroSock, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer retroSock.Close()
	sink := &recordedSink{}
	srv, err := NewServer(Config{
		StateDir:      t.TempDir(),
		AssetsDir:     t.TempDir(),
		HTTPAddr:      fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t)),
		TCPAddr:       fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t)),
		DiscoveryAddr: fmt.Sprintf("127.0.0.1:%d", freeUDPPort(t)),
		RetroUDPAddr:  retroSock.LocalAddr().String(),
		Sink:          sink,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	conn, err := net.Dial("tcp4", fmt.Sprintf("127.0.0.1:%d", srv.Snapshot().TCPPort))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	br := bufio.NewReader(conn)
	_, _ = conn.Write([]byte(fmt.Sprintf(`{"cmd":"auth","pin":"%s"}`+"\n", srv.GetPIN())))
	_, _ = br.ReadString('\n') // auth
	_, _ = br.ReadString('\n') // console event

	ask := func(cmd string) string {
		_, _ = conn.Write([]byte(cmd + "\n"))
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("no answer to %s: %v", cmd, err)
		}
		return strings.TrimSpace(line)
	}
	if got := ask(`{"cmd":"browser","action":"back"}`); got != `{"ok":true}` {
		t.Fatalf("browser back: %s", got)
	}
	if got := ask(`{"cmd":"browser","action":"nope"}`); !strings.Contains(got, `"ok":false`) || !strings.Contains(got, "unknown_action") {
		t.Fatalf("an unknown browser action must be refused: %s", got)
	}
	if got := ask(`{"cmd":"retro","action":"LOAD_CORE"}`); !strings.Contains(got, "unknown_action") {
		t.Fatalf("LOAD_CORE must be refused: %s", got)
	}
	if got := ask(`{"cmd":"retro","action":"MENU_UP"}`); got != `{"ok":true}` {
		t.Fatalf("retro MENU_UP: %s", got)
	}

	sink.mu.Lock()
	combos := append([]keyCombo(nil), sink.combos...)
	sink.mu.Unlock()
	if len(combos) != 1 || combos[0].code != 105 || len(combos[0].mods) != 1 || combos[0].mods[0] != 56 {
		t.Fatalf("expected one Alt+Left combo, got %+v", combos)
	}
	_ = retroSock.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 64)
	n, _, err := retroSock.ReadFrom(buf)
	if err != nil || string(buf[:n]) != "MENU_UP" {
		t.Fatalf("expected MENU_UP over UDP, got %q err=%v", string(buf[:n]), err)
	}
	// LOAD_CORE must not have reached RetroArch.
	_ = retroSock.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	if n, _, err := retroSock.ReadFrom(buf); err == nil {
		t.Fatalf("a refused command leaked to RetroArch: %q", string(buf[:n]))
	}
}
