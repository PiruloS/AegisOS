package hardware

import (
	"errors"
	"strings"
	"testing"
)

const listNets = "network id / ssid / bssid / flags\n0\tCasa5G\tany\t[CURRENT]\n1\tOficina\tany\t\n2\tCasa5G\tany\t[DISABLED]\n3\t\tany\t\n"

func wifiRunner(out map[string]string) *simRunner {
	return &simRunner{
		bins:  map[string]string{"wpa_cli": "/sbin/wpa_cli"},
		globs: map[string][]string{"/sys/class/net/*/wireless": {"/sys/class/net/wlan0/wireless"}},
		out:   out,
	}
}

func TestParseWPAListNetworks(t *testing.T) {
	got := ParseWPAListNetworks(listNets)
	if len(got) != 3 || !got[0].Current || got[0].SSID != "Casa5G" || got[1].Current || got[2].ID != 2 {
		t.Fatalf("unexpected: %+v", got)
	}
	if n := ParseWPAListNetworks("network id / ssid / bssid / flags\n"); n == nil || len(n) != 0 {
		t.Fatalf("no networks must give an empty list, got %#v", n)
	}
	odd := ParseWPAListNetworks("0\tWi-Fi \\xc3\\xb1 \"x\"\tany\t\n")
	if len(odd) != 1 || odd[0].SSID != `Wi-Fi \xc3\xb1 "x"` {
		t.Fatalf("odd name: %+v", odd)
	}
	conf := "network={\n\tssid=\"Casa\"\n\tpsk=\"secreto\"\n}\nnetwork={\n\tssid=\"Otra\"\n}\n"
	if c := ParseWPAConfNetworks(conf); len(c) != 2 || c[1].SSID != "Otra" || c[1].ID != 1 {
		t.Fatalf("conf: %+v", c)
	}
}

func TestForgetWiFi(t *testing.T) {
	r := wifiRunner(map[string]string{"wpa_cli -i wlan0 list_networks": listNets})
	svc := &Service{Runner: r, StateDir: t.TempDir()}
	for _, bad := range []string{"", "  ", "a\nb", "a\x00b"} {
		if _, err := svc.ForgetWiFi(bad); err == nil || err.Error() != "invalid_ssid" {
			t.Fatalf("%q must be invalid_ssid, got %v", bad, err)
		}
	}
	if _, err := svc.ForgetWiFi("Nada"); err == nil || err.Error() != "not_saved" {
		t.Fatalf("unknown name: %v", err)
	}
	if _, err := svc.ForgetWiFi("Casa5G"); err != nil {
		t.Fatal(err)
	}
	calls := strings.Join(r.calls, "|")
	// the fake list never changes, so the loop stops at its guard; what matters is the right commands
	if !strings.Contains(calls, "remove_network 0") || !strings.Contains(calls, "save_config") || !strings.Contains(calls, "disconnect") {
		t.Fatalf("commands: %s", calls)
	}
	// without wpa_cli the answer is not_available
	r2 := wifiRunner(nil)
	delete(r2.bins, "wpa_cli")
	if _, err := (&Service{Runner: r2, StateDir: t.TempDir()}).ForgetWiFi("Casa5G"); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("want not_available, got %v", err)
	}
}

func TestConnectHiddenSetsScanSSID(t *testing.T) {
	mk := func() *simRunner {
		r := wifiRunner(map[string]string{"wpa_cli -i wlan0 ping": "PONG\n", "wpa_cli -i wlan0 add_network": "5\n"})
		return r
	}
	r := mk()
	if _, err := (&Service{Runner: r, StateDir: t.TempDir()}).ConnectWiFiOpt("Oculta", "clave1234", true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(r.calls, "|"), "set_network 5 scan_ssid 1") {
		t.Fatalf("hidden must set scan_ssid: %v", r.calls)
	}
	r = mk()
	if _, err := (&Service{Runner: r, StateDir: t.TempDir()}).ConnectWiFi("Normal", "clave1234"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(r.calls, "|"), "scan_ssid") {
		t.Fatalf("a visible network must not set scan_ssid: %v", r.calls)
	}
}

func TestForgetBT(t *testing.T) {
	r := &simRunner{bins: map[string]string{"bluetoothctl": "/usr/bin/bluetoothctl"}, out: map[string]string{
		"bluetoothctl remove AA:BB:CC:DD:EE:FF": "[DEL] Device AA:BB:CC:DD:EE:FF Mando\nDevice has been removed\n",
		"bluetoothctl remove 11:22:33:44:55:66": "Device 11:22:33:44:55:66 not available\n",
	}}
	svc := &Service{Runner: r, StateDir: t.TempDir()}
	for _, bad := range []string{"", "AA:BB", "AA:BB:CC:DD:EE:FF; rm", "GG:BB:CC:DD:EE:FF"} {
		if _, err := svc.ForgetBT(bad); err == nil || err.Error() != "invalid_mac" {
			t.Fatalf("%q must be invalid_mac, got %v", bad, err)
		}
	}
	if _, err := svc.ForgetBT("aa:bb:cc:dd:ee:ff"); err != nil {
		t.Fatalf("lower case MAC must work: %v", err)
	}
	if _, err := svc.ForgetBT("11:22:33:44:55:66"); err == nil || err.Error() != "not_found" {
		t.Fatalf("unknown device: %v", err)
	}
	delete(r.bins, "bluetoothctl")
	if _, err := svc.ForgetBT("AA:BB:CC:DD:EE:FF"); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("want not_available, got %v", err)
	}
}

func TestParseNetPieces(t *testing.T) {
	route := "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\n" +
		"wlan0\t00000000\t0100A8C0\t0003\t0\t0\t0\t00000000\n" +
		"wlan0\t0000A8C0\t00000000\t0001\t0\t0\t0\t00FFFFFF\n"
	if i, g := ParseProcRoute(route); i != "wlan0" || g != "192.168.0.1" {
		t.Fatalf("route: %s %s", i, g)
	}
	if i, g := ParseProcRoute("Iface\tDestination\n"); i != "" || g != "" {
		t.Fatal("no default route")
	}
	if d := ParseResolvConf("# x\nnameserver 8.8.8.8\nnameserver ::1\nsearch lan\nnameserver bad\n"); len(d) != 2 || d[0] != "8.8.8.8" {
		t.Fatalf("dns: %v", d)
	}
	if ip, m := ParseIPAddr("3: wlan0    inet 192.168.0.44/24 brd 192.168.0.255 scope global wlan0"); ip != "192.168.0.44" || m != "255.255.255.0" {
		t.Fatalf("ip: %s %s", ip, m)
	}
	if ip, m := ParseIPAddr("wlan0 Link encap:Ethernet\n inet addr:10.0.0.7  Bcast:10.0.0.255  Mask:255.255.254.0"); ip != "10.0.0.7" || m != "255.255.254.0" {
		t.Fatalf("ifconfig: %s %s", ip, m)
	}
}

func netRunner(pingGW, pingNet, dns bool) *simRunner {
	r := &simRunner{
		bins:  map[string]string{"ping": "/bin/ping", "nslookup": "/bin/nslookup", "ip": "/bin/ip"},
		globs: map[string][]string{"/sys/class/net/wlan0/wireless": {"x"}},
		files: map[string]string{
			"/proc/net/route":              "Iface\tDestination\tGateway\tFlags\nwlan0\t00000000\t0100A8C0\t0003\n",
			"/sys/class/net/wlan0/address": "aa:bb:cc:dd:ee:01\n",
			"/etc/resolv.conf":             "nameserver 192.168.0.1\n",
		},
		out:  map[string]string{"ip -4 -o addr show dev wlan0": "3: wlan0 inet 192.168.0.44/24 scope global\n"},
		errs: map[string]error{},
	}
	bad := errors.New("exit 1")
	if !pingGW {
		r.errs["ping -c 1 -W 2 192.168.0.1"] = bad
	}
	if !pingNet {
		r.errs["ping -c 1 -W 2 1.1.1.1"] = bad
	}
	if dns {
		r.out["nslookup example.com 192.168.0.1"] = "Server: 192.168.0.1\n\nName: example.com\nAddress 1: 93.184.216.34\n"
	} else {
		r.out["nslookup example.com 192.168.0.1"] = "nslookup: can't resolve 'example.com'\n"
		r.errs["nslookup example.com 192.168.0.1"] = bad
	}
	return r
}

func TestNetInfoAndTestVerdicts(t *testing.T) {
	svc := &Service{Runner: netRunner(true, true, true), StateDir: t.TempDir()}
	n := svc.NetInfo()
	if n.Iface != "wlan0" || n.IP != "192.168.0.44" || n.Mask != "255.255.255.0" || n.Gateway != "192.168.0.1" ||
		n.MAC != "AA:BB:CC:DD:EE:01" || n.Kind != "wifi" || len(n.DNS) != 1 {
		t.Fatalf("info: %+v", n)
	}
	cases := []struct {
		gw, net, dns bool
		want         string
	}{
		{true, true, true, "ok"},
		{true, true, false, "no_dns"},
		{true, false, true, "no_internet"},
		{false, false, false, "no_gateway"},
		{false, true, true, "ok"}, // a router that does not answer ping but works
	}
	for _, c := range cases {
		res, err := (&Service{Runner: netRunner(c.gw, c.net, c.dns), StateDir: t.TempDir()}).NetTest()
		if err != nil || res.Verdict != c.want || len(res.Steps) != 3 || res.Steps[0].Name != "gateway" || res.Steps[2].Name != "internet" {
			t.Fatalf("%+v: %+v %v", c, res, err)
		}
		if res.Steps[0].OK != c.gw || res.Steps[1].OK != c.dns || res.Steps[2].OK != c.net {
			t.Fatalf("%+v: steps %+v", c, res.Steps)
		}
	}
	// no route and no address: no_link
	r := netRunner(true, true, true)
	delete(r.files, "/proc/net/route")
	r.out = map[string]string{}
	if res, _ := (&Service{Runner: r, StateDir: t.TempDir()}).NetTest(); res.Verdict != "no_link" {
		t.Fatalf("want no_link, got %s", res.Verdict)
	}
	r2 := netRunner(true, true, true)
	delete(r2.bins, "ping")
	if _, err := (&Service{Runner: r2, StateDir: t.TempDir()}).NetTest(); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("want not_available, got %v", err)
	}
}

func TestMuteWithPactlAndAmixer(t *testing.T) {
	sinks := "Sink #1\n\tName: alsa_output.hdmi\n\tDescription: HDMI Audio\n\tMute: yes\n\tVolume: front-left: 65536 / 100%\n"
	r := &simRunner{bins: map[string]string{"pactl": "/usr/bin/pactl"}, out: map[string]string{
		"pactl info":       "Server Name: PulseAudio (on PipeWire)\nDefault Sink: alsa_output.hdmi\n",
		"pactl list sinks": sinks,
	}}
	svc := &Service{Runner: r, StateDir: t.TempDir()}
	st, err := svc.SetMute(true, "")
	if err != nil || !st.Muted {
		t.Fatalf("pactl mute: %+v %v", st, err)
	}
	if !strings.Contains(strings.Join(r.calls, "|"), "pactl set-sink-mute alsa_output.hdmi 1") {
		t.Fatalf("calls: %v", r.calls)
	}
	r2 := &simRunner{bins: map[string]string{"amixer": "/usr/bin/amixer"}}
	st, err = (&Service{Runner: r2, StateDir: t.TempDir()}).SetMute(true, "")
	if err != nil || !st.Muted || !strings.Contains(strings.Join(r2.calls, "|"), "amixer sset Master mute") {
		t.Fatalf("amixer: %+v %v %v", st, err, r2.calls)
	}
	if _, err := (&Service{Runner: &simRunner{}, StateDir: t.TempDir()}).SetMute(true, ""); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("want not_available, got %v", err)
	}
}

func TestTestSoundAndBeepWAV(t *testing.T) {
	w := BeepWAV()
	if string(w[:4]) != "RIFF" || string(w[8:12]) != "WAVE" || len(w) < 10000 || len(w) > 40000 {
		t.Fatalf("bad wav: %d bytes", len(w))
	}
	r := &simRunner{bins: map[string]string{"aplay": "/usr/bin/aplay"}}
	if _, err := (&Service{Runner: r, StateDir: t.TempDir()}).TestSound(""); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.files[beepPath]; !ok || !strings.Contains(strings.Join(r.calls, "|"), "aplay -q "+beepPath) {
		t.Fatalf("calls: %v", r.calls)
	}
	if _, err := (&Service{Runner: &simRunner{}, StateDir: t.TempDir()}).TestSound(""); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("want not_available, got %v", err)
	}
}
