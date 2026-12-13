package remote

import (
	"bufio"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"html"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"aegis/internal/apps"
	"aegis/internal/qr"
	"aegis/internal/uinput"
	"aegis/internal/webui"
)

const (
	HTTPPort         = 8765
	TCPPort          = 8766
	DiscoveryUDPPort = 8767
	DiscoveryMagic   = "AEGIS_DISCOVER"
	RetroArchUDPAddr = "127.0.0.1:55355"
	udpMoveMax       = 500 // AGMV packets accepted per second

	// ProtocolVersion is the remote protocol number. It is the "version" of the TCP auth reply and the
	// "protocol_version" of /api/status. Raise it only when the APK 1.1.0 contract changes.
	ProtocolVersion = 3
	apkName         = "AegisRemote.apk"
)

// setClipboard puts text in the X clipboard (xclip). Tests replace it.
var setClipboard = apps.SetClipboard

// clipboardAvailable says whether xclip is on the TV. Without it a long text cannot be pasted (review R4-c B-3).
var clipboardAvailable = func() bool {
	_, err := exec.LookPath("xclip")
	return err == nil
}

// RemoteEvent represents a high-level action routed from a phone to the TV UI.
type RemoteEvent struct {
	Type  string `json:"type"`
	Value string `json:"value"`
	Extra string `json:"extra,omitempty"`
}

// PairedPhone is one connected phone: its address and the unix second it connected.
type PairedPhone struct {
	IP    string `json:"ip"`
	Since int64  `json:"since"`
}

// RemoteSnapshot is exposed to the local UI over /tmp/aegisd.sock.
type RemoteSnapshot struct {
	PIN            string `json:"pin"`
	IP             string `json:"ip"`
	HTTPPort       int    `json:"http_port"`
	TCPPort        int    `json:"tcp_port"`
	DiscoveryPort  int    `json:"discovery_port"`
	ConnectedCount int    `json:"connected_count"`
	ActiveMode     string `json:"active_mode"`
	ActiveConsole  string `json:"active_console"`
	QRSize         int    `json:"qr_size,omitempty"`
	QRBits         string `json:"qr_bits,omitempty"`
	// ProtocolVersion lets the TV and the phone app check they speak the same protocol.
	ProtocolVersion int `json:"protocol_version"`
	// PINEnabled is true when the web pages and the phone remote ask for the PIN. False shows the TV warning.
	PINEnabled bool `json:"pin_enabled"`
	// APKURL is the download link of the phone app; empty when AssetsDir has no APK (the TV then uses its fallback).
	APKURL string `json:"apk_url,omitempty"`
	// APKQRSize and APKQRBits are the QR of APKURL, same format as QRSize and QRBits.
	APKQRSize int    `json:"apk_qr_size,omitempty"`
	APKQRBits string `json:"apk_qr_bits,omitempty"`
	// PairURL is what the pairing QR says: aegisremote://pair?host=<ip>&port=<tcp port>&pin=<PIN>. The APK 1.2
	// opens it and connects; the APK 1.1.0 ignores it (it connects by hand with the address and PIN the TV shows).
	// The PIN is inside, so the QR changes when the PIN does. PairQRSize and PairQRBits are its QR.
	PairURL    string `json:"pair_url,omitempty"`
	PairQRSize int    `json:"pair_qr_size,omitempty"`
	PairQRBits string `json:"pair_qr_bits,omitempty"`
	// PairedPhones lists the phones connected now (R3). Loopback only: the web status clears it.
	PairedPhones []PairedPhone `json:"paired_phones,omitempty"`
	// Power (wave 7): Wake-on-LAN data for the phone app. Absent when the TV has no power hook.
	Power *PowerStatus `json:"power,omitempty"`
}

// PowerStatus is the "power" block of /api/status. MAC is the wired card that can wake the box ("" = none); the phone
// app keeps it to send the magic packet.
type PowerStatus struct {
	WOLSupported bool   `json:"wol_supported"`
	WOLEnabled   bool   `json:"wol_enabled"`
	MAC          string `json:"mac"`
}

// Config configures the remote Server endpoints and directories.
type Config struct {
	StateDir           string
	AssetsDir          string
	HTTPAddr           string
	TCPAddr            string
	DiscoveryAddr      string
	RetroUDPAddr       string
	EnableMDNS         bool
	CursorSpeed        int
	Sink               uinput.Sink
	OnEvent            func(RemoteEvent)
	RegisterHTTPRoutes func(*http.ServeMux)
	// PowerStatus fills RemoteSnapshot.Power. It must be quick (Snapshot runs often) and must not call the Server.
	PowerStatus func() PowerStatus
	// CursorMode returns the TV's cursor mode ("auto", "always", "hidden"). Nil means "auto".
	CursorMode func() string
	// ListApps returns the apps the TV really has (web apps and tools) for the phone's Apps tab (cmd "apps").
	ListApps func() []AppInfo
	// PINRequired says whether the web pages and the TCP remote must ask for the PIN. Nil means no: the PIN is
	// optional and off by default. SetPINRequired stores the choice (used by the security switch on the home page).
	PINRequired    func() bool
	SetPINRequired func(bool)
}

// Server hosts UDP discovery, TCP JSON-lines remote control, HTTP landing/APK, and mDNS.
type Server struct {
	cfg         Config
	sink        uinput.Sink
	mu          sync.Mutex
	pin         string
	slots       [uinput.PadSlots]bool
	dpad        [uinput.PadSlots][4]bool // d-pad buttons held per slot (see syncDpadButtons)
	mode        string
	console     string
	cursorSpeed int
	writers     map[*tcpClient]struct{}
	events      []RemoteEvent

	udpWinStart time.Time // start of the current 1 s window of AGMV packets
	udpWinCount int

	web     *webSessions // login cookies of the web pages (httpauth.go)
	limiter *authLimiter // wrong-PIN throttle shared by the web login and the TCP remote

	qrCache snapCache // QR codes of Snapshot, guarded by mu

	httpSrv   *http.Server
	connSem   chan struct{} // caps simultaneous TCP remote clients
	retroMu   sync.Mutex
	retroConn net.Conn // reused UDP socket to RetroArch
	tcpLn     net.Listener
	udpConn   net.PacketConn
	stopCh    chan struct{}
	stopOnce  sync.Once

	evOnce sync.Once        // starts the worker that runs OnEvent
	evq    chan RemoteEvent // events waiting for OnEvent (R4)

	textOnce  sync.Once      // starts the worker that types or pastes the phone's text (B-1)
	textq     chan [2]string // waiting text ops: {op, value}
	bcastOnce sync.Once      // starts the worker that sends console lines to the phones
	bcast     chan string    // console lines waiting to be sent (R4)

	tvCursorKnown   bool // R4-c M-3: the TV told us (cursor_state) whether it draws the cursor
	tvCursorVisible bool
	tvCursorAt      time.Time // R5 B-3: a report older than tvCursorTTL is stale (the TV sends one every 20 s)
	appsAt          time.Time // R4-c B-1: the last "apps" answer is reused for appsCacheFor
	appsLine        string
	cursorHidden    bool      // R4: the TV was told to hide its cursor; a real move clears it
	lastMove        time.Time // R4: last real move; the TV shows the cursor 30 s after it (keymap.hpp kCursorShowMs)
	hideUntil       time.Time // R4: late moves (UDP can pass the TCP hide) are dropped until this time
}

type tcpClient struct {
	conn net.Conn
	wmu  sync.Mutex
	bw   *bufio.Writer
	// ip and since are set under Server.mu once the phone passed the PIN (R3: paired_phones in the snapshot).
	ip    string
	since int64
}

func (c *tcpClient) writeLine(s string) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.bw.WriteString(s + "\n"); err != nil {
		return err
	}
	return c.bw.Flush()
}

// NewServer initializes PIN persistence and creates the remote Server.
func NewServer(cfg Config) (*Server, error) {
	if cfg.HTTPAddr == "" {
		cfg.HTTPAddr = fmt.Sprintf(":%d", HTTPPort)
	}
	if cfg.TCPAddr == "" {
		cfg.TCPAddr = fmt.Sprintf(":%d", TCPPort)
	}
	if cfg.DiscoveryAddr == "" {
		cfg.DiscoveryAddr = fmt.Sprintf(":%d", DiscoveryUDPPort)
	}
	if cfg.RetroUDPAddr == "" {
		cfg.RetroUDPAddr = RetroArchUDPAddr
	}
	spd := cfg.CursorSpeed
	if spd < 1 || spd > 5 {
		spd = 3
	}
	s := &Server{
		cfg:         cfg,
		sink:        cfg.Sink,
		mode:        "streaming",
		console:     "tv",
		cursorSpeed: spd,
		writers:     make(map[*tcpClient]struct{}),
		stopCh:      make(chan struct{}),
		web:         newWebSessions(),
		limiter:     newAuthLimiter(),
	}
	s.pin = s.loadOrCreatePIN()
	return s, nil
}

func (s *Server) pinFile() string {
	return filepath.Join(s.cfg.StateDir, "remote.json")
}

func randomPIN() string {
	n, err := rand.Int(rand.Reader, big.NewInt(9000))
	if err != nil {
		return "1025"
	}
	return fmt.Sprintf("%04d", 1000+n.Int64())
}

func (s *Server) loadOrCreatePIN() string {
	if s.cfg.StateDir == "" {
		return randomPIN()
	}
	raw, err := os.ReadFile(s.pinFile())
	if err == nil {
		var obj struct {
			PIN string `json:"pin"`
		}
		if json.Unmarshal(raw, &obj) == nil && len(obj.PIN) == 4 {
			_ = os.Chmod(s.pinFile(), 0o600) // an older install left it 0644
			return obj.PIN
		}
	}
	return s.saveNewPIN(randomPIN())
}

func (s *Server) saveNewPIN(pin string) string {
	if s.cfg.StateDir != "" {
		// The state directory and the PIN file are private to the user running aegisd.
		_ = os.MkdirAll(s.cfg.StateDir, 0o700)
		b, _ := json.MarshalIndent(map[string]string{"pin": pin}, "", "  ")
		_ = os.WriteFile(s.pinFile(), append(b, '\n'), 0o600)
		_ = os.Chmod(s.pinFile(), 0o600) // WriteFile keeps the mode of a file that already exists
	}
	return pin
}

// RegeneratePIN generates and persists a new 4-digit pairing PIN.
func (s *Server) RegeneratePIN() string {
	s.web.clear() // a new PIN logs every browser out
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pin = s.saveNewPIN(randomPIN())
	// Connected phones hold the old PIN. Close them so the app reconnects and says the PIN changed.
	for c := range s.writers {
		if c.conn != nil {
			_ = c.conn.Close()
		}
	}
	return s.pin
}

// GetPIN returns the active 4-digit pairing PIN.
func (s *Server) GetPIN() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pin
}

// Start binds HTTP, TCP, UDP discovery, and optional mDNS listeners.
func (s *Server) Start() error {
	tcpLn, err := net.Listen("tcp4", s.cfg.TCPAddr)
	if err != nil {
		return err
	}
	s.tcpLn = tcpLn

	udpConn, err := net.ListenPacket("udp4", s.cfg.DiscoveryAddr)
	if err != nil {
		_ = tcpLn.Close()
		return err
	}
	s.udpConn = udpConn

	httpLn, err := net.Listen("tcp4", s.cfg.HTTPAddr)
	if err != nil {
		_ = tcpLn.Close()
		_ = udpConn.Close()
		return err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleLanding)
	mux.HandleFunc("/login", s.handleLogin)
	mux.HandleFunc("/api/security", s.handleSecurity)
	mux.HandleFunc("/api/status", s.handleAPIStatus)
	mux.HandleFunc("/"+apkName, s.handleAPK)
	mux.HandleFunc("/pair", s.handlePair)
	if s.cfg.RegisterHTTPRoutes != nil {
		s.cfg.RegisterHTTPRoutes(mux)
	} else {
		mux.HandleFunc("/arcade", s.handleArcadePlaceholder)
	}
	// Every page and API sits behind the pairing PIN (see requireAuth).
	s.httpSrv = &http.Server{
		Handler:           withRequestDeadlines(s.protect(mux)),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() { _ = s.httpSrv.Serve(httpLn) }()
	go s.runTCPLoop()
	go s.runDiscoveryLoop()

	if s.cfg.EnableMDNS {
		StartMDNSResponder(LocalIP, s.boundTCPPort(), s.stopCh)
	}
	return nil
}

// Close shuts down all network servers and releases resources.
func (s *Server) Close() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
		s.retroMu.Lock()
		if s.retroConn != nil {
			_ = s.retroConn.Close()
			s.retroConn = nil
		}
		s.retroMu.Unlock()
		if s.httpSrv != nil {
			_ = s.httpSrv.Close()
		}
		if s.tcpLn != nil {
			_ = s.tcpLn.Close()
		}
		if s.udpConn != nil {
			_ = s.udpConn.Close()
		}
		s.mu.Lock()
		for c := range s.writers {
			_ = c.conn.Close()
		}
		s.mu.Unlock()
	})
}

func (s *Server) boundTCPPort() int {
	if s.tcpLn == nil {
		return TCPPort
	}
	if addr, ok := s.tcpLn.Addr().(*net.TCPAddr); ok {
		return addr.Port
	}
	return TCPPort
}

func (s *Server) boundDiscoveryPort() int {
	if s.udpConn == nil {
		return DiscoveryUDPPort
	}
	if addr, ok := s.udpConn.LocalAddr().(*net.UDPAddr); ok {
		return addr.Port
	}
	return DiscoveryUDPPort
}

func (s *Server) boundHTTPPort() int {
	if s.httpSrv == nil {
		return HTTPPort
	}
	// Resolve from configured address if ephemeral port wasn't saved
	return HTTPPort
}

// LocalIP returns the first non-loopback UP IPv4 address, or 127.0.0.1.
func LocalIP() net.IP {
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, a := range addrs {
				if ipNet, ok := a.(*net.IPNet); ok {
					if ip4 := ipNet.IP.To4(); ip4 != nil && !ip4.IsLoopback() {
						return ip4
					}
				}
			}
		}
	}
	return net.IPv4(127, 0, 0, 1)
}

// isPrivateIPv4 is true for 10/8, 172.16/12, 192.168/16 and 169.254/16: what the phone app accepts in a pair link.
func isPrivateIPv4(ip net.IP) bool {
	v := ip.To4()
	if v == nil {
		return false
	}
	return v[0] == 10 || (v[0] == 172 && v[1]&0xF0 == 16) || (v[0] == 192 && v[1] == 168) || (v[0] == 169 && v[1] == 254)
}

// firstPrivateIPv4 returns the first private IPv4 of the list, or nil.
func firstPrivateIPv4(ips []net.IP) net.IP {
	for _, ip := range ips {
		if isPrivateIPv4(ip) {
			return ip.To4()
		}
	}
	return nil
}

// PrivateIP returns the first private IPv4 of an UP interface, or nil when the TV has only a public IP or none.
// The pairing link, its QR and the APK link use only this address (the app rejects the rest).
func PrivateIP() net.IP {
	if ip := LocalIP(); isPrivateIPv4(ip) {
		return ip.To4() // the same card as the address the TV shows
	}
	var ips []net.IP
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipNet, ok := a.(*net.IPNet); ok {
				ips = append(ips, ipNet.IP)
			}
		}
	}
	return firstPrivateIPv4(ips)
}

// privateIP is PrivateIP; tests replace it.
var privateIP = PrivateIP

// snapCache keeps the QR codes of Snapshot until the IP, the port or the APK (exists, size) changes.
type snapCache struct {
	ok              bool
	ip              string
	priv            string
	port            int
	apkOK           bool
	apkLen          int64
	qrSize, apkSize int
	qrBits, apkBits string
	apkURL          string
	tcpPort         int
	pin             string
	pairSize        int
	pairBits        string
	pairURL         string
}

// apkInfo says whether AssetsDir holds a usable APK (a regular file with more than 0 bytes) and its size.
func (s *Server) apkInfo() (bool, int64) {
	if s.cfg.AssetsDir == "" {
		return false, 0
	}
	fi, err := os.Stat(filepath.Join(s.cfg.AssetsDir, apkName))
	if err != nil || !fi.Mode().IsRegular() || fi.Size() <= 0 {
		return false, 0
	}
	return true, fi.Size()
}

// Snapshot returns current pairing and connected controller state.
func (s *Server) Snapshot() RemoteSnapshot {
	// M-4: the power block can run ethtool; ask for it before taking the server lock.
	var pw *PowerStatus
	if s.cfg.PowerStatus != nil {
		v := s.cfg.PowerStatus()
		pw = &v
	}
	// R4: the network card scan and the APK stat are system calls. They ran under s.mu, so every phone command
	// that needs s.mu (mouse, mode, launch) and every UDP mouse packet waited behind each TV poll. Take them first.
	ipStr := LocalIP().String()
	privStr := ""
	if p := privateIP(); p != nil {
		privStr = p.String()
	}
	apkOK, apkLen := s.apkInfo()
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, used := range s.slots {
		if used {
			count++
		}
	}
	hPort := s.boundHTTPPort()
	c := &s.qrCache
	tPort := s.boundTCPPort()
	if !c.ok || c.ip != ipStr || c.priv != privStr || c.port != hPort || c.tcpPort != tPort || c.pin != s.pin || c.apkOK != apkOK || c.apkLen != apkLen {
		*c = snapCache{ok: true, ip: ipStr, priv: privStr, port: hPort, tcpPort: tPort, pin: s.pin, apkOK: apkOK, apkLen: apkLen}
		if tPort > 0 && privStr != "" {
			c.pairURL = fmt.Sprintf("aegisremote://pair?host=%s&port=%d&pin=%s", url.QueryEscape(privStr), tPort, url.QueryEscape(s.pin))
			if sz, bits, err := qr.Encode(c.pairURL); err == nil {
				c.pairSize, c.pairBits = sz, bits
			}
		}
		c.qrSize, c.qrBits, _ = qr.Encode(fmt.Sprintf("http://%s:%d", ipStr, hPort))
		if apkOK && privStr != "" {
			c.apkURL = fmt.Sprintf("http://%s:%d/%s", privStr, hPort, apkName)
			if sz, bits, err := qr.Encode(c.apkURL); err == nil {
				c.apkSize, c.apkBits = sz, bits
			}
		}
	}
	qrSize, qrBits := c.qrSize, c.qrBits
	apkURL, apkSize, apkBits := c.apkURL, c.apkSize, c.apkBits
	var phones []PairedPhone
	for cl := range s.writers {
		phones = append(phones, PairedPhone{IP: cl.ip, Since: cl.since})
	}
	sort.Slice(phones, func(i, j int) bool {
		return phones[i].Since < phones[j].Since || (phones[i].Since == phones[j].Since && phones[i].IP < phones[j].IP)
	})
	return RemoteSnapshot{
		PairedPhones:   phones,
		Power:          pw,
		APKURL:         apkURL,
		APKQRSize:      apkSize,
		APKQRBits:      apkBits,
		PairURL:        c.pairURL,
		PairQRSize:     c.pairSize,
		PairQRBits:     c.pairBits,
		PIN:            s.pin,
		IP:             ipStr,
		HTTPPort:       hPort,
		TCPPort:        s.boundTCPPort(),
		DiscoveryPort:  s.boundDiscoveryPort(),
		ConnectedCount: count,
		ActiveMode:     s.mode,
		ActiveConsole:  s.console,
		QRSize:         qrSize,
		QRBits:         qrBits,

		ProtocolVersion: ProtocolVersion,
		PINEnabled:      s.pinRequired(),
	}
}

// PopEvents returns and clears queued UI events (launch, mode, dock, home).
func (s *Server) PopEvents() []RemoteEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.events
	s.events = nil
	return out
}

func (s *Server) emitEvent(typ, val, extra string) {
	ev := RemoteEvent{Type: typ, Value: val, Extra: extra}
	s.mu.Lock()
	if len(s.events) < 64 {
		s.events = append(s.events, ev)
	}
	cb := s.cfg.OnEvent
	s.mu.Unlock()
	if cb == nil {
		return
	}
	// R4: OnEvent stops the game or opens an app (it can take seconds). It used to run here, inside the loop that
	// reads the phone, so one "home" or "launch" froze every button behind it. A single worker keeps the order.
	s.evOnce.Do(func() {
		s.evq = make(chan RemoteEvent, 64)
		go func() {
			for {
				select {
				case e := <-s.evq:
					cb(e)
				case <-s.stopCh:
					return
				}
			}
		}()
	})
	select {
	case s.evq <- ev:
	default: // 64 waiting: the phone is far ahead of the TV, drop the newest instead of blocking the phone
	}
}

// NotifyConsole updates active console name and broadcasts to connected phones.
func (s *Server) NotifyConsole(systemKey string) {
	norm := strings.ToLower(strings.TrimSpace(systemKey))
	if norm == "" {
		norm = "tv"
	}
	s.mu.Lock()
	s.console = norm
	s.mu.Unlock()

	msgBytes, _ := json.Marshal(map[string]string{"event": "console", "system": norm})
	// R4: a phone that left the Wi-Fi without closing keeps its socket for a while, and each write to it waits up to
	// 5 s. This ran in the caller (the TV request, or the loop that reads another phone), so it froze them. One
	// worker now sends the lines, in order, and the caller returns at once.
	s.bcastOnce.Do(func() {
		s.bcast = make(chan string, 32)
		go func() {
			for {
				select {
				case line := <-s.bcast:
					s.mu.Lock()
					clients := make([]*tcpClient, 0, len(s.writers))
					for c := range s.writers {
						clients = append(clients, c)
					}
					s.mu.Unlock()
					for _, c := range clients {
						_ = c.writeLine(line)
					}
				case <-s.stopCh:
					return
				}
			}
		}()
	})
	select {
	case s.bcast <- string(msgBytes):
	default: // 32 waiting: the console already changed again, the newest state is in s.console
	}
}

func (s *Server) acquireSlot(preferred int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if preferred >= 1 && preferred <= uinput.PadSlots && !s.slots[preferred-1] {
		s.slots[preferred-1] = true
		return preferred
	}
	for i := range s.slots {
		if !s.slots[i] {
			s.slots[i] = true
			return i + 1
		}
	}
	return 0
}

// syncDpadButtons also presses or releases BTN_DPAD_UP/DOWN/LEFT/RIGHT (544..547) to match the hat.
//
// The virtual pad declares both a hat and these four buttons. SDL 2.24 (the TV, and RetroArch since it gets the
// system SDL) maps a pad with BTN_DPAD_* buttons to its d-pad from those buttons and ignores the hat. Measured in
// the VM: with the d-pad bound to "right", ABS_HAT0X=1 did nothing and BTN_DPAD_RIGHT closed the test game.
func (s *Server) syncDpadButtons(slot, hx, hy int) {
	if slot < 1 || slot > uinput.PadSlots {
		return
	}
	want := [4]bool{hy < 0, hy > 0, hx < 0, hx > 0} // up, down, left, right
	codes := [4]uint16{uinput.BtnDpadUp, uinput.BtnDpadDown, uinput.BtnDpadLeft, uinput.BtnDpadRight}
	s.mu.Lock()
	prev := s.dpad[slot-1]
	s.dpad[slot-1] = want
	s.mu.Unlock()
	for i := range want {
		if want[i] != prev[i] {
			s.sink.PadBtn(slot, codes[i], want[i])
		}
	}
}

// ConnectedSlots returns the pad slots (1..4) that a phone is using now. The game launcher keeps these players on
// the phones and gives the free player numbers to physical controllers.
func (s *Server) ConnectedSlots() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []int
	for i, used := range s.slots {
		if used {
			out = append(out, i+1)
		}
	}
	return out
}

func (s *Server) releaseSlot(slot int) {
	if slot < 1 || slot > uinput.PadSlots {
		return
	}
	s.mu.Lock()
	s.slots[slot-1] = false
	s.dpad[slot-1] = [4]bool{}
	s.mu.Unlock()
}

// SetCursorSpeed updates the gyro/AirMouse speed multiplier (1..5).
func (s *Server) SetCursorSpeed(speed int) {
	if speed < 1 || speed > 5 {
		speed = 3
	}
	s.mu.Lock()
	s.cursorSpeed = speed
	s.mu.Unlock()
}

// hideCursor is the "mouse_hide" command: the phone turned the gyro off. Moves that were already sent (UDP can pass
// the TCP line) are dropped for 400 ms, and the event {cursor, hide} tells the TV to hide its virtual cursor.
func (s *Server) hideCursor() {
	s.mu.Lock()
	s.hideUntil = time.Now().Add(400 * time.Millisecond)
	s.cursorHidden = true
	s.mu.Unlock()
	s.emitEvent("cursor", "hide", "")
}

// cursorShowWindow is how long after a real move the server still thinks the TV shows its cursor. The TV shows it
// 30 s (ui/src/keymap.hpp kCursorShowMs) counted from when it sees the move, a little later than here, so 5 s of
// margin: a wrong guess then sends Enter (safe) and never a click on a cursor nobody sees.
const cursorShowWindow = 25 * time.Second

// cursorVisible is what the TV shows (M-7). Mode "always" (state cursor_mode, via Config.CursorMode) shows it until a
// navigation press hides it; "auto" and "hidden" show it only for cursorShowWindow after a real move.
func (s *Server) cursorVisible() bool {
	always := s.cfg.CursorMode != nil && s.cfg.CursorMode() == "always"
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cursorHidden {
		return false
	}
	if s.tvCursorKnown { // R4-c M-3: what the TV really draws beats every guess
		if time.Since(s.tvCursorAt) > tvCursorTTL {
			return false // the TV went quiet (closed?): never click, the phone sends Enter
		}
		return s.tvCursorVisible
	}
	if always {
		return true
	}
	return !s.lastMove.IsZero() && time.Since(s.lastMove) < cursorShowWindow
}

// tvCursorTTL: without a new report in this time the TV state counts as not visible (the TV repeats it every 20 s).
const tvCursorTTL = 60 * time.Second

// SetTVCursor is the TV telling the server, when it changes, whether the cursor is drawn (aegisd command
// cursor_state). Until it arrives the server guesses (cursorVisible). A click is sent only while this says visible.
func (s *Server) SetTVCursor(visible bool) {
	s.mu.Lock()
	s.tvCursorKnown = true
	s.tvCursorVisible = visible
	s.tvCursorAt = time.Now()
	s.mu.Unlock()
}

// ForgetTVCursor drops what the TV said (the TV restarted): back to guessing.
func (s *Server) ForgetTVCursor() {
	s.mu.Lock()
	s.tvCursorKnown = false
	s.mu.Unlock()
}

// noteNav is called for every navigation press (d-pad, A/B, keys, media, sticks). The cursor hides at once and
// comes back only with a real mouse, touchpad or gyro move. One event per hide, not one per press.
func (s *Server) noteNav() {
	s.mu.Lock()
	was := s.cursorHidden
	s.cursorHidden = true
	s.mu.Unlock()
	if !was {
		s.emitEvent("cursor", "hide", "")
	}
}

// moveSuppressed is true while late moves after a hide must be dropped. A move after that window is real
// (the user touched the trackpad), so it ends the hidden state.
func (s *Server) moveSuppressed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Now().Before(s.hideUntil) {
		return true
	}
	s.cursorHidden = false
	s.lastMove = time.Now()
	return false
}

func (s *Server) getCursorSpeed() int {
	s.mu.Lock()
	spd := s.cursorSpeed
	s.mu.Unlock()
	if spd < 1 || spd > 5 {
		return 3
	}
	return spd
}

func (s *Server) isInGame() bool {
	s.mu.Lock()
	c := s.console
	s.mu.Unlock()
	return c != "" && c != "tv"
}

func scaleMouseDelta(dx, dy, speed int) (int32, int32) {
	mul := 1.0
	switch speed {
	case 1:
		mul = 0.6
	case 2:
		mul = 0.8
	case 4:
		mul = 1.35
	case 5:
		mul = 1.75
	}
	sx := int(float64(dx)*mul + (0.5 * float64(signInt(dx))))
	sy := int(float64(dy)*mul + (0.5 * float64(signInt(dy))))
	if dx != 0 && sx == 0 {
		sx = signInt(dx)
	}
	if dy != 0 && sy == 0 {
		sy = signInt(dy)
	}
	return int32(sx), int32(sy)
}

func signInt(v int) int {
	if v > 0 {
		return 1
	}
	if v < 0 {
		return -1
	}
	return 0
}

func (s *Server) runDiscoveryLoop() {
	buf := make([]byte, 512)
	for {
		n, addr, err := s.udpConn.ReadFrom(buf)
		if err != nil {
			return
		}
		msg := strings.TrimSpace(string(buf[:n]))
		if strings.HasPrefix(msg, "AGMV:") {
			udpIP := ""
			if ua, ok := addr.(*net.UDPAddr); ok {
				udpIP = ua.IP.String()
			}
			s.handleUDPMove(msg, udpIP)
			continue
		}
		if !strings.HasPrefix(msg, DiscoveryMagic) {
			continue
		}
		hostIP := LocalIP().String()
		if udpAddr, ok := addr.(*net.UDPAddr); ok && udpAddr.IP.IsLoopback() {
			hostIP = "127.0.0.1"
		}
		info := map[string]any{
			"app":  "aegis_remote",
			"name": "Aegis OS (Linux)",
			"host": hostIP,
			"port": s.boundTCPPort(),
			"http": HTTPPort,
		}
		// S-1: the PIN never travels over UDP, on or off. The phone reads it from the QR or the TV.
		reply, _ := json.Marshal(info)
		_, _ = s.udpConn.WriteTo(reply, addr)
	}
}

// maxTCPClients is the most simultaneous phone connections (authenticated or not).
const maxTCPClients = 16

var activeUploads atomic.Int32

// ActiveUploads is the number of web uploads (POST/PUT) running now; the idle power off waits for them.
func ActiveUploads() int { return int(activeUploads.Load()) }

// withRequestDeadlines gives every web request a read and write limit: 60 s, or 10 min for uploads (POST/PUT).
func withRequestDeadlines(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d := 60 * time.Second
		if r.Method == http.MethodPost || r.Method == http.MethodPut {
			d = 10 * time.Minute
			activeUploads.Add(1)
			defer activeUploads.Add(-1)
		}
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Now().Add(d))
		_ = rc.SetWriteDeadline(time.Now().Add(d))
		next.ServeHTTP(w, r)
	})
}

func (s *Server) runTCPLoop() {
	if s.connSem == nil {
		s.connSem = make(chan struct{}, maxTCPClients)
	}
	for {
		conn, err := s.tcpLn.Accept()
		if err != nil {
			return
		}
		select {
		case s.connSem <- struct{}{}:
		default:
			_ = conn.Close() // too many clients
			continue
		}
		go func() {
			defer func() { <-s.connSem }()
			s.handleTCPClient(conn)
		}()
	}
}

func (s *Server) handleTCPClient(conn net.Conn) {
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
		// Detects a phone that left the Wi-Fi without closing: the OS drops the connection after a few missed probes.
		_ = tc.SetKeepAlive(true)
		_ = tc.SetKeepAlivePeriod(20 * time.Second)
	}
	// Before the PIN is accepted, a client has 15 s to send each line.
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	client := &tcpClient{conn: conn, bw: bufio.NewWriter(conn)}
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 4096), 65536)

	authed := false
	badTries := 0
	slot := 0

	defer func() {
		if authed {
			s.mu.Lock()
			delete(s.writers, client)
			s.mu.Unlock()
			if s.sink != nil {
				s.sink.MouseBtn(0, false)
				if slot > 0 {
					s.sink.PadReleaseAll(slot)
				}
			}
			if slot > 0 {
				s.releaseSlot(slot)
			}
		}
		_ = conn.Close()
	}()

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req map[string]any
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = client.writeLine(`{"ok":false,"error":"bad_request"}`)
			continue
		}
		cmd, _ := req["cmd"].(string)
		if cmd == "auth" {
			pin, _ := req["pin"].(string)
			remoteIP := ""
			if host, _, herr := net.SplitHostPort(conn.RemoteAddr().String()); herr == nil {
				remoteIP = host
			}
			if s.limiter.blocked(remoteIP) {
				_ = client.writeLine(`{"ok":false,"error":"too_many_attempts"}`)
				return
			}
			// With the PIN switched on, an empty PIN or "auto" no longer gets in.
			autoOK := (pin == "" || optBool(req, "auto", false)) && !s.pinRequired()
			if pin == s.GetPIN() || autoOK {
				s.limiter.reset(remoteIP)
				authed = true
				_ = conn.SetReadDeadline(time.Time{}) // keep-alive probes watch the connection from here
				s.mu.Lock()
				client.ip, client.since = remoteIP, time.Now().Unix()
				s.writers[client] = struct{}{}
				consoleNow := s.console
				s.mu.Unlock()
				if slot == 0 {
					slot = s.acquireSlot(optInt(req, "player", 0))
				}
				_ = client.writeLine(fmt.Sprintf(`{"ok":true,"cmd":"auth","version":%d,"player":%d}`, ProtocolVersion, slot))
				ev, _ := json.Marshal(map[string]string{"event": "console", "system": consoleNow})
				_ = client.writeLine(string(ev))
			} else {
				badTries++
				s.limiter.fail(remoteIP)
				_ = client.writeLine(`{"ok":false,"error":"invalid_pin"}`)
				if badTries >= 3 {
					return
				}
			}
			continue
		}
		if !authed {
			_ = client.writeLine(`{"ok":false,"error":"unauthorized"}`)
			continue
		}
		s.handleAuthedCommand(cmd, req, client, slot)
	}
}

func (s *Server) handleAuthedCommand(cmd string, req map[string]any, c *tcpClient, slot int) {
	switch cmd {
	case "ping":
		_ = c.writeLine(`{"ok":true,"cmd":"pong"}`)
	case "mouse_move":
		dx := clampInt(optInt(req, "dx", 0), -400, 400)
		dy := clampInt(optInt(req, "dy", 0), -400, 400)
		// M-8: an empty move must not end the hidden state nor renew lastMove, so it is checked before moveSuppressed.
		if dx == 0 && dy == 0 {
			return
		}
		if s.isInGame() || s.moveSuppressed() {
			return
		}
		if s.sink != nil {
			sx, sy := scaleMouseDelta(dx, dy, s.getCursorSpeed())
			s.sink.MoveMouse(sx, sy)
		}
	case "mouse_hide":
		// R4: the phone turned the gyro off. Drop the moves still on the way and tell the TV to hide its cursor.
		s.hideCursor()
		_ = c.writeLine(`{"ok":true}`)
	case "mouse_btn":
		if s.isInGame() {
			_ = c.writeLine(`{"ok":true}`)
			return
		}
		btn := 0
		if optInt(req, "btn", 0) == 1 {
			btn = 1
		}
		if s.sink != nil {
			if optBool(req, "click", false) {
				s.sink.MouseClick(btn)
			} else {
				s.sink.MouseBtn(btn, optBool(req, "down", true))
			}
		}
		_ = c.writeLine(`{"ok":true}`)
	case "mouse_wheel":
		dy := clampInt(optInt(req, "dy", 0), -20, 20)
		if dy != 0 && s.sink != nil {
			s.sink.MouseWheel(int32(dy))
		}
	case "pad_btn":
		code := optInt(req, "code", -1)
		down := optBool(req, "down", false)
		if slot > 0 && ((code >= 304 && code <= 318) || (code >= 544 && code <= 547)) && s.sink != nil {
			if down {
				s.noteNav()
			}
			s.sink.PadBtn(slot, uinput.PhoneToPadCode(uint16(code)), down)
		}
	case "pad_hat":
		hx := clampInt(optInt(req, "hx", 0), -1, 1)
		hy := clampInt(optInt(req, "hy", 0), -1, 1)
		if slot > 0 && s.sink != nil {
			if hx != 0 || hy != 0 {
				s.noteNav()
			}
			s.sink.PadHat(slot, int32(hx), int32(hy))
			s.syncDpadButtons(slot, hx, hy)
		}
	case "pad_axis":
		x := clampInt(optInt(req, "x", 0), -32767, 32767)
		y := clampInt(optInt(req, "y", 0), -32767, 32767)
		if slot > 0 && s.sink != nil {
			if x > 12000 || x < -12000 || y > 12000 || y < -12000 {
				s.noteNav()
			}
			s.sink.PadAxis(slot, int32(x), int32(y))
		}
	case "pad_axis2":
		rx := clampInt(optInt(req, "x", 0), -32767, 32767)
		ry := clampInt(optInt(req, "y", 0), -32767, 32767)
		if slot > 0 && s.sink != nil {
			s.sink.PadAxis2(slot, int32(rx), int32(ry))
		}
	case "key":
		code := optInt(req, "code", -1)
		if code == 82 { // KEYCODE_MENU
			s.emitEvent("dock", "toggle", "")
		} else if code == 3 { // KEYCODE_HOME
			s.emitEvent("home", "home", "")
		}
		if linuxCode, ok := AndroidKeyToLinux(code); ok && s.sink != nil {
			if code == 23 && s.cursorVisible() {
				// OK is the only click: with the cursor on screen it clicks there and keeps the cursor.
				s.sink.MouseClick(0)
			} else {
				s.noteNav()
				s.sink.KeyTap(linuxCode)
			}
		}
		_ = c.writeLine(`{"ok":true}`)
	case "media":
		action, _ := req["action"].(string)
		if s.sink != nil {
			s.noteNav()
			s.sink.KeyTap(ResolveMediaAction(action))
		}
		_ = c.writeLine(`{"ok":true}`)
	case "dock":
		op, _ := req["op"].(string)
		if op == "" {
			op = "toggle"
		}
		s.emitEvent("dock", op, "")
		_ = c.writeLine(`{"ok":true}`)
	case "apps":
		_ = c.writeLine(s.appsLineCached())
	case "launch":
		pkg, _ := req["pkg"].(string)
		target := MapLaunchPackage(pkg)
		// R4-c M-1/M-2: only an app the phone could see (visible, in the list) is launched. An invented or hidden id
		// must not stop the running game nor switch the console.
		if !s.launchAllowed(target) {
			_ = c.writeLine(`{"ok":false,"error":"unknown_app"}`)
			return
		}
		if target != "retroarch" {
			s.NotifyConsole("tv")
		}
		s.emitEvent("launch", target, pkg)
		_ = c.writeLine(`{"ok":true}`)
	case "retro":
		act, _ := req["action"].(string)
		if !ValidateRetroAction(act) {
			_ = c.writeLine(`{"ok":false,"error":"unknown_action"}`)
			return
		}
		s.sendRetroUDP(act)
		_ = c.writeLine(`{"ok":true}`)
	case "browser":
		act, _ := req["action"].(string)
		mods, code, ok := BrowserAction(act)
		if !ok {
			_ = c.writeLine(`{"ok":false,"error":"unknown_action"}`)
			return
		}
		if s.sink != nil {
			s.sink.KeyCombo(mods, code)
		}
		_ = c.writeLine(`{"ok":true}`)
	case "text_live":
		op, _ := req["op"].(string)
		val, _ := req["value"].(string)
		s.queueText(op, val)
		_ = c.writeLine(`{"ok":true}`)
	case "text":
		val, _ := req["value"].(string)
		// R4-c B-3: without xclip only 240 letters are typed; say so instead of dropping the text.
		if len(val) > 240 && !clipboardAvailable() {
			_ = c.writeLine(`{"ok":false,"error":"text_too_long"}`)
			return
		}
		s.queueText("paste", val)
		_ = c.writeLine(`{"ok":true}`)
	case "mode":
		val, _ := req["value"].(string)
		if val == "streaming" || val == "arcade" || val == "apps" || val == "settings" {
			if val != "settings" {
				s.mu.Lock()
				s.mode = val
				s.mu.Unlock()
			}
			s.NotifyConsole("tv")
			s.emitEvent("mode", val, "")
		}
		_ = c.writeLine(`{"ok":true}`)
	case "swipe_rel":
		dx := clampInt(optInt(req, "dx", 0), -500, 500)
		dy := clampInt(optInt(req, "dy", 0), -500, 500)
		if s.sink != nil && (dx != 0 || dy != 0) && !s.moveSuppressed() {
			sx, sy := scaleMouseDelta(dx, dy, s.getCursorSpeed())
			s.sink.MoveMouse(sx, sy)
		}
		_ = c.writeLine(`{"ok":true}`)
	case "tap_norm":
		if s.sink != nil {
			s.sink.MouseClick(0)
		}
		_ = c.writeLine(`{"ok":true}`)
	}
}

// queueText runs handleTextLive on one worker, in order. B-1: setClipboard (xclip) can take up to 2 s, and it ran in
// the loop that reads the phone, so every button behind a paste waited. One worker keeps "paste" before the "enter"
// that follows it. When 64 are waiting the newest is dropped, as with the events.
func (s *Server) queueText(op, val string) {
	s.textOnce.Do(func() {
		s.textq = make(chan [2]string, 64)
		go func() {
			for {
				select {
				case t := <-s.textq:
					s.handleTextLive(t[0], t[1])
				case <-s.stopCh:
					return
				}
			}
		}()
	})
	select {
	case s.textq <- [2]string{op, val}:
	default:
	}
}

func (s *Server) handleTextLive(op, val string) {
	if s.sink == nil {
		return
	}
	switch op {
	case "del":
		s.sink.KeyTap(14) // KEY_BACKSPACE
	case "enter":
		s.sink.KeyTap(28) // KEY_ENTER
	case "space":
		s.sink.KeyTap(57) // KEY_SPACE
	case "esc":
		s.sink.KeyTap(1) // KEY_ESC
	default:
		// R4: the phone "text" command (op paste) goes through the X clipboard + Ctrl+V: long text and accents work.
		// Without xclip it types letter by letter as before (240 chars at most).
		if op == "paste" && val != "" && setClipboard(val) == nil {
			s.sink.KeyCombo([]uint16{uinput.KeyLeftCtrl}, 47) // KEY_V
			return
		}
		if len(val) == 0 || len(val) > 240 {
			return
		}
		for _, r := range val {
			if shift, code, ok := CharToLinuxKey(r); ok {
				s.sink.KeyChord(shift, code)
			}
		}
	}
}

// SendRetroCommand validates and forwards a network command to RetroArch UDP port 55355.
func (s *Server) SendRetroCommand(action string) bool {
	if !ValidateRetroAction(action) {
		return false
	}
	s.sendRetroUDP(action)
	return true
}

func (s *Server) sendRetroUDP(cmd string) {
	s.retroMu.Lock()
	defer s.retroMu.Unlock()
	for try := 0; try < 2; try++ {
		if s.retroConn == nil {
			conn, err := net.Dial("udp4", s.cfg.RetroUDPAddr)
			if err != nil {
				return
			}
			s.retroConn = conn
		}
		_ = s.retroConn.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
		if _, err := s.retroConn.Write([]byte(cmd)); err == nil {
			return
		}
		_ = s.retroConn.Close() // reopen once and retry
		s.retroConn = nil
	}
}

func (s *Server) handleLanding(w http.ResponseWriter, r *http.Request) {
	snap := s.Snapshot()
	html := fmt.Sprintf(`<!doctype html><html><head><meta charset='utf-8'>
<meta name='viewport' content='width=device-width,initial-scale=1'>
<title>Aegis OS Remote</title>
<style>`+webui.Root+`body{background:var(--bg);color:var(--text);font-family:sans-serif;margin:0;padding:28px;text-align:center}
.card{max-width:420px;margin:24px auto;background:var(--surface);border:1px solid var(--border);border-radius:16px;padding:24px}
.btn{background:var(--surface);color:var(--text);border:1px solid var(--border);text-decoration:none;font-weight:700;padding:14px;border-radius:10px;margin:12px 0}
.btn.main{background:var(--accent);color:var(--on-accent);border-color:var(--accent);font-size:19px;padding:18px}
.meta{color:var(--muted);font-size:14px;line-height:1.5}.warn{color:var(--warn)}.pin{font-size:28px;letter-spacing:6px;color:var(--accent);font-weight:700;margin:10px 0}</style></head>
<body><div class='card'><h2>Aegis OS Web Hub &amp; Remote</h2>
%s<p class='meta'>Administra aplicaciones, juegos y hardware desde cualquier navegador en la red local:</p>
<a class='btn' href='/apps'>Instalador Universal de Apps y Personalizacion</a>
<a class='btn' href='/arcade'>Gestor Web de ROMs, BIOS y Caratulas</a>
<a class='btn' href='/theme'>Editor de Temas y Tamano</a>
<a class='btn' href='/hw'>Hardware (Wi-Fi, Bluetooth, Audio HDMI)</a>
<p class='meta'>Equipo: <b>%s:%d</b></p>
<p class='meta'>El PIN de vinculacion aparece solo en la pantalla de la TV.</p>
<div style='text-align:left;margin-top:18px;padding-top:14px;border-top:1px solid var(--border)'>
<label><input type='checkbox' id='pinreq'> Pedir el PIN para abrir estas paginas y vincular el control</label>
<p class='meta' id='pinmsg'>Desactivado por defecto.</p></div>
<script>
fetch('/api/security').then(r=>r.json()).then(d=>{document.getElementById('pinreq').checked=!!d.require_pin;});
document.getElementById('pinreq').addEventListener('change',async e=>{
const r=await fetch('/api/security',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({require_pin:e.target.checked})});
const d=await r.json();document.getElementById('pinreq').checked=!!d.require_pin;
document.getElementById('pinmsg').textContent=d.require_pin?'PIN activado: pidelo en la pantalla de la TV.':'PIN desactivado.';});
</script>
</div></body></html>`, s.landingAPK(), snap.IP, snap.TCPPort)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(html))
}

// landingAPK is the first block of the landing page (0.8.7): the big download button of the phone app, or a notice
// when this TV has no APK. The QR of the TV leads here, so the app must be the first thing the phone sees.
func (s *Server) landingAPK() string {
	if ok, size := s.apkInfo(); ok {
		return fmt.Sprintf(`<a class='btn main' id='apk' href='/%s' download>Descargar app AegisRemote (APK)</a>
<p class='meta'>%.1f MB. Si el celular bloquea la instalacion, permite instalar apps desconocidas para el navegador.</p>
<p class='meta warn' id='apksig'>Si ya tienes AegisRemote instalada, desinstálala primero (la firma cambió) y vuelve a emparejar con el QR.<br>
<span lang='en'>If AegisRemote is already installed, uninstall it first (the signature changed) and pair again with the QR.</span></p>
`, apkName, float64(size)/(1<<20))
	}
	return `<p class='meta warn' id='apk'>La app AegisRemote (APK) no esta en esta TV. Copiala a la carpeta de assets o actualiza Aegis OS.</p>
`
}

func (s *Server) handleAPIStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	snap := s.Snapshot()
	if !isLoopback(r) {
		snap.PairedPhones = nil
		snap.PIN = ""                                              // the pairing PIN is shown on the TV only
		snap.PairURL, snap.PairQRSize, snap.PairQRBits = "", 0, "" // the pair link and its QR carry the PIN
	}
	_ = json.NewEncoder(w).Encode(snap)
}

// handleAPK serves the phone app from AssetsDir. It needs no PIN (requireAuth lets it through) so a phone can
// install the app before pairing. GET, HEAD and simple Range requests work (http.ServeContent).
func (s *Server) handleAPK(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var f *os.File
	var err error
	if s.cfg.AssetsDir != "" {
		f, err = os.Open(filepath.Join(s.cfg.AssetsDir, apkName))
	}
	if f == nil || err != nil {
		http.Error(w, "AegisRemote.apk no esta en esta TV.\nAegisRemote.apk is not available on this TV.", http.StatusNotFound)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() <= 0 {
		http.Error(w, "AegisRemote.apk no esta en esta TV.\nAegisRemote.apk is not available on this TV.", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("Content-Disposition", `attachment; filename="`+apkName+`"`)
	http.ServeContent(w, r, apkName, fi.ModTime(), f)
}

func (s *Server) handleArcadePlaceholder(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte("<!doctype html><html><style>" + webui.Root + "</style><body style='background:var(--bg);color:var(--text);font-family:sans-serif;padding:28px'><h2>Gestor Web Arcade</h2><p>Disponible en Fase 3.</p></body></html>"))
}

// handleUDPMove handles one AGMV packet from ip (sender address, no port). Only packets with the right PIN
// count toward the rate cap, so a flood of bad ones cannot starve the real phone. Bad PINs go to the
// per-IP limiter shared with the TCP remote and the web login.
func (s *Server) handleUDPMove(msg, ip string) {
	// Format: AGMV:<pin>:<dx>:<dy>
	parts := strings.Split(msg, ":")
	if len(parts) != 4 || s.sink == nil {
		return
	}
	if s.limiter.blocked(ip) {
		return
	}
	pin := parts[1]
	s.mu.Lock()
	expectedPIN := s.pin
	spd := s.cursorSpeed
	s.mu.Unlock()
	// The PIN is always required, compared in constant time.
	if subtle.ConstantTimeCompare([]byte(pin), []byte(expectedPIN)) != 1 {
		s.limiter.fail(ip)
		return
	}
	// At most udpMoveMax valid packets per second, the rest are dropped.
	s.mu.Lock()
	now := time.Now()
	if now.Sub(s.udpWinStart) >= time.Second {
		s.udpWinStart, s.udpWinCount = now, 0
	}
	s.udpWinCount++
	over := s.udpWinCount > udpMoveMax
	s.mu.Unlock()
	if over {
		return
	}
	dx, err1 := strconv.Atoi(parts[2])
	dy, err2 := strconv.Atoi(parts[3])
	if err1 != nil || err2 != nil {
		return
	}
	dx = clampInt(dx, -400, 400)
	dy = clampInt(dy, -400, 400)
	if dx == 0 && dy == 0 { // M-8: before moveSuppressed, same rule as the TCP mouse_move
		return
	}
	if s.isInGame() || s.moveSuppressed() {
		return
	}
	sx, sy := scaleMouseDelta(dx, dy, spd)
	s.sink.MoveMouse(sx, sy)
}

func optInt(m map[string]any, key string, def int) int {
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	if f, ok := v.(float64); ok {
		return int(f)
	}
	return def
}

func optBool(m map[string]any, key string, def bool) bool {
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	if b, ok := v.(bool); ok {
		return b
	}
	return def
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// handlePair answers http://<ip>:<port>/pair?pin=1234[&port=8766]: a small page with the aegisremote://pair link
// (opens the app 1.2) and the APK download link. It needs no login: it only repeats what the link carries, and
// never the PIN the TV holds.
func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pin := strings.TrimSpace(q.Get("pin"))
	okPin := len(pin) == 4
	for _, c := range pin {
		if c < '0' || c > '9' {
			okPin = false
		}
	}
	host, reqPort := r.Host, ""
	if h, p, err := net.SplitHostPort(host); err == nil {
		host, reqPort = h, p
	}
	// The app rejects names: use the request address only when it is a private IPv4, else the TV's own.
	if !isPrivateIPv4(net.ParseIP(host)) {
		host = ""
		if ip := privateIP(); ip != nil {
			host = ip.String()
		}
	}
	port := s.boundTCPPort()
	if p := firstNonEmpty(q.Get("port"), q.Get("tcp_port")); p != "" {
		if n, err := strconv.Atoi(p); err == nil && n > 0 && n < 65536 {
			port = n
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if host == "" {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("<!doctype html><meta charset=utf-8><title>Aegis</title><p>Entra con la direccion numerica de la TV (por ejemplo 192.168.1.50).<br>Open this page with the TV's numeric address."))
		return
	}
	link := fmt.Sprintf("aegisremote://pair?host=%s&port=%d", url.QueryEscape(host), port)
	if okPin { // only a pin the visitor's own link carried; never the TV's PIN
		link += "&pin=" + url.QueryEscape(pin)
	}
	apkHost := host
	if reqPort != "" {
		apkHost = net.JoinHostPort(host, reqPort)
	}
	apk := fmt.Sprintf("http://%s/%s", apkHost, apkName)
	_, _ = fmt.Fprintf(w, "<!doctype html><meta charset=utf-8><meta name=viewport content=\"width=device-width\"><title>Aegis</title>"+
		"<h2>Aegis Remote</h2><p><a href=\"%s\">Abrir la app y conectar / Open the app and connect</a></p>"+
		"<p>El PIN se ve en la TV. / The PIN is on the TV.</p>"+
		"<p><a href=\"%s\">Bajar la app / Download the app</a></p>", html.EscapeString(link), html.EscapeString(apk))
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
