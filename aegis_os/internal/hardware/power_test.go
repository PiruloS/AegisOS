package hardware

import (
	"errors"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// fakeBox is a machine made of a map of files, a list of known tools and a log of the commands run.
type fakeBox struct {
	files   map[string]string
	tools   map[string]string // tool -> output of "<tool> <iface>"
	ran     []string
	written map[string]string
	failRun bool
}

func (f *fakeBox) LookPath(n string) (string, error) {
	if _, ok := f.tools[n]; ok {
		return "/bin/" + n, nil
	}
	return "", errors.New("not found")
}
func (f *fakeBox) Run(_ time.Duration, name string, args ...string) (string, error) {
	f.ran = append(f.ran, name+" "+strings.Join(args, " "))
	if f.failRun {
		return "", errors.New("boom")
	}
	return f.tools[name], nil
}
func (f *fakeBox) RunStdin(_ time.Duration, stdin, name string, args ...string) (string, error) {
	f.ran = append(f.ran, name+" "+strings.Join(args, " ")+" <"+stdin)
	return "", nil
}
func (f *fakeBox) ReadFile(p string) (string, error) {
	if v, ok := f.files[filepath.ToSlash(p)]; ok {
		return v, nil
	}
	return "", errors.New("no file")
}
func (f *fakeBox) WriteFile(p string, d []byte, _ fs.FileMode) error {
	if f.written == nil {
		f.written = map[string]string{}
	}
	f.written[filepath.ToSlash(p)] = string(d)
	return nil
}
func (f *fakeBox) Glob(pattern string) ([]string, error) {
	pattern = filepath.ToSlash(pattern)
	var out []string
	seen := map[string]bool{}
	for p := range f.files {
		// the file itself and every folder above it exist
		for q := p; q != "/" && q != "." && !seen[q]; q = filepath.ToSlash(filepath.Dir(q)) {
			seen[q] = true
			if ok, _ := filepath.Match(pattern, q); ok {
				out = append(out, q)
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

const ethtoolG = "Settings for enp3s0:\n\tSupports Wake-on: pumbg\n\tWake-on: d\n"
const ethtoolNone = "Settings for enp3s0:\n\tSupports Wake-on: d\n\tWake-on: d\n"

func wiredBox(ethtoolOut string) *fakeBox {
	return &fakeBox{
		files: map[string]string{
			"/sys/class/net/lo/address":                                        "00:00:00:00:00:00",
			"/sys/class/net/enp3s0/device":                                     "x",
			"/sys/class/net/enp3s0/type":                                       "1\n",
			"/sys/class/net/enp3s0/address":                                    "AA:BB:CC:DD:EE:FF\n",
			"/sys/class/net/wlan0/device":                                      "x",
			"/sys/class/net/wlan0/wireless":                                    "x",
			"/sys/class/net/wlan0/type":                                        "1",
			"/sys/class/net/wlan0/address":                                     "11:22:33:44:55:66",
			"/sys/class/net/docker0/type":                                      "1",
			"/sys/class/net/docker0/address":                                   "02:42:00:00:00:01",
			"/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor":            "ondemand",
			"/sys/devices/system/cpu/cpu1/cpufreq/scaling_governor":            "ondemand",
			"/sys/devices/system/cpu/cpu0/cpufreq/scaling_available_governors": "performance ondemand powersave",
		},
		tools: map[string]string{"ethtool": ethtoolOut},
	}
}

func TestWOLInterfaceFindsWiredCardOnly(t *testing.T) {
	p := &Power{R: wiredBox(ethtoolG), IsRoot: true}
	n, mac := p.WOLInterface()
	if n != "enp3s0" || mac != "aa:bb:cc:dd:ee:ff" {
		t.Fatalf("got %q %q", n, mac)
	}
	if n, mac := (&Power{R: wiredBox(ethtoolNone)}).WOLInterface(); n != "" || mac != "" {
		t.Fatalf("no 'g' support must give nothing: %q %q", n, mac)
	}
	noTool := wiredBox(ethtoolG)
	delete(noTool.tools, "ethtool")
	if n, _ := (&Power{R: noTool}).WOLInterface(); n != "" {
		t.Fatal("no ethtool, no WOL")
	}
	// Only Wi-Fi: nothing.
	wifi := wiredBox(ethtoolG)
	delete(wifi.files, "/sys/class/net/enp3s0/device")
	if n, _ := (&Power{R: wifi}).WOLInterface(); n != "" {
		t.Fatalf("Wi-Fi and virtual cards must be skipped: %q", n)
	}
}

func TestSetWOLCommandAndSudo(t *testing.T) {
	box := wiredBox(ethtoolG)
	root := &Power{R: box, IsRoot: true}
	if err := root.SetWOL("enp3s0", true); err != nil || box.ran[len(box.ran)-1] != "ethtool -s enp3s0 wol g" {
		t.Fatalf("%v %v", err, box.ran)
	}
	_ = root.SetWOL("enp3s0", false)
	if box.ran[len(box.ran)-1] != "ethtool -s enp3s0 wol d" {
		t.Fatal(box.ran)
	}
	user := &Power{R: box}
	_ = user.SetWOL("enp3s0", true)
	if box.ran[len(box.ran)-1] != "sudo -n ethtool -s enp3s0 wol g" {
		t.Fatal(box.ran)
	}
	for _, bad := range []string{"", "eth0; reboot", "a b", "../x", strings.Repeat("a", 16)} {
		if err := root.SetWOL(bad, true); err == nil {
			t.Fatalf("interface %q must be refused", bad)
		}
	}
	box.failRun = true
	if err := root.SetWOL("enp3s0", true); err == nil {
		t.Fatal("a failing ethtool must be an error")
	}
	// ApplyWOL with no card does nothing.
	if n, err := (&Power{R: &fakeBox{files: map[string]string{}, tools: map[string]string{}}}).ApplyWOL(true); n != "" || err != nil {
		t.Fatal(n, err)
	}
}

func TestProfileSetsGovernors(t *testing.T) {
	box := wiredBox(ethtoolG)
	p := &Power{R: box, IsRoot: true}
	gov, err := p.SetProfile("performance")
	if err != nil || gov != "performance" || len(box.written) != 2 {
		t.Fatalf("%q %v %v", gov, err, box.written)
	}
	if gov, _ := p.SetProfile("balanced"); gov != "ondemand" {
		t.Fatalf("balanced falls back to ondemand, got %q", gov)
	}
	if _, err := p.SetProfile("turbo"); err == nil {
		t.Fatal("unknown profile")
	}
	if g, err := p.SetProfile(""); g != "" || err != nil {
		t.Fatal("empty profile does nothing")
	}
	// No cpufreq (a VM): refused, nothing written.
	vm := &fakeBox{files: map[string]string{}, tools: map[string]string{}}
	if _, err := (&Power{R: vm}).SetProfile("saver"); err == nil || len(vm.written) != 0 {
		t.Fatalf("VM: %v", err)
	}
}

func TestCaps(t *testing.T) {
	c := (&Power{R: wiredBox(ethtoolG), IsRoot: true}).Caps()
	if !c.Governor || !c.WOL || !c.IsRoot || c.Suspend || c.CEC || c.RtcWake {
		t.Fatalf("%+v", c)
	}
	vm := (&Power{R: &fakeBox{files: map[string]string{}, tools: map[string]string{}}}).Caps()
	if vm.Governor || vm.WOL || vm.CEC || vm.Suspend || vm.IsRoot {
		t.Fatalf("a VM with nothing must say no to all: %+v", vm)
	}
}
