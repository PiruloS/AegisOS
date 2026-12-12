package hardware

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

var macPattern = regexp.MustCompile(`^([0-9A-Fa-f]{2}:){5}[0-9A-Fa-f]{2}$`)

// BTDevice describes a discovered, paired, or connected Bluetooth peripheral.
type BTDevice struct {
	MAC       string `json:"mac"`
	Name      string `json:"name"`
	Paired    bool   `json:"paired"`
	Connected bool   `json:"connected"`
}

// BTStatus summarizes Bluetooth controller and known device state.
type BTStatus struct {
	Available  bool       `json:"available"`
	Powered    bool       `json:"powered"`
	Controller string     `json:"controller,omitempty"`
	Devices    []BTDevice `json:"devices,omitempty"`
	// Op is the state of the last scan / pair / connect (see BTStep).
	Op BTStep `json:"op"`
}

// BTInfo inspects Bluetooth adapter state and paired/known devices via bluetoothctl.
func (m *Service) BTInfo() BTStatus {
	st := m.btInfo()
	st.Op = m.BTStepNow()
	return st
}

func (m *Service) btInfo() BTStatus { return m.btInfoT(3 * time.Second) }

// btInfoT is btInfo with a time limit for each bluetoothctl call (up to 4 calls).
func (m *Service) btInfoT(per time.Duration) BTStatus {
	st := BTStatus{}
	hcis, _ := m.Runner.Glob("/sys/class/bluetooth/hci*")
	btctl, err := m.Runner.LookPath("bluetoothctl")
	if err != nil {
		st.Available = len(hcis) > 0
		return st
	}
	showOut, err := m.Runner.Run(per, btctl, "show")
	if err != nil && len(hcis) == 0 && !strings.Contains(showOut, "Controller") {
		return st
	}
	if strings.Contains(showOut, "Controller ") {
		st.Available = true
	} else {
		st.Available = len(hcis) > 0
	}
	for _, line := range strings.Split(showOut, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "Name:") {
			st.Controller = strings.TrimSpace(strings.TrimPrefix(trim, "Name:"))
		} else if strings.HasPrefix(trim, "Powered:") {
			st.Powered = strings.Contains(strings.ToLower(trim), "yes")
		}
	}
	if !st.Available {
		return st
	}

	allOut, _ := m.Runner.Run(per, btctl, "devices")
	pairedOut, _ := m.Runner.Run(per, btctl, "devices", "Paired")
	connOut, _ := m.Runner.Run(per, btctl, "devices", "Connected")
	st.Devices = MergeBTDevices(allOut, pairedOut, connOut)
	return st
}

// SetBTPower enables or disables the Bluetooth controller via bluetoothctl.
func (m *Service) SetBTPower(on bool) (BTStatus, error) {
	btctl, err := m.Runner.LookPath("bluetoothctl")
	if err != nil {
		return m.BTInfo(), fmt.Errorf("bluetoothctl_missing")
	}
	arg := "off"
	if on {
		arg = "on"
	}
	if _, err := m.Runner.Run(4*time.Second, btctl, "power", arg); err != nil {
		return m.BTInfo(), err
	}
	return m.BTInfo(), nil
}

// ScanBT turns Bluetooth power on if needed and discovers peripherals for ~5 seconds.
//
// Contract (L-6): the error is only "bluetoothctl_missing". With no adapter it still answers ok with
// Op.Code = "bt_failed_no_adapter", so callers (the TV) must read Op.Code, not only the error.
func (m *Service) ScanBT(seconds int) (BTStatus, error) {
	if seconds <= 0 || seconds > 15 {
		seconds = 5
	}
	btctl, err := m.Runner.LookPath("bluetoothctl")
	if err != nil {
		return m.BTInfo(), fmt.Errorf("bluetoothctl_missing")
	}
	_ = btctl
	st, _ := m.ScanBTState(seconds)
	return st, nil
}

// ConnectBT trusts, pairs if needed, and connects to a Bluetooth MAC address.
func (m *Service) ConnectBT(mac string) (BTStatus, error) {
	mac = strings.ToUpper(strings.TrimSpace(mac))
	if !macPattern.MatchString(mac) {
		return m.BTInfo(), fmt.Errorf("invalid_mac")
	}
	if _, err := m.Runner.LookPath("bluetoothctl"); err != nil {
		m.setBT(BTStateFailed, BTCauseNoAdapter, "", "")
		return m.BTInfo(), fmt.Errorf("bluetoothctl_missing")
	}
	st, step := m.ConnectBTState(mac)
	if step.State == BTStateFailed {
		return st, fmt.Errorf("bt_connect_failed: %s", step.Cause)
	}
	return st, nil
}

// DisconnectBT disconnects a Bluetooth peripheral cleanly.
func (m *Service) DisconnectBT(mac string) (BTStatus, error) {
	mac = strings.ToUpper(strings.TrimSpace(mac))
	if !macPattern.MatchString(mac) {
		return m.BTInfo(), fmt.Errorf("invalid_mac")
	}
	btctl, err := m.Runner.LookPath("bluetoothctl")
	if err != nil {
		return m.BTInfo(), fmt.Errorf("bluetoothctl_missing")
	}
	_, err = m.Runner.Run(5*time.Second, btctl, "disconnect", mac)
	return m.BTInfo(), err
}

// MergeBTDevices parses `bluetoothctl devices` outputs and merges paired/connected flags.
func MergeBTDevices(allOut, pairedOut, connOut string) []BTDevice {
	parseMap := func(raw string) map[string]string {
		res := make(map[string]string)
		for _, line := range strings.Split(raw, "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "Device ") {
				continue
			}
			rest := strings.TrimPrefix(line, "Device ")
			mac, name, ok := strings.Cut(rest, " ")
			if !ok {
				continue
			}
			mac = strings.ToUpper(strings.TrimSpace(mac))
			if macPattern.MatchString(mac) {
				res[mac] = strings.TrimSpace(name)
			}
		}
		return res
	}

	all := parseMap(allOut)
	paired := parseMap(pairedOut)
	conn := parseMap(connOut)
	for m, n := range paired {
		if _, ok := all[m]; !ok {
			all[m] = n
		}
	}
	for m, n := range conn {
		if _, ok := all[m]; !ok {
			all[m] = n
		}
	}
	out := make([]BTDevice, 0, len(all))
	for mac, name := range all {
		if name == "" {
			name = mac
		}
		_, isP := paired[mac]
		_, isC := conn[mac]
		out = append(out, BTDevice{MAC: mac, Name: name, Paired: isP, Connected: isC})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Connected != out[j].Connected {
			return out[i].Connected
		}
		if out[i].Paired != out[j].Paired {
			return out[i].Paired
		}
		return out[i].Name < out[j].Name
	})
	return out
}
