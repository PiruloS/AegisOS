package hardware

import (
	"fmt"
	"strings"
	"time"
)

// ForgetBT removes a device (unpairs and drops it from the list) with `bluetoothctl remove`.
// Errors: invalid_mac, not_available (no bluetoothctl), not_found (the controller does not know the MAC).
func (m *Service) ForgetBT(mac string) (BTStatus, error) {
	mac = strings.ToUpper(strings.TrimSpace(mac))
	if !macPattern.MatchString(mac) {
		return m.BTInfo(), fmt.Errorf("invalid_mac")
	}
	btctl, err := m.Runner.LookPath("bluetoothctl")
	if err != nil {
		return m.BTInfo(), ErrNotAvailable
	}
	out, err := m.Runner.Run(6*time.Second, btctl, "remove", mac)
	if low := strings.ToLower(out); strings.Contains(low, "not available") || strings.Contains(low, "does not exist") {
		return m.BTInfo(), fmt.Errorf("not_found")
	}
	if err != nil {
		return m.BTInfo(), err
	}
	return m.BTInfo(), nil
}
