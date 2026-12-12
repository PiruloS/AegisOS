package hardware

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// WiFiNetwork represents one scanned access point returned by wpa_cli or iw.
type WiFiNetwork struct {
	SSID      string `json:"ssid"`
	BSSID     string `json:"bssid,omitempty"`
	SignalDBM int    `json:"signal_dbm"`
	SignalPct int    `json:"signal_pct"`
	Security  string `json:"security"`
	Connected bool   `json:"connected"`
}

// WiFiStatus reports interface presence and current link status.
type WiFiStatus struct {
	Available bool          `json:"available"`
	Iface     string        `json:"iface,omitempty"`
	Connected bool          `json:"connected"`
	SSID      string        `json:"ssid,omitempty"`
	IPAddress string        `json:"ip,omitempty"`
	State     string        `json:"state,omitempty"`
	Networks  []WiFiNetwork `json:"networks,omitempty"`
}

func dbmToPercent(dbm int) int {
	if dbm >= -50 {
		return 100
	}
	if dbm <= -100 {
		return 0
	}
	return 2 * (dbm + 100)
}

func parseSecurityFlags(flags string) string {
	upper := strings.ToUpper(flags)
	switch {
	case strings.Contains(upper, "SAE") || strings.Contains(upper, "WPA3"):
		return "WPA3"
	case strings.Contains(upper, "WPA2") || strings.Contains(upper, "RSN"):
		return "WPA2"
	case strings.Contains(upper, "WPA"):
		return "WPA"
	case strings.Contains(upper, "WEP"):
		return "WEP"
	default:
		return "OPEN"
	}
}

func (m *Service) detectWiFiIface() string {
	matches, _ := m.Runner.Glob("/sys/class/net/*/wireless")
	sort.Strings(matches)
	for _, p := range matches {
		iface := filepath.Base(filepath.Dir(p))
		if iface != "" {
			return iface
		}
	}
	if iwBin, err := m.Runner.LookPath("iw"); err == nil {
		if out, err := m.Runner.Run(3*time.Second, iwBin, "dev"); err == nil {
			for _, line := range strings.Split(out, "\n") {
				f := strings.Fields(line)
				if len(f) >= 2 && f[0] == "Interface" {
					return f[1]
				}
			}
		}
	}
	return ""
}

func (m *Service) ensureWPASupplicant(iface string) error {
	if iface == "" {
		return fmt.Errorf("no_wifi_interface")
	}
	if wpaCli, err := m.Runner.LookPath("wpa_cli"); err == nil {
		if _, err := m.Runner.Run(2*time.Second, wpaCli, "-i", iface, "ping"); err == nil {
			return nil
		}
	}
	wpaBin, err := m.Runner.LookPath("wpa_supplicant")
	if err != nil {
		return fmt.Errorf("wpa_supplicant_not_installed")
	}
	confPath := filepath.Join(m.StateDir, "wpa_supplicant.conf")
	if _, err := m.Runner.ReadFile(confPath); err != nil {
		base := "ctrl_interface=/var/run/wpa_supplicant\nupdate_config=1\n"
		_ = m.Runner.WriteFile(confPath, []byte(base), 0o600)
	}
	_, _ = m.runPrivilege(3*time.Second, wpaBin, "-B", "-i", iface, "-c", confPath)
	return nil
}

// WiFiInfo inspects current interface and link state without forcing a blocking scan.
func (m *Service) WiFiInfo() WiFiStatus {
	iface := m.detectWiFiIface()
	if iface == "" {
		return WiFiStatus{Available: false}
	}
	st := WiFiStatus{Available: true, Iface: iface, State: "DISCONNECTED"}
	if wpaCli, err := m.Runner.LookPath("wpa_cli"); err == nil {
		if out, err := m.Runner.Run(3*time.Second, wpaCli, "-i", iface, "status"); err == nil {
			for _, line := range strings.Split(out, "\n") {
				k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
				if !ok {
					continue
				}
				switch k {
				case "ssid":
					st.SSID = v
				case "ip_address":
					st.IPAddress = v
				case "wpa_state":
					st.State = v
				}
			}
		}
		if st.State == "COMPLETED" && st.SSID != "" {
			st.Connected = true
		}
		if out, err := m.Runner.Run(3*time.Second, wpaCli, "-i", iface, "scan_results"); err == nil {
			st.Networks = ParseWPAScanResults(out, st.SSID)
		}
	}
	return st
}

// ScanWiFi triggers an active scan via wpa_cli (or iw fallback) and returns deduplicated networks.
func (m *Service) ScanWiFi() (WiFiStatus, error) {
	iface := m.detectWiFiIface()
	if iface == "" {
		return WiFiStatus{Available: false}, fmt.Errorf("no_wifi_interface")
	}
	_ = m.ensureWPASupplicant(iface)
	if wpaCli, err := m.Runner.LookPath("wpa_cli"); err == nil {
		_, _ = m.Runner.Run(5*time.Second, wpaCli, "-i", iface, "scan")
		if out, err := m.Runner.Run(4*time.Second, wpaCli, "-i", iface, "scan_results"); err == nil {
			st := m.WiFiInfo()
			st.Networks = ParseWPAScanResults(out, st.SSID)
			return st, nil
		}
	}
	if iwBin, err := m.Runner.LookPath("iw"); err == nil {
		out, err := m.runPrivilege(8*time.Second, iwBin, "dev", iface, "scan")
		if err != nil {
			return m.WiFiInfo(), err
		}
		st := m.WiFiInfo()
		st.Networks = ParseIWScanResults(out, st.SSID)
		return st, nil
	}
	return m.WiFiInfo(), fmt.Errorf("wifi_tools_missing")
}

// ConnectWiFiOpt associates to an SSID via wpa_cli, saves wpa_supplicant.conf, and runs udhcpc.
// hidden sets scan_ssid=1 so a network that does not announce its name can be found (wave 7 C).
func (m *Service) ConnectWiFiOpt(ssid, password string, hidden bool) (WiFiStatus, error) {
	ssid = strings.TrimSpace(ssid)
	if ssid == "" {
		return m.WiFiInfo(), fmt.Errorf("empty_ssid")
	}
	iface := m.detectWiFiIface()
	if iface == "" {
		return WiFiStatus{Available: false}, fmt.Errorf("no_wifi_interface")
	}
	if err := m.ensureWPASupplicant(iface); err != nil {
		return m.WiFiInfo(), err
	}
	wpaCli, err := m.Runner.LookPath("wpa_cli")
	if err != nil {
		return m.WiFiInfo(), fmt.Errorf("wpa_cli_missing")
	}
	netOut, err := m.Runner.Run(3*time.Second, wpaCli, "-i", iface, "add_network")
	if err != nil {
		return m.WiFiInfo(), err
	}
	netID := strings.TrimSpace(netOut)
	if _, err := strconv.Atoi(netID); err != nil {
		lines := strings.Fields(netOut)
		if len(lines) == 0 {
			return m.WiFiInfo(), fmt.Errorf("add_network_failed: %s", netOut)
		}
		netID = lines[len(lines)-1]
	}

	quotedSSID := fmt.Sprintf("%q", ssid)
	if _, err := m.Runner.Run(3*time.Second, wpaCli, "-i", iface, "set_network", netID, "ssid", quotedSSID); err != nil {
		return m.WiFiInfo(), err
	}
	if hidden {
		_, _ = m.Runner.Run(3*time.Second, wpaCli, "-i", iface, "set_network", netID, "scan_ssid", "1")
	}
	if password == "" {
		_, _ = m.Runner.Run(3*time.Second, wpaCli, "-i", iface, "set_network", netID, "key_mgmt", "NONE")
	} else {
		quotedPSK := fmt.Sprintf("%q", password)
		if _, err := m.Runner.Run(3*time.Second, wpaCli, "-i", iface, "set_network", netID, "psk", quotedPSK); err != nil {
			return m.WiFiInfo(), err
		}
	}
	_, _ = m.Runner.Run(3*time.Second, wpaCli, "-i", iface, "enable_network", netID)
	_, _ = m.Runner.Run(3*time.Second, wpaCli, "-i", iface, "select_network", netID)
	_, _ = m.Runner.Run(3*time.Second, wpaCli, "-i", iface, "save_config")

	if udhcpc, err := m.Runner.LookPath("udhcpc"); err == nil {
		_, _ = m.runPrivilege(8*time.Second, udhcpc, "-i", iface, "-n", "-q")
	}
	return m.WiFiInfo(), nil
}

// DisconnectWiFi drops the active wireless association.
func (m *Service) DisconnectWiFi() (WiFiStatus, error) {
	iface := m.detectWiFiIface()
	if iface == "" {
		return WiFiStatus{Available: false}, fmt.Errorf("no_wifi_interface")
	}
	if wpaCli, err := m.Runner.LookPath("wpa_cli"); err == nil {
		_, err = m.Runner.Run(3*time.Second, wpaCli, "-i", iface, "disconnect")
		return m.WiFiInfo(), err
	}
	return m.WiFiInfo(), fmt.Errorf("wpa_cli_missing")
}

func (m *Service) runPrivilege(timeout time.Duration, bin string, args ...string) (string, error) {
	if os.Geteuid() == 0 {
		return m.Runner.Run(timeout, bin, args...)
	}
	if sudo, err := m.Runner.LookPath("sudo"); err == nil {
		full := append([]string{"-n", bin}, args...)
		return m.Runner.Run(timeout, sudo, full...)
	}
	return m.Runner.Run(timeout, bin, args...)
}

// ParseWPAScanResults parses tab-delimited `wpa_cli scan_results` output and deduplicates by SSID.
func ParseWPAScanResults(raw, activeSSID string) []WiFiNetwork {
	bySSID := make(map[string]WiFiNetwork)
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "bssid") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 5 {
			fields = strings.Fields(line)
			if len(fields) < 5 {
				continue
			}
		}
		bssid := strings.TrimSpace(fields[0])
		sig, err := strconv.Atoi(strings.TrimSpace(fields[2]))
		if err != nil {
			sig = -75
		}
		flags := strings.TrimSpace(fields[3])
		ssid := strings.TrimSpace(strings.Join(fields[4:], " "))
		if ssid == "" || strings.HasPrefix(ssid, `\x00`) {
			continue
		}
		cand := WiFiNetwork{
			SSID:      ssid,
			BSSID:     bssid,
			SignalDBM: sig,
			SignalPct: dbmToPercent(sig),
			Security:  parseSecurityFlags(flags),
			Connected: activeSSID != "" && ssid == activeSSID,
		}
		prev, exists := bySSID[ssid]
		if !exists || (cand.Connected && !prev.Connected) || (cand.Connected == prev.Connected && cand.SignalDBM > prev.SignalDBM) {
			bySSID[ssid] = cand
		}
	}
	out := make([]WiFiNetwork, 0, len(bySSID))
	for _, n := range bySSID {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Connected != out[j].Connected {
			return out[i].Connected
		}
		if out[i].SignalDBM != out[j].SignalDBM {
			return out[i].SignalDBM > out[j].SignalDBM
		}
		return out[i].SSID < out[j].SSID
	})
	return out
}

// ParseIWScanResults parses fallback `iw dev <iface> scan` output.
func ParseIWScanResults(raw, activeSSID string) []WiFiNetwork {
	bySSID := make(map[string]WiFiNetwork)
	var cur WiFiNetwork
	flush := func() {
		if cur.SSID == "" {
			return
		}
		if cur.Security == "" {
			cur.Security = "OPEN"
		}
		cur.Connected = activeSSID != "" && cur.SSID == activeSSID
		prev, exists := bySSID[cur.SSID]
		if !exists || cur.SignalDBM > prev.SignalDBM {
			bySSID[cur.SSID] = cur
		}
	}
	for _, line := range strings.Split(raw, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "BSS ") {
			flush()
			f := strings.Fields(trim)
			bssid := ""
			if len(f) >= 2 {
				bssid = strings.TrimSuffix(f[1], "(on")
			}
			cur = WiFiNetwork{BSSID: bssid, SignalDBM: -75, SignalPct: 50}
		} else if strings.HasPrefix(trim, "SSID:") {
			cur.SSID = strings.TrimSpace(strings.TrimPrefix(trim, "SSID:"))
		} else if strings.HasPrefix(trim, "signal:") {
			f := strings.Fields(strings.TrimPrefix(trim, "signal:"))
			if len(f) > 0 {
				if fv, err := strconv.ParseFloat(f[0], 64); err == nil {
					cur.SignalDBM = int(fv)
					cur.SignalPct = dbmToPercent(cur.SignalDBM)
				}
			}
		} else if strings.HasPrefix(trim, "RSN:") {
			cur.Security = "WPA2"
		} else if strings.HasPrefix(trim, "WPA:") && cur.Security == "" {
			cur.Security = "WPA"
		}
	}
	flush()
	out := make([]WiFiNetwork, 0, len(bySSID))
	for _, n := range bySSID {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SignalDBM != out[j].SignalDBM {
			return out[i].SignalDBM > out[j].SignalDBM
		}
		return out[i].SSID < out[j].SSID
	})
	return out
}
