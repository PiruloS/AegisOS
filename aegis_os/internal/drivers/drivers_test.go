package drivers

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func put(t *testing.T, p, v string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(v+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// pci makes one fake PCI device. It returns false when the driver symlink could not be made (Windows without rights).
func pci(t *testing.T, sys, addr, class, vendor, device, driver string) bool {
	d := filepath.Join(sys, "bus/pci/devices", addr)
	put(t, filepath.Join(d, "class"), class)
	put(t, filepath.Join(d, "vendor"), vendor)
	put(t, filepath.Join(d, "device"), device)
	if driver != "" {
		drv := filepath.Join(sys, "bus/pci/drivers", driver)
		_ = os.MkdirAll(drv, 0o755)
		if err := os.Symlink(drv, filepath.Join(d, "driver")); err != nil {
			return false
		}
	}
	return true
}

func usbIf(t *testing.T, sys, dev, vendor, product, cls, sub, proto string) {
	root := filepath.Join(sys, "bus/usb/devices")
	i := filepath.Join(root, dev+"_1.0") // real names are dev:1.0; ":" is not allowed on Windows
	put(t, filepath.Join(i, "idVendor"), vendor)
	put(t, filepath.Join(i, "idProduct"), product)
	put(t, filepath.Join(i, "bInterfaceClass"), cls)
	put(t, filepath.Join(i, "bInterfaceSubClass"), sub)
	put(t, filepath.Join(i, "bInterfaceProtocol"), proto)
}

func cand(c []Candidate, id string) *Candidate {
	for i := range c {
		if c[i].ID == id {
			return &c[i]
		}
	}
	return nil
}

func TestScanIntelWifiBluetooth(t *testing.T) {
	sys, tce := t.TempDir(), t.TempDir()
	pci(t, sys, "0000_00_02.0", "0x030000", "0x8086", "0x3e92", "i915")
	pci(t, sys, "0000_00_14.3", "0x028000", "0x8086", "0x9df0", "") // Wi-Fi without driver
	usbIf(t, sys, "1-5", "8087", "0aaa", "e0", "01", "01")
	put(t, filepath.Join(tce, "wireless-6.6.8-tinycore64"), "")
	s := DoScan(Env{Sys: sys, TCEInstalled: tce, Kernel: KernelTag, Dmesg: func() string {
		return "[ 3.1] iwlwifi 0000:00:14.3: Direct firmware load for iwlwifi-9000-pu-b0-jf-b0-46.ucode failed with error -2\n" +
			"[ 3.2] i915 0000:00:02.0: Direct firmware load for i915/kbl_dmc_ver1_04.bin failed with error -2\n"
	}})
	if len(s.Devices) != 3 {
		t.Fatalf("devices: %+v", s.Devices)
	}
	if c := cand(s.Candidates, "wifi-intel"); c == nil || !c.Recommended || c.Installed {
		t.Fatalf("wifi-intel: %+v", c)
	}
	if c := cand(s.Candidates, "gpu-intel"); c == nil || !c.Recommended || !strings.Contains(c.Reason, "kbl_dmc") {
		t.Fatalf("gpu-intel: %+v", c)
	}
	if c := cand(s.Candidates, "bt-intel"); c == nil || !c.Present {
		t.Fatalf("bt-intel: %+v", c)
	}
	if cand(s.Candidates, "gpu-amd") != nil || cand(s.Candidates, "gpu-nvidia-nouveau") != nil {
		t.Fatalf("hardware that is not here must not be offered: %+v", s.Candidates)
	}
	// 9000-series firmware is in its own extension, offered on its own because no hardware row covers it.
	if c := cand(s.Candidates, "fw-firmware-iwl9000"); c == nil || !c.Recommended {
		t.Fatalf("fw-iwl9000: %+v", s.Candidates)
	}
}

func TestScanAMDNvidiaAndUSBWifi(t *testing.T) {
	sys := t.TempDir()
	pci(t, sys, "0000_01_00.0", "0x030200", "0x10de", "0x1c82", "")
	linked := pci(t, sys, "0000_00_01.0", "0x030000", "0x1002", "0x15d8", "amdgpu")
	usbIf(t, sys, "1-2", "0bda", "8179", "ff", "ff", "ff") // Realtek stick, no driver
	usbIf(t, sys, "1-3", "0bda", "0129", "08", "06", "50") // card reader: ignored
	s := DoScan(Env{Sys: sys, TCEInstalled: t.TempDir(), Kernel: KernelTag})
	if c := cand(s.Candidates, "gpu-nvidia-nouveau"); c == nil || !c.Recommended || len(c.Packages) != 3 || c.Packages[0] != "nouveau-6.6.8-tinycore64" {
		t.Fatalf("nouveau: %+v", c)
	}
	if c := cand(s.Candidates, "gpu-amd"); c == nil || (linked && c.Recommended) {
		t.Fatalf("amd with driver bound is present but not recommended: %+v", c)
	}
	if c := cand(s.Candidates, "wifi-realtek"); c == nil || !c.Recommended {
		t.Fatalf("realtek usb: %+v", s.Candidates)
	}
	if len(s.Devices) != 3 {
		t.Fatalf("devices: %+v", s.Devices)
	}
}

func TestParseDmesg(t *testing.T) {
	m := ParseDmesg("amdgpu 0000:01:00.0: firmware: failed to load amdgpu/raven_ta.bin (-2)\n" +
		"amdgpu: Direct firmware load for amdgpu/raven_ta.bin failed with error -2\n" +
		"rtw_8821ce: Direct firmware load for rtw88/rtw8821c_fw.bin failed with error -2\n" +
		"x: Direct firmware load for ../../etc/passwd failed\nlinea normal\n")
	if len(m) != 2 || m[0].Package != "firmware-amdgpu" || m[1].Package != "firmware-rtlwifi" {
		t.Fatalf("%+v", m)
	}
}

// ---- fake Tiny Core repo ----

type fakeRepo struct {
	files  map[string][]byte
	cut    map[string]*int32 // name -> number of first GETs to cut in half
	gets   int32
	ranges int32
}

func sum(b []byte) string { h := md5.Sum(b); return hex.EncodeToString(h[:]) }

func (f *fakeRepo) add(name string, data []byte, deps string) {
	f.files[name+".tcz"] = data
	f.files[name+".tcz.md5.txt"] = []byte(sum(data) + "  " + name + ".tcz\n")
	if deps != "" {
		f.files[name+".tcz.dep"] = []byte(deps)
	}
}

func (f *fakeRepo) start(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		b, ok := f.files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.Method == "GET" && strings.HasSuffix(name, ".tcz") {
			atomic.AddInt32(&f.gets, 1)
			if r.Header.Get("Range") != "" {
				atomic.AddInt32(&f.ranges, 1)
			}
			if n := f.cut[name]; n != nil && atomic.AddInt32(n, -1) >= 0 {
				w.Header().Set("Content-Length", strconv.Itoa(len(b)))
				_, _ = w.Write(b[:len(b)/2])
				panic(http.ErrAbortHandler)
			}
		}
		http.ServeContent(w, r, name, time.Time{}, strings.NewReader(string(b)))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/"
}

func blob(n int, c byte) []byte { return []byte(strings.Repeat(string(c), n)) }

type rig struct {
	repo *fakeRepo
	cfg  Config
	ran  []string
	tce  string
}

func newRig(t *testing.T) *rig {
	r := &rig{repo: &fakeRepo{files: map[string][]byte{}, cut: map[string]*int32{}}, tce: t.TempDir()}
	r.repo.add("firmware-iwlwifi", blob(300000, 'a'), "")
	r.repo.add("wireless-6.6.8-tinycore64", blob(50000, 'b'), "wpa_supplicant.tcz\n")
	r.repo.add("wpa_supplicant", blob(20000, 'c'), "libnl.tcz\nfoo-KERNEL.tcz\n")
	r.repo.add("libnl", blob(10000, 'd'), "")
	r.repo.add("foo-6.6.8-tinycore64", blob(5000, 'e'), "")
	url := r.repo.start(t)
	r.cfg = Config{Repo: url, OptionalDir: filepath.Join(r.tce, "optional"), OnBootList: filepath.Join(r.tce, "onboot.lst"),
		Env:       Env{TCEInstalled: t.TempDir(), Kernel: KernelTag, Sys: t.TempDir()},
		FreeBytes: func(string) (uint64, error) { return 1 << 30, nil }, RetryWait: time.Millisecond, Retries: 3, IdleTimeout: 5 * time.Second,
		Run: func(ctx context.Context, name string, args ...string) error {
			r.ran = append(r.ran, name+" "+strings.Join(args, " "))
			return nil
		}}
	return r
}

var wifiIntel = Candidate{ID: "wifi-intel", Packages: []string{"wireless-6.6.8-tinycore64", "firmware-iwlwifi"}}

func TestInstallWithDepsAndPersist(t *testing.T) {
	r := newRig(t)
	if err := os.WriteFile(r.cfg.OnBootList, []byte("firmware-iwlwifi.tcz"), 0o644); err != nil { // no final newline
		t.Fatal(err)
	}
	var last Progress
	r.cfg.Progress = func(p Progress) { last = p }
	res, err := Install(context.Background(), r.cfg, wifiIntel)
	if err != nil {
		t.Fatal(err)
	}
	want := "libnl|foo-6.6.8-tinycore64|wpa_supplicant|wireless-6.6.8-tinycore64|firmware-iwlwifi"
	if strings.Join(res.Installed, "|") != want {
		t.Fatalf("order: %v", res.Installed)
	}
	if r.ran[0] != "tce-load -i libnl" || len(r.ran) != 5 {
		t.Fatalf("ran: %v", r.ran)
	}
	if !res.Persisted || !res.RebootNeeded || last.Step != "persist" {
		t.Fatalf("res=%+v last=%+v", res, last)
	}
	b, _ := os.ReadFile(r.cfg.OnBootList)
	if string(b) != "firmware-iwlwifi.tcz\nwireless-6.6.8-tinycore64.tcz\n" {
		t.Fatalf("onboot: %q", b)
	}
	dep, _ := os.ReadFile(filepath.Join(r.cfg.OptionalDir, "wpa_supplicant.tcz.dep"))
	if !strings.Contains(string(dep), "foo-6.6.8-tinycore64.tcz") {
		t.Fatalf("dep file: %q", dep)
	}
	// Second run: files are already good, nothing is fetched again.
	before := atomic.LoadInt32(&r.repo.gets)
	r.cfg.Env.TCEInstalled = t.TempDir()
	if _, err := Install(context.Background(), r.cfg, wifiIntel); err != nil || atomic.LoadInt32(&r.repo.gets) != before {
		t.Fatalf("second run fetched again: %v", err)
	}
}

func TestInstallLiveSystemDoesNotPersist(t *testing.T) {
	r := newRig(t)
	r.cfg.OnBootList = ""
	res, err := Install(context.Background(), r.cfg, Candidate{ID: "x", Packages: []string{"libnl"}})
	if err != nil || res.Persisted || !res.RebootNeeded {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestInstallSkipsLoaded(t *testing.T) {
	r := newRig(t)
	for _, n := range []string{"wireless-6.6.8-tinycore64", "wpa_supplicant", "libnl", "foo-6.6.8-tinycore64"} {
		put(t, filepath.Join(r.cfg.Env.TCEInstalled, n), "")
	}
	res, err := Install(context.Background(), r.cfg, wifiIntel)
	if err != nil || len(res.Installed) != 1 || res.Installed[0] != "firmware-iwlwifi" {
		t.Fatalf("%+v %v", res, err)
	}
}

func code(err error) string { c, _ := CodeOf(err); return c }

func TestInstallBadMD5(t *testing.T) {
	r := newRig(t)
	r.repo.files["firmware-iwlwifi.tcz"] = blob(300000, 'Z') // same size, other bytes
	_, err := Install(context.Background(), r.cfg, Candidate{ID: "x", Packages: []string{"firmware-iwlwifi"}})
	if code(err) != CodeBadMD5 || len(r.ran) != 0 {
		t.Fatalf("err=%v ran=%v", err, r.ran)
	}
	if _, e := os.Stat(filepath.Join(r.cfg.OptionalDir, "firmware-iwlwifi.tcz")); e == nil {
		t.Fatal("bad file kept")
	}
	if _, e := os.Stat(filepath.Join(r.cfg.OptionalDir, "firmware-iwlwifi.tcz.part")); e == nil {
		t.Fatal("bad .part kept")
	}
}

func TestInstallResumesAfterCut(t *testing.T) {
	r := newRig(t)
	n := int32(2)
	r.repo.cut["firmware-iwlwifi.tcz"] = &n
	res, err := Install(context.Background(), r.cfg, Candidate{ID: "x", Packages: []string{"firmware-iwlwifi"}})
	if err != nil || len(res.Installed) != 1 {
		t.Fatalf("%v %+v", err, res)
	}
	if atomic.LoadInt32(&r.repo.ranges) == 0 {
		t.Fatal("the retry did not use Range")
	}
}

func TestInstallCutForever(t *testing.T) {
	r := newRig(t)
	n := int32(1000)
	r.repo.cut["firmware-iwlwifi.tcz"] = &n
	r.cfg.Retries = 2
	_, err := Install(context.Background(), r.cfg, Candidate{ID: "x", Packages: []string{"firmware-iwlwifi"}})
	if code(err) != CodeNoNetwork || len(r.ran) != 0 {
		t.Fatalf("err=%v", err)
	}
}

func TestInstallNoNetwork(t *testing.T) {
	r := newRig(t)
	r.cfg.Repo = "http://127.0.0.1:1/"
	_, err := Install(context.Background(), r.cfg, wifiIntel)
	if code(err) != CodeNoNetwork {
		t.Fatalf("%v", err)
	}
}

func TestInstallNoSpace(t *testing.T) {
	r := newRig(t)
	r.cfg.FreeBytes = func(string) (uint64, error) { return 1 << 20, nil }
	_, err := Install(context.Background(), r.cfg, wifiIntel)
	if code(err) != CodeNoSpace || len(r.ran) != 0 {
		t.Fatalf("%v", err)
	}
	r.cfg.FreeBytes = func(string) (uint64, error) { return 0, errors.New("x") }
	if _, err = Install(context.Background(), r.cfg, wifiIntel); code(err) != CodeNoSpace {
		t.Fatalf("%v", err)
	}
}

func TestInstallNotAvailableAndTooBig(t *testing.T) {
	r := newRig(t)
	_, err := Install(context.Background(), r.cfg, Candidate{ID: "x", Packages: []string{"firmware-nada"}})
	if code(err) != CodeNotFound {
		t.Fatalf("%v", err)
	}
	r.cfg.MaxPkg = 1000
	if _, err = Install(context.Background(), r.cfg, wifiIntel); code(err) != CodeTooBig {
		t.Fatalf("%v", err)
	}
	r = newRig(t)
	r.cfg.Env.Kernel = "5.10.0"
	if _, err = Install(context.Background(), r.cfg, wifiIntel); code(err) != CodeNotFound {
		t.Fatalf("other kernel: %v", err)
	}
	if _, err = Resolve(context.Background(), r.cfg, []string{"../etc/passwd"}); code(err) != CodeNotFound {
		t.Fatalf("path name: %v", err)
	}
}

func TestInstallLoadFails(t *testing.T) {
	r := newRig(t)
	r.cfg.Run = func(context.Context, string, ...string) error { return errors.New("boom") }
	_, err := Install(context.Background(), r.cfg, Candidate{ID: "x", Packages: []string{"libnl"}})
	if code(err) != CodeInstall {
		t.Fatalf("%v", err)
	}
	if b, _ := os.ReadFile(r.cfg.OnBootList); len(b) != 0 {
		t.Fatalf("onboot written after failure: %q", b)
	}
}

func TestNvidiaNotViable(t *testing.T) {
	n := Nvidia()
	if n.Viable || n.Code != "nvidia_no_disponible" || n.Alternative != "gpu-nvidia-nouveau" {
		t.Fatalf("%+v", n)
	}
}
