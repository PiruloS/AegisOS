// Package gpu detects the main video card from /sys (PCI vendor), says which kernel module and Xorg driver
// to use, and builds the report that goes into the USB diagnostic. It only reads files; sysRoot is "/sys"
// in the real system and a fake folder in tests.
package gpu

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Info is what boot and the diagnostic need to know about the main GPU.
type Info struct {
	Vendor  string   `json:"vendor"`   // intel, amd, nvidia, virtual, other, none
	PCIID   string   `json:"pci_id"`   // 8086:3e92
	Slot    string   `json:"slot"`     // 0000:00:02.0
	Count   int      `json:"count"`    // how many display cards the PCI bus has
	Modules []string `json:"modules"`  // kernel modules to try, in order
	Bound   string   `json:"bound"`    // kernel driver bound right now ("" if none)
	XDriver string   `json:"x_driver"` // Xorg driver to try first: modesetting or amdgpu
}

const fallbackModules = "i915 amdgpu radeon nouveau bochs virtio_gpu"

var virtualVendors = map[string][]string{
	"0x1234": {"bochs"},
	"0x1af4": {"virtio_gpu"},
	"0x15ad": {"vmwgfx"},
	"0x1b36": {"qxl"},
	"0x1013": {"cirrus"},
}

func readTrim(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(string(b)))
}

// Detect looks at every PCI display controller (class 0x03xxxx). The one the firmware used at boot
// (boot_vga=1) wins; if none says so, the first one does.
func Detect(sysRoot string) Info {
	info := Info{Vendor: "none", XDriver: "modesetting"}
	dirs, _ := filepath.Glob(filepath.Join(sysRoot, "bus", "pci", "devices", "*"))
	sort.Strings(dirs)
	best := ""
	for _, d := range dirs {
		if !strings.HasPrefix(readTrim(filepath.Join(d, "class")), "0x03") {
			continue
		}
		info.Count++
		if best == "" || (readTrim(filepath.Join(d, "boot_vga")) == "1" && readTrim(filepath.Join(best, "boot_vga")) != "1") {
			best = d
		}
	}
	if best == "" {
		info.Modules = strings.Fields(fallbackModules)
		return info
	}
	vendor := readTrim(filepath.Join(best, "vendor"))
	device := readTrim(filepath.Join(best, "device"))
	info.Slot = filepath.Base(best) // real sysfs: 0000:00:02.0
	info.PCIID = strings.TrimPrefix(vendor, "0x") + ":" + strings.TrimPrefix(device, "0x")
	switch vendor {
	case "0x8086":
		info.Vendor, info.Modules = "intel", []string{"i915"}
	case "0x1002", "0x1022":
		// radeon takes old cards (before GCN 1.2) and amdgpu the newer ones; the kernel decides who binds.
		info.Vendor, info.Modules = "amd", []string{"amdgpu", "radeon"}
	case "0x10de":
		info.Vendor, info.Modules = "nvidia", []string{"nouveau"}
	default:
		if m, ok := virtualVendors[vendor]; ok {
			info.Vendor, info.Modules = "virtual", m
		} else {
			info.Vendor, info.Modules = "other", strings.Fields(fallbackModules)
		}
	}
	if l, err := os.Readlink(filepath.Join(best, "driver")); err == nil {
		info.Bound = filepath.Base(l)
	} else {
		info.Bound = readTrim(filepath.Join(best, "driver_name")) // fake sysfs in tests (Windows has no symlinks without rights)
	}
	// Default is modesetting (works with every kernel video driver). The amdgpu one only when amdgpu is really bound.
	if info.Bound == "amdgpu" {
		info.XDriver = "amdgpu"
	}
	return info
}

// ShellVars returns lines `NAME='value'` that /bin/sh can eval. Values come from sysfs file names and numbers only.
func (i Info) ShellVars() string {
	var b strings.Builder
	fmt.Fprintf(&b, "GPU_VENDOR='%s'\n", i.Vendor)
	fmt.Fprintf(&b, "GPU_PCI='%s'\n", i.PCIID)
	fmt.Fprintf(&b, "GPU_MODULES='%s'\n", strings.Join(i.Modules, " "))
	fmt.Fprintf(&b, "GPU_BOUND='%s'\n", i.Bound)
	fmt.Fprintf(&b, "GPU_XDRV='%s'\n", i.XDriver)
	return b.String()
}

var (
	reMesa   = regexp.MustCompile(`AIGLX: Loaded and initialized (\w+)`)
	reXDrv   = regexp.MustCompile(`LoadModule: "(\w+)"`)
	reFwLine = regexp.MustCompile(`(?i)firmware`)
)

// Report is the text saved as cmd/gpu_report in the diagnostic: vendor, module, firmware and Mesa driver in use.
// xorgLog and dmesg are the file contents ("" if missing).
func Report(i Info, xorgLog, dmesg string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "vendor=%s pci=%s slot=%s tarjetas=%d\n", i.Vendor, i.PCIID, i.Slot, i.Count)
	fmt.Fprintf(&b, "modulos_probados=%s\n", strings.Join(i.Modules, ","))
	fmt.Fprintf(&b, "modulo_kernel_en_uso=%s\n", valueOr(i.Bound, "ninguno (sin aceleracion del kernel)"))
	fmt.Fprintf(&b, "driver_xorg_elegido=%s\n", i.XDriver)
	var xd []string
	for _, m := range reXDrv.FindAllStringSubmatch(xorgLog, -1) {
		if m[1] != "glx" && m[1] != "dri2" && m[1] != "dri3" && m[1] != "present" && m[1] != "extmod" && m[1] != "libinput" {
			xd = append(xd, m[1])
		}
	}
	fmt.Fprintf(&b, "driver_xorg_cargado=%s\n", valueOr(strings.Join(xd, ","), "no consta en xorg.log"))
	mesa := reMesa.FindStringSubmatch(xorgLog)
	if mesa != nil {
		fmt.Fprintf(&b, "driver_mesa=%s\n", mesa[1])
	} else {
		b.WriteString("driver_mesa=no consta (sin AIGLX en xorg.log)\n")
	}
	b.WriteString("glamor (xorg.log):\n")
	gl := 0
	for _, l := range strings.Split(xorgLog, "\n") {
		if strings.Contains(strings.ToLower(l), "glamor") {
			b.WriteString("  " + strings.TrimSpace(l) + "\n")
			if gl++; gl >= 12 {
				break
			}
		}
	}
	if gl == 0 {
		b.WriteString("  (sin lineas de glamor: Xorg no uso aceleracion glamor)\n")
	}
	b.WriteString("firmware (lineas de dmesg):\n")
	n := 0
	for _, l := range strings.Split(dmesg, "\n") {
		if reFwLine.MatchString(l) && regexp.MustCompile(`(?i)i915|amdgpu|radeon|nouveau|nvidia|drm`).MatchString(l) {
			b.WriteString("  " + strings.TrimSpace(l) + "\n")
			if n++; n >= 30 {
				break
			}
		}
	}
	if n == 0 {
		b.WriteString("  (ninguna)\n")
	}
	return b.String()
}

func valueOr(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
