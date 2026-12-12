package gpu

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeDev makes a PCI device in a fake /sys. bound="" means no driver link.
func fakeDev(t *testing.T, root, slot, class, vendor, device, bootVGA, bound string) {
	t.Helper()
	d := filepath.Join(root, "bus", "pci", "devices", strings.ReplaceAll(slot, ":", "_")) // ":" is not valid in Windows names
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	for n, v := range map[string]string{"class": class, "vendor": vendor, "device": device, "boot_vga": bootVGA} {
		if v != "" {
			if err := os.WriteFile(filepath.Join(d, n), []byte(v+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if bound != "" {
		if err := os.WriteFile(filepath.Join(d, "driver_name"), []byte(bound), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDetectVendors(t *testing.T) {
	cases := []struct {
		name, vendor, dev, bound  string
		wantVendor, wantMod, xdrv string
	}{
		{"intel", "0x8086", "0x3e92", "i915", "intel", "i915", "modesetting"},
		{"amd nuevo", "0x1002", "0x73bf", "amdgpu", "amd", "amdgpu radeon", "amdgpu"},
		{"amd viejo", "0x1002", "0x6779", "radeon", "amd", "amdgpu radeon", "modesetting"},
		{"nvidia", "0x10de", "0x1c82", "nouveau", "nvidia", "nouveau", "modesetting"},
		{"nvidia sin driver", "0x10de", "0x2684", "", "nvidia", "nouveau", "modesetting"},
		{"qemu std", "0x1234", "0x1111", "", "virtual", "bochs", "modesetting"},
		{"qemu virtio", "0x1af4", "0x1050", "", "virtual", "virtio_gpu", "modesetting"},
		{"desconocida", "0x102b", "0x0522", "", "other", fallbackModules, "modesetting"},
	}
	for _, c := range cases {
		root := t.TempDir()
		fakeDev(t, root, "0000:00:02.0", "0x030000", c.vendor, c.dev, "1", c.bound)
		got := Detect(root)
		if got.Vendor != c.wantVendor || strings.Join(got.Modules, " ") != c.wantMod || got.XDriver != c.xdrv {
			t.Errorf("%s: got %+v", c.name, got)
		}
	}
}

func TestDetectNoGPUAndHybrid(t *testing.T) {
	root := t.TempDir()
	fakeDev(t, root, "0000:00:1f.3", "0x040300", "0x8086", "0x1", "", "") // audio, not a GPU
	got := Detect(root)
	if got.Vendor != "none" || got.Count != 0 || got.XDriver != "modesetting" || len(got.Modules) == 0 {
		t.Fatalf("no gpu: %+v", got)
	}
	// Notebook with Intel + NVIDIA: the one that shows the boot screen wins.
	fakeDev(t, root, "0000:00:02.0", "0x030000", "0x8086", "0x3e92", "1", "")
	fakeDev(t, root, "0000:01:00.0", "0x030200", "0x10de", "0x1c8d", "0", "")
	got = Detect(root)
	if got.Vendor != "intel" || got.Count != 2 {
		t.Fatalf("hybrid: %+v", got)
	}
	// If the NVIDIA one is the boot card, it wins even though it sorts later.
	root2 := t.TempDir()
	fakeDev(t, root2, "0000:00:02.0", "0x030000", "0x8086", "0x3e92", "0", "")
	fakeDev(t, root2, "0000:01:00.0", "0x030000", "0x10de", "0x1c8d", "1", "")
	if g := Detect(root2); g.Vendor != "nvidia" {
		t.Fatalf("boot_vga: %+v", g)
	}
}

func TestShellVarsAndReport(t *testing.T) {
	i := Info{Vendor: "amd", PCIID: "1002:73bf", Modules: []string{"amdgpu", "radeon"}, Bound: "amdgpu", XDriver: "amdgpu", Count: 1}
	v := i.ShellVars()
	for _, w := range []string{"GPU_VENDOR='amd'", "GPU_MODULES='amdgpu radeon'", "GPU_XDRV='amdgpu'", "GPU_BOUND='amdgpu'"} {
		if !strings.Contains(v, w) {
			t.Errorf("missing %s in %s", w, v)
		}
	}
	xlog := "(II) LoadModule: \"glx\"\n(II) LoadModule: \"amdgpu\"\n(II) AIGLX: Loaded and initialized radeonsi\n(II) modeset(0): glamor X acceleration enabled on AMD\n"
	dm := "[1.0] amdgpu 0000:03:00.0: Direct firmware load for amdgpu/navi21_pfp.bin failed with error -2\n[1.1] usb 1-1: new device\n"
	r := Report(i, xlog, dm)
	for _, w := range []string{"vendor=amd", "modulo_kernel_en_uso=amdgpu", "driver_xorg_cargado=amdgpu", "driver_mesa=radeonsi", "glamor X acceleration enabled", "navi21_pfp.bin"} {
		if !strings.Contains(r, w) {
			t.Errorf("report misses %s:\n%s", w, r)
		}
	}
	if strings.Contains(r, "usb 1-1") {
		t.Error("unrelated dmesg line leaked")
	}
	r = Report(Info{Vendor: "none", XDriver: "modesetting"}, "", "")
	if !strings.Contains(r, "ninguno") || !strings.Contains(r, "(ninguna)") {
		t.Errorf("empty report: %s", r)
	}
}
