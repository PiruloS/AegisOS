package hardware

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"aegis/internal/state"
)

// Snapshot aggregates GPU, VA-API, Wi-Fi, Bluetooth, and Audio status for UI and HTTP /hw.
type Snapshot struct {
	CPU          string      `json:"cpu"`
	GPUDriver    string      `json:"gpu_driver"`
	HasDRM       bool        `json:"has_drm"`
	VAAPI        string      `json:"vaapi"`
	EthConnected bool        `json:"eth_connected"`
	EthIface     string      `json:"eth_iface,omitempty"`
	EthIP        string      `json:"eth_ip,omitempty"`
	WiFi         WiFiStatus  `json:"wifi"`
	BT           BTStatus    `json:"bt"`
	Audio        AudioStatus `json:"audio"`
}

// Service coordinates hardware discovery and control across Linux subsystems.
type Service struct {
	Runner   Runner
	StateDir string

	mu           sync.Mutex
	cachedCPU    string
	cachedGPU    string
	cachedDRM    bool
	cachedVAAPI  string
	staticDone   bool
	cachedSnap   *Snapshot
	cachedSnapAt time.Time
	micBusy      bool // a microphone test is running (audio_input.go)

	// bt is the last Bluetooth step (see bluetooth_state.go).
	bt btOps

	// Display changes wait for the user's confirmation (see display.go).
	dispTimer    *time.Timer
	dispDeadline time.Time
	dispPrev     []DisplayOutput
	dispCommit   func()
}

// NewService constructs a hardware Service backed by OSRunner.
func NewService(stateDir string) *Service {
	if stateDir == "" {
		stateDir = state.StateDir()
	}
	return &Service{
		Runner:   OSRunner{},
		StateDir: stateDir,
	}
}

func (m *Service) inspectStatic() (cpu, gpu string, hasDRM bool, vaapi string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.staticDone {
		return m.cachedCPU, m.cachedGPU, m.cachedDRM, m.cachedVAAPI
	}

	// CPU model
	if raw, err := m.Runner.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(raw, "\n") {
			if strings.HasPrefix(line, "model name") {
				if _, val, ok := strings.Cut(line, ":"); ok {
					cpu = strings.TrimSpace(val)
					break
				}
			}
		}
	}
	if cpu == "" {
		cpu = "x86_64"
	}

	// DRM / GPU kernel driver
	cards, _ := m.Runner.Glob("/dev/dri/card*")
	hasDRM = len(cards) > 0
	uevents, _ := m.Runner.Glob("/sys/class/drm/card*/device/uevent")
	sort.Strings(uevents)
	for _, ue := range uevents {
		if raw, err := m.Runner.ReadFile(ue); err == nil {
			for _, line := range strings.Split(raw, "\n") {
				if strings.HasPrefix(line, "DRIVER=") {
					gpu = strings.TrimSpace(strings.TrimPrefix(line, "DRIVER="))
					break
				}
			}
		}
		if gpu != "" {
			break
		}
	}
	if gpu == "" {
		if hasDRM {
			gpu = "drm"
		} else {
			gpu = "vesa"
		}
	}

	// VA-API driver verification (Intel iHD / i965 / Mesa)
	vaapi = "no disponible"
	if !hasDRM {
		vaapi = "inactivo (sin DRM)"
	} else if vainfo, err := m.Runner.LookPath("vainfo"); err == nil {
		env := ""
		if _, err := os.Stat("/dev/dri/renderD128"); err == nil {
			env = ""
		}
		_ = env
		out, verr := m.Runner.Run(3*time.Second, vainfo, "--display", "drm")
		vaapi = ParseVAInfo(out, verr)
	}

	m.cachedCPU = cpu
	m.cachedGPU = gpu
	m.cachedDRM = hasDRM
	m.cachedVAAPI = vaapi
	m.staticDone = true
	return cpu, gpu, hasDRM, vaapi
}

// ParseVAInfo extracts VA-API driver name and H.264/HEVC decode readiness from vainfo output.
func ParseVAInfo(out string, err error) string {
	drv := ""
	hasH264 := false
	hasHEVC := false
	for _, line := range strings.Split(out, "\n") {
		trim := strings.TrimSpace(line)
		low := strings.ToLower(trim)
		if strings.Contains(low, "vainfo: driver version:") {
			drv = strings.TrimSpace(trim[strings.Index(low, "version:")+8:])
		}
		if strings.Contains(trim, "VAProfileH264") && strings.Contains(trim, "VAEntrypointVLD") {
			hasH264 = true
		}
		if strings.Contains(trim, "VAProfileHEVC") && strings.Contains(trim, "VAEntrypointVLD") {
			hasHEVC = true
		}
	}
	if drv != "" {
		codecs := []string{}
		if hasH264 {
			codecs = append(codecs, "H264")
		}
		if hasHEVC {
			codecs = append(codecs, "HEVC")
		}
		if len(codecs) > 0 {
			return drv + " (" + strings.Join(codecs, "/") + ")"
		}
		return drv
	}
	if err != nil {
		return "sin driver VA-API"
	}
	return "listo"
}

// Snapshot collects live Wi-Fi, Bluetooth, Audio, GPU, and VA-API telemetry.
func (m *Service) Snapshot(statePath string) *Snapshot {
	cpu, gpu, drm, vaapi := m.inspectStatic()
	ethConn, ethIface, ethIP := m.detectEthernet()
	snap := &Snapshot{
		CPU:          cpu,
		GPUDriver:    gpu,
		HasDRM:       drm,
		VAAPI:        vaapi,
		EthConnected: ethConn,
		EthIface:     ethIface,
		EthIP:        ethIP,
		WiFi:         m.WiFiInfo(),
		BT:           m.BTInfo(),
		Audio:        m.AudioInfo(statePath),
	}
	m.mu.Lock()
	m.cachedSnap = snap
	m.cachedSnapAt = time.Now()
	m.mu.Unlock()
	return snap
}

// CachedSnapshot returns a recent hardware snapshot (refreshing every maxAge) so status polling stays sub-ms.
func (m *Service) CachedSnapshot(statePath string, maxAge time.Duration) *Snapshot {
	m.mu.Lock()
	snap := m.cachedSnap
	at := m.cachedSnapAt
	m.mu.Unlock()
	if snap != nil && (maxAge <= 0 || time.Since(at) < maxAge) {
		return snap
	}
	return m.Snapshot(statePath)
}

// InvalidateCache forces the next CachedSnapshot call to refresh live devices.
func (m *Service) InvalidateCache() {
	m.mu.Lock()
	m.cachedSnap = nil
	m.mu.Unlock()
}

// ApplySavedAudio reapplies persisted state.AudioDevice at daemon startup once audio backend settles.
func (m *Service) ApplySavedAudio(statePath string) {
	defer m.ApplySavedAudioIn(statePath) // 0.9.1: the microphone too (never opens it)
	saved := state.Load(statePath).AudioDevice
	if saved == "" {
		return
	}
	if !strings.HasPrefix(saved, "alsa:hw:") {
		if pactl, err := m.Runner.LookPath("pactl"); err == nil {
			for i := 0; i < 8; i++ {
				if _, err := m.Runner.Run(2*time.Second, pactl, "info"); err == nil {
					break
				}
				time.Sleep(500 * time.Millisecond)
			}
		}
	}
	_, _ = m.SelectAudioSink(saved, statePath)
}

// ResetStaticCache clears cached CPU/GPU/VA-API probe results (useful after hotplug or tests).
func (m *Service) ResetStaticCache() {
	m.mu.Lock()
	m.staticDone = false
	m.mu.Unlock()
}

// WPAConfigPath returns the managed wpa_supplicant.conf path in StateDir.
func (m *Service) WPAConfigPath() string {
	return filepath.Join(m.StateDir, "wpa_supplicant.conf")
}

func (m *Service) detectEthernet() (connected bool, iface string, ipAddr string) {
	carriers, _ := m.Runner.Glob("/sys/class/net/*/carrier")
	sort.Strings(carriers)
	for _, cp := range carriers {
		ifc := filepath.Base(filepath.Dir(cp))
		if ifc == "" || ifc == "lo" || strings.HasPrefix(ifc, "docker") || strings.HasPrefix(ifc, "veth") || strings.HasPrefix(ifc, "virbr") || strings.HasPrefix(ifc, "tun") {
			continue
		}
		if _, err := m.Runner.ReadFile(filepath.Join("/sys/class/net", ifc, "wireless", "uevent")); err == nil {
			continue
		}
		if raw, err := m.Runner.ReadFile(cp); err == nil && strings.TrimSpace(raw) == "1" {
			connected = true
			iface = ifc
			ipAddr = m.readIfaceIPv4(ifc)
			if ipAddr == "" {
				if udhcpc, err := m.Runner.LookPath("udhcpc"); err == nil {
					_, _ = m.runPrivilege(4*time.Second, udhcpc, "-n", "-q", "-t", "2", "-i", ifc)
					ipAddr = m.readIfaceIPv4(ifc)
				}
			}
			return connected, iface, ipAddr
		}
	}
	return false, "", ""
}

func (m *Service) readIfaceIPv4(ifc string) string {
	if ipBin, err := m.Runner.LookPath("ip"); err == nil {
		if out, err := m.Runner.Run(2*time.Second, ipBin, "-4", "-o", "addr", "show", "dev", ifc); err == nil {
			for _, f := range strings.Fields(out) {
				if strings.Contains(f, "/") && strings.Contains(f, ".") {
					return strings.SplitN(f, "/", 2)[0]
				}
			}
		}
	}
	return ""
}
