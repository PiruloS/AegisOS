package hardware

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrNotAvailable is the answer of the wave 7 C commands when a tool the ISO may lack is missing
// (wpa_cli, bluetoothctl, amixer, ping...). The TV shows "No disponible" for it.
var ErrNotAvailable = errors.New("not_available")

// SavedWiFi is one network the supplicant remembers.
type SavedWiFi struct {
	SSID    string `json:"ssid"`
	ID      int    `json:"id"`
	Current bool   `json:"current"`
}

// ConnectWiFi joins a visible network (see ConnectWiFiOpt for hidden ones).
func (m *Service) ConnectWiFi(ssid, password string) (WiFiStatus, error) {
	return m.ConnectWiFiOpt(ssid, password, false)
}

// ParseWPAListNetworks reads `wpa_cli list_networks` ("network id / ssid / bssid / flags", tab separated).
// Rows without a number or without a name are skipped.
func ParseWPAListNetworks(raw string) []SavedWiFi {
	out := []SavedWiFi{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		f := strings.Split(line, "\t")
		if len(f) < 2 {
			continue
		}
		id, err := strconv.Atoi(strings.TrimSpace(f[0]))
		if err != nil || id < 0 {
			continue
		}
		ssid := f[1]
		if strings.TrimSpace(ssid) == "" {
			continue
		}
		cur := len(f) >= 4 && strings.Contains(f[3], "[CURRENT]")
		out = append(out, SavedWiFi{SSID: ssid, ID: id, Current: cur})
	}
	return out
}

var confSSIDRe = regexp.MustCompile(`(?m)^\s*ssid="(.*)"\s*$`)

// ParseWPAConfNetworks lists the names in a wpa_supplicant.conf (fallback when wpa_cli does not answer).
// Ids are the position in the file, which is how wpa_supplicant numbers them.
func ParseWPAConfNetworks(conf string) []SavedWiFi {
	out := []SavedWiFi{}
	for i, m := range confSSIDRe.FindAllStringSubmatch(conf, -1) {
		if m[1] != "" {
			out = append(out, SavedWiFi{SSID: m[1], ID: i})
		}
	}
	return out
}

// SavedWiFiList returns the remembered networks; Current marks the one in use.
func (m *Service) SavedWiFiList() ([]SavedWiFi, error) {
	iface := m.detectWiFiIface()
	if iface == "" {
		return []SavedWiFi{}, fmt.Errorf("no_wifi_interface")
	}
	if wpaCli, err := m.Runner.LookPath("wpa_cli"); err == nil {
		if out, err := m.Runner.Run(3*time.Second, wpaCli, "-i", iface, "list_networks"); err == nil {
			return ParseWPAListNetworks(out), nil
		}
	}
	conf, err := m.Runner.ReadFile(m.StateDir + "/wpa_supplicant.conf")
	if err != nil {
		return []SavedWiFi{}, nil // nothing saved yet
	}
	return ParseWPAConfNetworks(conf), nil
}

// ValidSSID rejects empty names, line breaks and NUL, which must never reach wpa_cli or the .conf.
func ValidSSID(ssid string) bool {
	return strings.TrimSpace(ssid) != "" && len(ssid) <= 32*4 && !strings.ContainsAny(ssid, "\r\n\x00")
}

// ForgetWiFi removes every saved network with this name and saves the .conf. The network is found by name,
// never by number, because numbers can change. If it was the one in use the link drops.
func (m *Service) ForgetWiFi(ssid string) (WiFiStatus, error) {
	if !ValidSSID(ssid) {
		return m.WiFiInfo(), fmt.Errorf("invalid_ssid")
	}
	iface := m.detectWiFiIface()
	if iface == "" {
		return WiFiStatus{Available: false}, fmt.Errorf("no_wifi_interface")
	}
	wpaCli, err := m.Runner.LookPath("wpa_cli")
	if err != nil {
		return m.WiFiInfo(), ErrNotAvailable
	}
	removed, wasCurrent := 0, false
	for guard := 0; guard < 16; guard++ { // list again after each removal: ids may move
		out, err := m.Runner.Run(3*time.Second, wpaCli, "-i", iface, "list_networks")
		if err != nil {
			return m.WiFiInfo(), err
		}
		id := -1
		for _, n := range ParseWPAListNetworks(out) {
			if n.SSID == ssid {
				id, wasCurrent = n.ID, wasCurrent || n.Current
				break
			}
		}
		if id < 0 {
			break
		}
		if _, err := m.Runner.Run(3*time.Second, wpaCli, "-i", iface, "remove_network", strconv.Itoa(id)); err != nil {
			return m.WiFiInfo(), err
		}
		removed++
	}
	if removed == 0 {
		return m.WiFiInfo(), fmt.Errorf("not_saved")
	}
	_, _ = m.Runner.Run(3*time.Second, wpaCli, "-i", iface, "save_config")
	if wasCurrent {
		_, _ = m.Runner.Run(3*time.Second, wpaCli, "-i", iface, "disconnect")
	}
	return m.WiFiInfo(), nil
}
