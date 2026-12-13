package apps

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Brave Rewards, Wallet, VPN, Leo and News stay off, in the policy the apps use and in the one the image ships (cpio.py).
func TestBravePolicyTurnsOffNewsAndFriends(t *testing.T) {
	var p map[string]any
	if err := json.Unmarshal([]byte(BraveExtensionsPolicy), &p); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]bool{"BraveRewardsDisabled": true, "BraveWalletDisabled": true, "BraveVPNDisabled": true, "BraveNewsDisabled": true, "BraveAIChatEnabled": false} {
		if got, ok := p[k].(bool); !ok || got != want {
			t.Errorf("%s = %v, quiero %v", k, p[k], want)
		}
	}
	b, err := os.ReadFile("../../build/aegis_build/cpio.py")
	if err != nil {
		t.Skip("sin cpio.py:", err)
	}
	for _, k := range []string{`"BraveNewsDisabled": true`, `"BraveRewardsDisabled": true`, `"BraveVPNDisabled": true`, `"BraveAIChatEnabled": false`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("cpio.py no tiene %s", k)
		}
	}
}
