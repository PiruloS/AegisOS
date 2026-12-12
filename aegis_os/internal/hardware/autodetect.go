package hardware

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"time"
)

// AutoDetectReport summarizes detected PCI/USB devices, kernel modules probed, and TCZ extensions installed.
type AutoDetectReport struct {
	PCIDevices     int      `json:"pci_devices"`
	USBDevices     int      `json:"usb_devices"`
	DetectedTags   []string `json:"detected_tags,omitempty"`
	NeededTCZs     []string `json:"needed_tczs,omitempty"`
	InstalledNow   []string `json:"installed_now,omitempty"`
	LoadedModules  []string `json:"loaded_modules,omitempty"`
	UnboundDevices []string `json:"unbound_devices,omitempty"`
	Summary        string   `json:"summary"`
}

// AutoDetectAndInstall scans PCI/USB hardware, probes kernel modules, and loads any missing TCZ driver bundles.
func (m *Service) AutoDetectAndInstall() AutoDetectReport {
	var rep AutoDetectReport
	tags := make(map[string]bool)
	needTCZ := make(map[string]bool)
	mods := make(map[string]bool)

	pciVendors, _ := m.Runner.Glob("/sys/bus/pci/devices/*/vendor")
	rep.PCIDevices = len(pciVendors)
	for _, vp := range pciVendors {
		vRaw, err := m.Runner.ReadFile(vp)
		if err != nil {
			continue
		}
		v := strings.ToLower(strings.TrimSpace(vRaw))
		cRaw, _ := m.Runner.ReadFile(path.Join(path.Dir(vp), "class"))
		cls := strings.ToLower(strings.TrimSpace(cRaw))

		switch {
		case v == "0x8086" && strings.HasPrefix(cls, "0x03"):
			tags["Intel GPU"] = true
			needTCZ["firmware-i915"] = true
			needTCZ["intel-media"] = true
			needTCZ["intel-vaapi-driver"] = true
			needTCZ["graphics-6.6.8-tinycore64"] = true
			mods["i915"] = true
		case v == "0x1002" && strings.HasPrefix(cls, "0x03"):
			tags["AMD GPU"] = true
			needTCZ["firmware-amdgpu"] = true
			needTCZ["firmware-radeon"] = true
			needTCZ["graphics-6.6.8-tinycore64"] = true
			mods["amdgpu"] = true
		case v == "0x10de" && strings.HasPrefix(cls, "0x03"):
			tags["NVIDIA GPU"] = true
			needTCZ["xf86-video-nouveau"] = true
			needTCZ["graphics-6.6.8-tinycore64"] = true
			mods["nouveau"] = true
		case v == "0x8086" && strings.HasPrefix(cls, "0x0280"):
			tags["Intel Wi-Fi"] = true
			needTCZ["firmware-iwlwifi"] = true
			needTCZ["firmware-iwlax20x"] = true
			needTCZ["wifi"] = true
			mods["iwlwifi"] = true
		case v == "0x10ec" && strings.HasPrefix(cls, "0x0280"):
			tags["Realtek Wi-Fi"] = true
			needTCZ["firmware-rtlwifi"] = true
			needTCZ["wifi"] = true
			for _, rm := range []string{"rtw88_8821ce", "rtw88_8822ce", "rtw88_8723de", "rtw89_8852be", "rtl8188ee", "rtl8192ce", "rtl8723be", "rtl8821ae"} {
				mods[rm] = true
			}
		case v == "0x14c3" && strings.HasPrefix(cls, "0x0280"):
			tags["MediaTek Wi-Fi"] = true
			needTCZ["firmware-mediatek"] = true
			needTCZ["wifi"] = true
			mods["mt7921e"] = true
		case v == "0x168c" && strings.HasPrefix(cls, "0x0280"):
			tags["Atheros/QCA Wi-Fi"] = true
			needTCZ["firmware-atheros"] = true
			needTCZ["firmware-qca"] = true
			needTCZ["wifi"] = true
			for _, am := range []string{"ath9k", "ath10k_pci", "ath11k_pci"} {
				mods[am] = true
			}
		case v == "0x14e4" && strings.HasPrefix(cls, "0x0280"):
			tags["Broadcom Wi-Fi"] = true
			needTCZ["firmware-broadcom_bcm43xx"] = true
			needTCZ["wl-modules-6.6.8-tinycore64"] = true
			needTCZ["wifi"] = true
			for _, bm := range []string{"brcmfmac", "b43", "wl"} {
				mods[bm] = true
			}
		case v == "0x1814" && strings.HasPrefix(cls, "0x0280"):
			tags["Ralink Wi-Fi"] = true
			needTCZ["firmware-ralinkwifi"] = true
			needTCZ["wifi"] = true
			mods["rt2800pci"] = true
		case strings.HasPrefix(cls, "0x0403"):
			tags["Audio HDA"] = true
			needTCZ["alsa"] = true
			needTCZ["pipewire"] = true
			mods["snd_hda_intel"] = true
		}
	}

	usbVendors, _ := m.Runner.Glob("/sys/bus/usb/devices/*/idVendor")
	rep.USBDevices = len(usbVendors)
	for _, up := range usbVendors {
		vRaw, err := m.Runner.ReadFile(up)
		if err != nil {
			continue
		}
		v := strings.ToLower(strings.TrimSpace(vRaw))
		switch v {
		case "0x0bda", "0bda":
			tags["USB Realtek Wi-Fi/BT"] = true
			needTCZ["firmware-rtlwifi"] = true
			needTCZ["firmware-rtl_bt"] = true
			needTCZ["bluez"] = true
			needTCZ["wifi"] = true
		case "0x0e8d", "0e8d":
			tags["USB MediaTek Wi-Fi/BT"] = true
			needTCZ["firmware-mediatek"] = true
			needTCZ["bluez"] = true
			needTCZ["wifi"] = true
		case "0x8087", "8087":
			tags["USB Intel BT"] = true
			needTCZ["firmware-iwlwifi"] = true
			needTCZ["bluez"] = true
			mods["btusb"] = true
		case "0x0cf3", "0cf3":
			tags["USB Qualcomm Atheros"] = true
			needTCZ["firmware-atheros"] = true
			needTCZ["firmware-qca"] = true
			needTCZ["bluez"] = true
		}
	}

	// Unblock any software rfkill switches (common on generic laptops)
	if rfkill, err := m.Runner.LookPath("rfkill"); err == nil {
		_, _ = m.runPrivilege(3*time.Second, rfkill, "unblock", "all")
	}

	// Universal modalias probing for any unbound PCI/USB/SDIO hardware
	modprobe, modErr := m.Runner.LookPath("modprobe")
	if modErr == nil {
		for mod := range mods {
			if _, err := m.runPrivilege(4*time.Second, modprobe, mod); err == nil {
				rep.LoadedModules = append(rep.LoadedModules, mod)
			}
		}
		for _, busGlob := range []string{
			"/sys/bus/pci/devices/*/modalias",
			"/sys/bus/usb/devices/*/modalias",
			"/sys/bus/sdio/devices/*/modalias",
		} {
			aliases, _ := m.Runner.Glob(busGlob)
			for _, ap := range aliases {
				devDir := path.Dir(ap)
				if _, err := m.Runner.ReadFile(path.Join(devDir, "driver", "uevent")); err == nil {
					continue // already bound to a kernel driver
				}
				if alias, err := m.Runner.ReadFile(ap); err == nil {
					alias = strings.TrimSpace(alias)
					if alias != "" {
						_, _ = m.runPrivilege(3*time.Second, modprobe, "-q", alias)
					}
				}
			}
		}
	}
	sort.Strings(rep.LoadedModules)

	for t := range tags {
		rep.DetectedTags = append(rep.DetectedTags, t)
	}
	sort.Strings(rep.DetectedTags)
	for n := range needTCZ {
		rep.NeededTCZs = append(rep.NeededTCZs, n)
	}
	sort.Strings(rep.NeededTCZs)

	// Install any missing TCZs from local /tce/optional first, or online TC15 repo (`tce-load -wi`)
	tceLoad, _ := m.Runner.LookPath("tce-load")
	for _, pkg := range rep.NeededTCZs {
		if _, err := m.Runner.ReadFile("/usr/local/tce.installed/" + pkg); err == nil {
			continue
		}
		if tceLoad == "" {
			continue
		}
		if _, err := m.Runner.Run(20*time.Second, tceLoad, "-i", pkg); err == nil {
			rep.InstalledNow = append(rep.InstalledNow, pkg)
		} else if _, err := m.Runner.Run(45*time.Second, tceLoad, "-wi", pkg); err == nil {
			rep.InstalledNow = append(rep.InstalledNow, pkg)
		}
	}

	// Re-trigger udev & modalias probe if new firmware/driver TCZs were installed
	if len(rep.InstalledNow) > 0 {
		if udevadm, err := m.Runner.LookPath("udevadm"); err == nil {
			_, _ = m.runPrivilege(5*time.Second, udevadm, "trigger", "--action=add")
		}
		if modErr == nil {
			for mod := range mods {
				_, _ = m.runPrivilege(3*time.Second, modprobe, "-q", mod)
			}
		}
	}

	m.ResetStaticCache()
	m.InvalidateCache()
	rep.Summary = fmt.Sprintf("PCI:%d USB:%d | Drivers nuevos:%d | Modulos:%d", rep.PCIDevices, rep.USBDevices, len(rep.InstalledNow), len(rep.LoadedModules))
	return rep
}
