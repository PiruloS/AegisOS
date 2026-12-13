package hardware

import (
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aegis/internal/state"
)

type simRunner struct {
	bins  map[string]string
	files map[string]string
	globs map[string][]string
	calls []string
	out   map[string]string
	errs  map[string]error
}

func (s *simRunner) LookPath(name string) (string, error) {
	if p, ok := s.bins[name]; ok {
		return p, nil
	}
	return "", fmt.Errorf("missing %s", name)
}

func (s *simRunner) Run(timeout time.Duration, name string, args ...string) (string, error) {
	key := filepath.Base(name) + " " + strings.Join(args, " ")
	s.calls = append(s.calls, key)
	if o, ok := s.out[key]; ok {
		return o, s.errs[key]
	}
	return "", s.errs[key]
}

func (s *simRunner) RunStdin(timeout time.Duration, stdin, name string, args ...string) (string, error) {
	return s.Run(timeout, name, args...)
}

func (s *simRunner) ReadFile(path string) (string, error) {
	if v, ok := s.files[path]; ok {
		return v, nil
	}
	return "", fmt.Errorf("enoent: %s", path)
}

func (s *simRunner) WriteFile(path string, data []byte, perm fs.FileMode) error {
	if s.files == nil {
		s.files = map[string]string{}
	}
	s.files[path] = string(data)
	return nil
}

func (s *simRunner) Glob(pattern string) ([]string, error) {
	return s.globs[pattern], nil
}

func TestWiFiScanConnectAndParsers(t *testing.T) {
	tmp := t.TempDir()
	r := &simRunner{
		bins:  map[string]string{"wpa_cli": "/usr/local/sbin/wpa_cli", "udhcpc": "/sbin/udhcpc"},
		globs: map[string][]string{"/sys/class/net/*/wireless": {"/sys/class/net/wlan0/wireless"}},
		out: map[string]string{
			"wpa_cli -i wlan0 ping":   "PONG\n",
			"wpa_cli -i wlan0 status": "wpa_state=COMPLETED\nssid=Casa5G\nip_address=192.168.1.44\n",
			"wpa_cli -i wlan0 scan":   "OK\n",
			"wpa_cli -i wlan0 scan_results": "bssid / frequency / signal level / flags / ssid\n" +
				"aa:bb:cc:dd:ee:01\t5180\t-48\t[WPA2-PSK-CCMP][ESS]\tCasa5G\n" +
				"aa:bb:cc:dd:ee:02\t2412\t-70\t[WPA2-PSK-CCMP][ESS]\tCasa5G\n" +
				"11:22:33:44:55:66\t2437\t-82\t[ESS]\tInvitados\n",
			"wpa_cli -i wlan0 add_network": "3\n",
		},
	}
	svc := &Service{Runner: r, StateDir: tmp}
	ws, err := svc.ScanWiFi()
	if err != nil {
		t.Fatalf("ScanWiFi failed: %v", err)
	}
	if !ws.Available || ws.Iface != "wlan0" || !ws.Connected || ws.IPAddress != "192.168.1.44" {
		t.Fatalf("unexpected wifi status: %+v", ws)
	}
	if len(ws.Networks) != 2 || ws.Networks[0].SSID != "Casa5G" || ws.Networks[0].SignalDBM != -48 || ws.Networks[1].Security != "OPEN" {
		t.Fatalf("unexpected deduplicated networks: %+v", ws.Networks)
	}

	if _, err := svc.ConnectWiFi("MiRed", "clave1234"); err != nil {
		t.Fatalf("ConnectWiFi failed: %v", err)
	}
	joined := strings.Join(r.calls, "\n")
	for _, expect := range []string{`wpa_cli -i wlan0 set_network 3 ssid "MiRed"`, `wpa_cli -i wlan0 set_network 3 psk "clave1234"`, `wpa_cli -i wlan0 select_network 3`, `wpa_cli -i wlan0 save_config`, `udhcpc -i wlan0 -n -q`} {
		if !strings.Contains(joined, expect) {
			t.Fatalf("expected call %q in:\n%s", expect, joined)
		}
	}
}

func TestBluetoothAndPipeWireAudioHDMIAndHTTP(t *testing.T) {
	tmp := t.TempDir()
	stPath := filepath.Join(tmp, "state.json")
	r := &simRunner{
		bins: map[string]string{
			"bluetoothctl": "/usr/local/bin/bluetoothctl",
			"pactl":        "/usr/local/bin/pactl",
			"vainfo":       "/usr/local/bin/vainfo",
		},
		globs: map[string][]string{
			"/sys/class/bluetooth/hci*":          {"/sys/class/bluetooth/hci0"},
			"/dev/dri/card*":                     {"/dev/dri/card0"},
			"/sys/class/drm/card*/device/uevent": {"/sys/class/drm/card0/device/uevent"},
		},
		files: map[string]string{
			"/proc/cpuinfo":                      "model name\t: Intel(R) Celeron(R) J4105 CPU @ 1.50GHz\n",
			"/sys/class/drm/card0/device/uevent": "DRIVER=i915\nPCI_CLASS=30000\n",
		},
		out: map[string]string{
			"vainfo --display drm":                   "vainfo: Driver version: Intel iHD driver for Intel(R) Gen Graphics - 21.2.3\n      VAProfileH264Main : VAEntrypointVLD\n      VAProfileHEVCMain : VAEntrypointVLD\n",
			"bluetoothctl show":                      "Controller AA:11:22:33:44:55\n\tName: AegisTV\n\tPowered: yes\n",
			"bluetoothctl devices":                   "Device F4:93:9F:11:22:33 Xbox Wireless Controller\nDevice C8:2B:96:44:55:66 Bocina BT\n",
			"bluetoothctl devices Paired":            "Device F4:93:9F:11:22:33 Xbox Wireless Controller\n",
			"bluetoothctl devices Connected":         "Device F4:93:9F:11:22:33 Xbox Wireless Controller\n",
			"bluetoothctl connect C8:2B:96:44:55:66": "Connection successful\n",
			"pactl info":                             "Server Name: PulseAudio (on PipeWire 1.0.1)\nDefault Sink: alsa_output.pci-0000_00_0e.0.hdmi-stereo\n",
			"pactl list sinks": "Sink #42\n\tName: alsa_output.pci-0000_00_0e.0.analog-stereo\n\tDescription: Built-in Audio Analog Stereo\n\tVolume: front-left: 52428 / 80%\n" +
				"Sink #43\n\tName: alsa_output.pci-0000_00_0e.0.hdmi-stereo\n\tDescription: Gemini Lake HDMI/DP Audio\n\tVolume: front-left: 52428 / 80%\n",
			"pactl get-sink-volume @DEFAULT_SINK@": "Volume: front-left: 52428 /  80% / -5.81 dB\n",
			"pactl list short sink-inputs":         "91\t42\t55\tmpv\tfloat32le\n",
		},
	}
	svc := &Service{Runner: r, StateDir: tmp}
	snap := svc.Snapshot(stPath)
	if snap.GPUDriver != "i915" || !snap.HasDRM || !strings.Contains(snap.VAAPI, "iHD") || !strings.Contains(snap.VAAPI, "H264/HEVC") {
		t.Fatalf("unexpected GPU/VAAPI snapshot: %+v", snap)
	}
	if !snap.BT.Available || !snap.BT.Powered || len(snap.BT.Devices) != 2 || !snap.BT.Devices[0].Connected {
		t.Fatalf("unexpected BT snapshot: %+v", snap)
	}
	if snap.Audio.Backend != "pipewire" || snap.Audio.VolumePct != 80 || len(snap.Audio.Sinks) != 2 || snap.Audio.ActiveID != "alsa_output.pci-0000_00_0e.0.hdmi-stereo" {
		t.Fatalf("unexpected audio snapshot: %+v", snap)
	}

	if _, err := svc.SelectAudioSink("alsa_output.pci-0000_00_0e.0.analog-stereo", stPath); err != nil {
		t.Fatalf("SelectAudioSink failed: %v", err)
	}
	if st := state.Load(stPath); st.AudioDevice != "alsa_output.pci-0000_00_0e.0.analog-stereo" {
		t.Fatalf("expected persisted audio_device, got %q", st.AudioDevice)
	}

	mux := http.NewServeMux()
	svc.RegisterRoutes(mux, stPath)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/hw", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Aegis OS Hardware") {
		t.Fatalf("GET /hw failed: %d", rec.Code)
	}
}

func TestALSAAplayFallback(t *testing.T) {
	tmp := t.TempDir()
	stPath := filepath.Join(tmp, "aegis", "state.json")
	r := &simRunner{
		bins: map[string]string{"aplay": "/usr/local/bin/aplay"},
		out: map[string]string{
			"aplay -l": "**** List of PLAYBACK Hardware Devices ****\n" +
				"card 0: Intel [HDA Intel PCH], device 0: ALC269VC Analog [ALC269VC Analog]\n" +
				"card 0: Intel [HDA Intel PCH], device 3: HDMI 0 [HDMI 0]\n",
		},
	}
	svc := &Service{Runner: r, StateDir: tmp}
	au := svc.AudioInfo(stPath)
	if au.Backend != "alsa" || len(au.Sinks) != 2 || au.Sinks[1].Kind != "hdmi" {
		t.Fatalf("unexpected ALSA sinks: %+v", au)
	}
	if _, err := svc.SelectAudioSink("alsa:hw:0,3", stPath); err != nil {
		t.Fatalf("SelectAudioSink ALSA failed: %v", err)
	}
	if asound := r.files[filepath.Join(tmp, ".asoundrc")]; !strings.Contains(asound, `"hw:0,3"`) {
		t.Fatalf("expected .asoundrc hw:0,3, got %q", asound)
	}
}

func TestAutoDetectPCIAndUSB(t *testing.T) {
	tmp := t.TempDir()
	r := &simRunner{
		bins: map[string]string{
			"modprobe": "/sbin/modprobe",
			"tce-load": "/usr/bin/tce-load",
		},
		globs: map[string][]string{
			"/sys/bus/pci/devices/*/vendor":   {"/sys/bus/pci/devices/0000:00:02.0/vendor"},
			"/sys/bus/usb/devices/*/idVendor": {"/sys/bus/usb/devices/1-1/idVendor"},
		},
		files: map[string]string{
			"/sys/bus/pci/devices/0000:00:02.0/vendor": "0x8086\n",
			"/sys/bus/pci/devices/0000:00:02.0/class":  "0x030000\n",
			"/sys/bus/usb/devices/1-1/idVendor":        "0bda\n",
			"/usr/local/tce.installed/wifi":            "",
		},
	}
	svc := &Service{Runner: r, StateDir: tmp}
	rep := svc.AutoDetectAndInstall()
	if rep.PCIDevices != 1 || rep.USBDevices != 1 {
		t.Fatalf("unexpected device counts: %+v", rep)
	}
	if len(rep.LoadedModules) == 0 || rep.LoadedModules[0] != "i915" {
		t.Fatalf("expected i915 probed, got %+v", rep.LoadedModules)
	}
	joined := strings.Join(r.calls, "\n")
	if !strings.Contains(joined, "tce-load -i firmware-i915") || !strings.Contains(joined, "tce-load -i firmware-rtl_bt") {
		t.Fatalf("expected driver TCZ installs, calls:\n%s", joined)
	}
}
