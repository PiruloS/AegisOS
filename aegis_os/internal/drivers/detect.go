// Package drivers: 0.8.3. Finds the GPU, Wi-Fi and Bluetooth of the machine, finds the firmware the kernel asked for
// and could not load, and installs the missing Tiny Core extensions (.tcz) from the official repository.
// Only free software comes from here (Tiny Core repo). NVIDIA's own driver is NOT installed (see nvidia.go).
package drivers

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Device is one piece of hardware we care about.
type Device struct {
	Kind   string `json:"kind"`             // gpu | wifi | bluetooth
	Bus    string `json:"bus"`              // pci | usb
	Vendor string `json:"vendor"`           // 4 hex digits, lower case
	Device string `json:"device"`           // 4 hex digits
	Maker  string `json:"maker,omitempty"`  // intel, amd, nvidia, realtek...
	Driver string `json:"driver,omitempty"` // kernel driver bound now ("" = none)
}

// MissingFW is a firmware file the kernel asked for and did not find.
type MissingFW struct {
	File    string `json:"file"`
	Package string `json:"package,omitempty"` // the Tiny Core extension that has it ("" = unknown)
}

// Candidate is something the TV can offer to install.
type Candidate struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Packages    []string `json:"packages"`
	Kind        string   `json:"kind"`
	Present     bool     `json:"present"`     // the hardware is in this machine
	Installed   bool     `json:"installed"`   // every package is already loaded
	Recommended bool     `json:"recommended"` // present, not installed, and the hardware lacks a driver or firmware
	Reason      string   `json:"reason,omitempty"`
}

// Scan is the answer of drivers_scan.
type Scan struct {
	Devices    []Device    `json:"devices"`
	Missing    []MissingFW `json:"missing"`
	Candidates []Candidate `json:"candidates"`
	Kernel     string      `json:"kernel"`
}

// Env holds the places we read, so tests can point them to a fake tree.
type Env struct {
	Sys          string        // /sys
	Dmesg        func() string // kernel log text
	TCEInstalled string        // /usr/local/tce.installed (one empty file per loaded extension)
	Kernel       string        // 6.6.8-tinycore64
}

// KernelTag is the only kernel the Tiny Core repo packages in this release are built for.
const KernelTag = "6.6.8-tinycore64"

func (e *Env) defaults() {
	if e.Sys == "" {
		e.Sys = "/sys"
	}
	if e.TCEInstalled == "" {
		e.TCEInstalled = "/usr/local/tce.installed"
	}
	if e.Kernel == "" {
		if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
			e.Kernel = strings.TrimSpace(string(b))
		}
	}
	if e.Kernel == "" {
		e.Kernel = KernelTag
	}
}

func readTrim(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func hex4(s string) string {
	s = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(s), "0x"))
	for len(s) < 4 {
		s = "0" + s
	}
	return s
}

var pciMakers = map[string]string{"8086": "intel", "1002": "amd", "10de": "nvidia", "14e4": "broadcom", "10ec": "realtek",
	"168c": "atheros", "1969": "atheros", "14c3": "mediatek", "1814": "ralink"}
var usbMakers = map[string]string{"8087": "intel", "0bda": "realtek", "0cf3": "atheros", "0e8d": "mediatek", "148f": "ralink",
	"0a5c": "broadcom", "04ca": "qualcomm", "0489": "qualcomm"}

// shortcut: a USB Wi-Fi stick is only recognised by vendor + "vendor specific" class + no driver bound;
// add exact ids when a real stick is missed.
func scanDevices(e Env) []Device {
	var out []Device
	pci, _ := filepath.Glob(filepath.Join(e.Sys, "bus/pci/devices/*"))
	for _, d := range pci {
		class := strings.TrimPrefix(strings.ToLower(readTrim(filepath.Join(d, "class"))), "0x")
		kind := ""
		switch {
		case strings.HasPrefix(class, "03"):
			kind = "gpu"
		case strings.HasPrefix(class, "0280"):
			kind = "wifi"
		default:
			continue
		}
		v := hex4(readTrim(filepath.Join(d, "vendor")))
		dv := Device{Kind: kind, Bus: "pci", Vendor: v, Device: hex4(readTrim(filepath.Join(d, "device"))), Maker: pciMakers[v]}
		if l, err := os.Readlink(filepath.Join(d, "driver")); err == nil {
			dv.Driver = filepath.Base(l)
		}
		out = append(out, dv)
	}
	usb, _ := filepath.Glob(filepath.Join(e.Sys, "bus/usb/devices/*"))
	seen := map[string]bool{}
	for _, ifc := range usb {
		parent := filepath.Join(filepath.Dir(ifc), strings.SplitN(filepath.Base(ifc), ":", 2)[0])
		if _, err := os.Stat(filepath.Join(ifc, "bInterfaceClass")); err != nil {
			continue // a whole device, not an interface
		}
		if _, err := os.Stat(filepath.Join(parent, "idVendor")); err != nil {
			parent = ifc // shortcut: only tests (Windows cannot make names with ":") keep the ids inside the interface folder
		}
		v, p := hex4(readTrim(filepath.Join(parent, "idVendor"))), hex4(readTrim(filepath.Join(parent, "idProduct")))
		if v == "0000" || seen[v+p] {
			continue
		}
		cls := strings.ToLower(readTrim(filepath.Join(ifc, "bInterfaceClass")))
		sub := strings.ToLower(readTrim(filepath.Join(ifc, "bInterfaceSubClass")))
		proto := strings.ToLower(readTrim(filepath.Join(ifc, "bInterfaceProtocol")))
		drv := ""
		if l, err := os.Readlink(filepath.Join(ifc, "driver")); err == nil {
			drv = filepath.Base(l)
		}
		switch {
		case cls == "e0" && sub == "01" && proto == "01":
			seen[v+p] = true
			out = append(out, Device{Kind: "bluetooth", Bus: "usb", Vendor: v, Device: p, Maker: usbMakers[v], Driver: drv})
		case cls == "ff" && drv == "" && usbMakers[v] != "" && v != "8087" && v != "0a5c" && v != "04ca" && v != "0489":
			seen[v+p] = true
			out = append(out, Device{Kind: "wifi", Bus: "usb", Vendor: v, Device: p, Maker: usbMakers[v]})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Vendor+out[i].Device < out[j].Vendor+out[j].Device
	})
	return out
}

var fwRe = []*regexp.Regexp{
	regexp.MustCompile(`firmware: failed to load ([^\s(]+)`),
	regexp.MustCompile(`Direct firmware load for ([^\s]+) failed`),
	regexp.MustCompile(`firmware ([^\s]+) not found`),
}

// fwRules maps a firmware file name (prefix) to the Tiny Core extension that carries it. First match wins.
var fwRules = []struct{ prefix, pkg string }{
	{"i915/", "firmware-i915"}, {"amdgpu/", "firmware-amdgpu"}, {"radeon/", "firmware-radeon"}, {"nvidia/", "firmware-nvidia"},
	{"iwlwifi-cc-", "firmware-iwlax20x"}, {"iwlwifi-ty-", "firmware-iwlax20x"}, {"iwlwifi-so-", "firmware-iwlax20x"},
	{"iwlwifi-9", "firmware-iwl9000"}, {"iwlwifi-QuZ", "firmware-iwl9000"}, {"iwlwifi-Qu", "firmware-iwl9000"},
	{"iwlwifi-8", "firmware-iwl8000"}, {"iwlwifi-", "firmware-iwlwifi"}, {"intel/ibt-", "firmware-intel"},
	{"rtlwifi/", "firmware-rtlwifi"}, {"rtw88/", "firmware-rtlwifi"}, {"rtw89/", "firmware-rtlwifi"}, {"rtl_nic/", "firmware-rtl_nic"},
	{"rtl_bt/", "firmware-rtl_bt"}, {"brcm/", "firmware-broadcom_bcm43xx"}, {"ath9k_htc/", "firmware-atheros"},
	{"ath10k/", "firmware-atheros"}, {"ath11k/", "firmware-atheros"}, {"ath3k", "firmware-atheros"}, {"qca/", "firmware-qca"},
	{"mediatek/", "firmware-mediatek"}, {"mt76", "firmware-mediatek"}, {"rt2", "firmware-ralinkwifi"}, {"rt3", "firmware-ralinkwifi"},
	{"mrvl/", "firmware-marvel"}, {"ti-connectivity/", "firmware-ti-connectivity"},
}

// ParseDmesg returns the firmware files the kernel could not load (no duplicates, order of appearance).
func ParseDmesg(text string) []MissingFW {
	var out []MissingFW
	seen := map[string]bool{}
	for _, ln := range strings.Split(text, "\n") {
		for _, re := range fwRe {
			if m := re.FindStringSubmatch(ln); m != nil {
				f := strings.Trim(m[1], `"',`)
				if f == "" || len(f) > 200 || strings.Contains(f, "..") || seen[f] {
					break
				}
				seen[f] = true
				pkg := ""
				for _, r := range fwRules {
					if strings.HasPrefix(f, r.prefix) {
						pkg = r.pkg
						break
					}
				}
				out = append(out, MissingFW{File: f, Package: pkg})
				break
			}
		}
	}
	return out
}

func kmod(name string) string { return name + "-" + KernelTag }

type catalogEntry struct {
	id, title, kind, maker string
	pkgs                   []string
}

// catalog: the ONLY extensions drivers_install accepts (plus their .dep files). Names are checked against the repo at install time.
func catalog() []catalogEntry {
	bt := kmod("bluetooth")
	wl := kmod("wireless")
	return []catalogEntry{
		{"gpu-intel", "Video Intel (firmware)", "gpu", "intel", []string{"firmware-i915"}},
		{"gpu-amd", "Video AMD (amdgpu)", "gpu", "amd", []string{"xf86-video-amdgpu", "firmware-amdgpu"}},
		{"gpu-amd-legacy", "Video AMD antiguo (radeon)", "gpu", "amd", []string{"xf86-video-ati", "firmware-radeon"}},
		{"gpu-nvidia-nouveau", "Video NVIDIA libre (nouveau)", "gpu", "nvidia", []string{kmod("nouveau"), "xf86-video-nouveau", "firmware-nvidia"}},
		{"wifi-intel", "Wi-Fi Intel", "wifi", "intel", []string{wl, "firmware-iwlwifi"}},
		{"wifi-realtek", "Wi-Fi Realtek", "wifi", "realtek", []string{wl, "firmware-rtlwifi"}},
		{"wifi-broadcom", "Wi-Fi Broadcom", "wifi", "broadcom", []string{wl, "firmware-broadcom_bcm43xx"}},
		{"wifi-atheros", "Wi-Fi Atheros", "wifi", "atheros", []string{wl, "firmware-atheros"}},
		{"wifi-mediatek", "Wi-Fi MediaTek", "wifi", "mediatek", []string{wl, "firmware-mediatek"}},
		{"wifi-ralink", "Wi-Fi Ralink", "wifi", "ralink", []string{wl, "firmware-ralinkwifi"}},
		{"bt-intel", "Bluetooth Intel", "bluetooth", "intel", []string{bt, "firmware-intel"}},
		{"bt-realtek", "Bluetooth Realtek", "bluetooth", "realtek", []string{bt, "firmware-rtl_bt"}},
		{"bt-atheros", "Bluetooth Atheros", "bluetooth", "atheros", []string{bt, "firmware-atheros"}},
		{"bt-qualcomm", "Bluetooth Qualcomm", "bluetooth", "qualcomm", []string{bt, "firmware-qca"}},
		{"bt-mediatek", "Bluetooth MediaTek", "bluetooth", "mediatek", []string{bt, "firmware-mediatek"}},
		{"bt-broadcom", "Bluetooth Broadcom", "bluetooth", "broadcom", []string{bt}},
	}
}

// Installed reports whether an extension is loaded now (Tiny Core leaves a marker per loaded extension).
func (e Env) Installed(pkg string) bool {
	e.defaults()
	_, err := os.Stat(filepath.Join(e.TCEInstalled, pkg))
	return err == nil
}

// DoScan is drivers_scan: hardware, what is missing, what can be installed.
func DoScan(e Env) Scan {
	e.defaults()
	s := Scan{Devices: scanDevices(e), Kernel: e.Kernel, Missing: []MissingFW{}, Candidates: []Candidate{}}
	if e.Dmesg != nil {
		s.Missing = append(s.Missing, ParseDmesg(e.Dmesg())...)
	}
	missPkg := map[string]string{}
	for _, m := range s.Missing {
		if m.Package != "" && missPkg[m.Package] == "" {
			missPkg[m.Package] = m.File
		}
	}
	covered := map[string]bool{}
	for _, c := range catalog() {
		cand := Candidate{ID: c.id, Title: c.title, Packages: c.pkgs, Kind: c.kind, Installed: true}
		lacksDriver := false
		for _, d := range s.Devices {
			if d.Kind == c.kind && d.Maker == c.maker {
				cand.Present = true
				if d.Driver == "" {
					lacksDriver = true
				}
			}
		}
		for _, p := range c.pkgs {
			covered[p] = true
			if !e.Installed(p) {
				cand.Installed = false
			}
		}
		if c.id == "gpu-amd-legacy" && !cand.Present {
			continue
		}
		fwHit := ""
		for _, p := range c.pkgs {
			if f := missPkg[p]; f != "" {
				fwHit = f
			}
		}
		if cand.Present && !cand.Installed && (lacksDriver || fwHit != "") {
			cand.Recommended = true
			if fwHit != "" {
				cand.Reason = "el sistema pidio " + fwHit + " y no lo tiene"
			} else {
				cand.Reason = "hay hardware sin driver"
			}
		}
		if cand.Present { // hardware that is not in this machine is not offered
			s.Candidates = append(s.Candidates, cand)
		}
	}
	// Firmware the kernel asked for that no hardware entry covers: offer it alone.
	var extra []string
	for p := range missPkg {
		if !covered[p] {
			extra = append(extra, p)
		}
	}
	sort.Strings(extra)
	for _, p := range extra {
		inst := e.Installed(p)
		s.Candidates = append(s.Candidates, Candidate{ID: "fw-" + p, Title: "Firmware " + p, Packages: []string{p}, Kind: "firmware",
			Present: true, Installed: inst, Recommended: !inst, Reason: "el sistema pidio " + missPkg[p] + " y no lo tiene"})
	}
	return s
}

// Lookup returns the packages of a candidate id from a fresh scan ("" id or unknown id = not ok).
func Lookup(e Env, id string) (Candidate, bool) {
	for _, c := range DoScan(e).Candidates {
		if c.ID == id {
			return c, true
		}
	}
	return Candidate{}, false
}
