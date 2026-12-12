package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPartitionPathAndBaseDisk(t *testing.T) {
	if got := PartitionPath("/dev/sda", 3); got != "/dev/sda3" {
		t.Fatalf("got %q want /dev/sda3", got)
	}
	if got := PartitionPath("/dev/nvme0n1", 2); got != "/dev/nvme0n1p2" {
		t.Fatalf("got %q want /dev/nvme0n1p2", got)
	}
	if got := BaseDiskOf("/dev/nvme0n1p3"); got != "/dev/nvme0n1" {
		t.Fatalf("got %q want /dev/nvme0n1", got)
	}
	if got := BaseDiskOf("/dev/sda1"); got != "/dev/sda" {
		t.Fatalf("got %q want /dev/sda", got)
	}
	if got := BaseDiskOf("/dev/sr0"); got != "/dev/sr0" {
		t.Fatalf("got %q want /dev/sr0", got)
	}
}

func TestListTargetDisksExcludesBootLoopAndTiny(t *testing.T) {
	sysBlock := t.TempDir()
	mkBlk := func(name, sectors, rem, vendor, model string) {
		d := filepath.Join(sysBlock, name)
		_ = os.MkdirAll(filepath.Join(d, "device"), 0o755)
		_ = os.WriteFile(filepath.Join(d, "size"), []byte(sectors+"\n"), 0o644)
		_ = os.WriteFile(filepath.Join(d, "removable"), []byte(rem+"\n"), 0o644)
		if vendor != "" {
			_ = os.WriteFile(filepath.Join(d, "device", "vendor"), []byte(vendor+"\n"), 0o644)
		}
		if model != "" {
			_ = os.WriteFile(filepath.Join(d, "device", "model"), []byte(model+"\n"), 0o644)
		}
	}

	mkBlk("loop0", "1000000", "0", "", "")
	mkBlk("sr0", "1400000", "1", "QEMU", "DVD-ROM")
	mkBlk("sdb", "62914560", "1", "SanDisk", "VentoyUSB")    // Boot USB -> excluded
	mkBlk("sda", "20971520", "0", "ATA", "KINGSTON SA400")   // 10 GB SATA -> included
	mkBlk("nvme0n1", "468862128", "0", "", "WD_BLACK SN770") // ~223 GB NVMe -> included
	mkBlk("sdc", "4096", "1", "Tiny", "2MB")                 // Too small -> excluded

	disks, err := ListTargetDisks(sysBlock, "/dev/sdb")
	if err != nil {
		t.Fatal(err)
	}
	if len(disks) != 2 {
		t.Fatalf("expected 2 target disks, got %+v", disks)
	}
	if disks[0].Device != "/dev/nvme0n1" || disks[0].Transport != "NVMe" {
		t.Fatalf("unexpected nvme entry: %+v", disks[0])
	}
	if disks[1].Device != "/dev/sda" || !strings.Contains(disks[1].Model, "KINGSTON") {
		t.Fatalf("unexpected sata entry: %+v", disks[1])
	}

	cfg := BuildInstalledGrubCfg("abcd-1234", false)
	if !strings.Contains(cfg, "tce=UUID=abcd-1234") || strings.Contains(cfg, "nozswap") {
		t.Fatalf("unexpected grub.cfg:\n%s", cfg)
	}
}

func writeLive(t *testing.T, root string, skip string) {
	t.Helper()
	files := map[string]string{
		"boot/vmlinuz64":               "k",
		"boot/aegis_initrd.gz":         "i",
		"aegis_tce/optional/aegis.tcz": "t",
	}
	for rel, body := range files {
		if rel == skip {
			continue
		}
		p := filepath.Join(root, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCheckLiveSource(t *testing.T) {
	full := t.TempDir()
	writeLive(t, full, "")
	if err := CheckLiveSource(full); err != nil {
		t.Fatalf("full source rejected: %v", err)
	}
	for _, miss := range []string{"boot/vmlinuz64", "boot/aegis_initrd.gz", "aegis_tce/optional/aegis.tcz"} {
		d := t.TempDir()
		writeLive(t, d, miss)
		err := CheckLiveSource(d)
		if err == nil || !strings.Contains(err.Error(), "fuente_incompleta") || !strings.Contains(err.Error(), "No se toco ningun disco") {
			t.Fatalf("missing %s: want fuente_incompleta with advice, got %v", miss, err)
		}
	}
	if err := CheckLiveSource(filepath.Join(full, "nope")); err == nil {
		t.Fatal("nonexistent root accepted")
	}
}

func TestStageLiveFilesCopiesAndRejects(t *testing.T) {
	d := t.TempDir()
	writeLive(t, d, "")
	stage, err := stageLiveFiles(d)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(stage)
	if b, _ := os.ReadFile(filepath.Join(stage, "vmlinuz64")); string(b) != "k" {
		t.Fatalf("staged kernel wrong: %q", b)
	}
	bad := t.TempDir()
	writeLive(t, bad, "boot/vmlinuz64")
	if _, err := stageLiveFiles(bad); err == nil {
		t.Fatal("incomplete source staged")
	}
}

func TestStartInstallAbortsOnIncompleteSourceBeforeAnyWrite(t *testing.T) {
	sysBlock := t.TempDir()
	d := filepath.Join(sysBlock, "sda")
	_ = os.MkdirAll(d, 0o755)
	_ = os.WriteFile(filepath.Join(d, "size"), []byte("20971520\n"), 0o644)
	live := t.TempDir() // empty: like booting from the old installed disk
	s := &Service{SysBlockRoot: sysBlock, BootDisk: "/dev/sdb", LiveRoot: live}
	st, err := s.StartInstall("/dev/sda", false)
	if err == nil || !strings.Contains(err.Error(), "fuente_incompleta") {
		t.Fatalf("want fuente_incompleta, got %v", err)
	}
	if st.Active || s.Status().Active {
		t.Fatal("install must not start")
	}
}

func TestTargetSameAsBootDiskRefusedAndMountedDevice(t *testing.T) {
	if err := checkSourceNotOnTarget("/x", "/dev/sdb", "/dev/sdb", true); err == nil {
		t.Fatal("target == boot disk accepted")
	}
	if err := checkSourceNotOnTarget("/x", "/dev/sda", "/dev/sdb", false); err != nil {
		t.Fatal(err)
	}
	mounts := "/dev/sda3 /mnt/other ext4 rw 0 0\n/dev/sda2 /mnt/aegis_live iso9660 ro 0 0\n"
	if got := mountedDeviceAt(mounts, "/mnt/aegis_live/"); got != "/dev/sda2" {
		t.Fatalf("got %q", got)
	}
}

func TestPartitionGlobStaysOnDisk(t *testing.T) {
	// Pattern only: sdaa1 must not match /dev/sda.
	dir := t.TempDir()
	for _, n := range []string{"sda1", "sda2", "sdaa1"} {
		_ = os.WriteFile(filepath.Join(dir, n), nil, 0o644)
	}
	got := partitionGlob(filepath.Join(dir, "sda"))
	if len(got) != 2 {
		t.Fatalf("got %v", got)
	}
}

// M-1 case 1: dm resolved through /sys/block/dm-N/slaves.
func TestResolveDeviceDMWithSlaves(t *testing.T) {
	sys := t.TempDir()
	if err := os.MkdirAll(filepath.Join(sys, "dm-0", "slaves", "sdb1"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, ok := resolveDevice("/dev/dm-0", sys)
	if !ok || BaseDiskOf(got) != "/dev/sdb" {
		t.Fatalf("got %q ok=%v", got, ok)
	}
	if p, ok := resolveDevice("/dev/sdb1", sys); !ok || p != "/dev/sdb1" {
		t.Fatalf("plain device: %q %v", p, ok)
	}
}

// M-1 case 2: dm without slaves is unresolved, so removable targets are refused and internal ones allowed.
func TestDMWithoutSlavesRefusesRemovable(t *testing.T) {
	sys := t.TempDir()
	if err := os.MkdirAll(filepath.Join(sys, "dm-0", "slaves"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, ok := resolveDevice("/dev/dm-0", sys); ok {
		t.Fatal("empty slaves resolved")
	}
	if _, ok := resolveDevice("/dev/mapper/ventoy", sys); ok {
		t.Fatal("unresolvable mapper name resolved")
	}
	old := sysBlockDir
	sysBlockDir = sys
	defer func() { sysBlockDir = old }()
	boot := diskOfSource("/dev/dm-0")
	if boot != UnknownSource {
		t.Fatalf("got %q", boot)
	}
	if err := checkSourceNotOnTarget("/x", "/dev/sdb", boot, true); err == nil || !strings.Contains(err.Error(), "origen_desconocido") {
		t.Fatalf("removable accepted: %v", err)
	}
	if err := checkSourceNotOnTarget("/x", "/dev/sda", boot, false); err != nil {
		t.Fatalf("internal refused: %v", err)
	}
}

// M-1 case 3: the "?dm" marker written by cpio.py means unknown source.
func TestUnknownMarker(t *testing.T) {
	if diskOfSource("?dm") != UnknownSource || diskOfSource("?") != UnknownSource {
		t.Fatal("marker not recognized")
	}
	if err := checkSourceNotOnTarget("/x", "/dev/sdc", "?dm", true); err == nil {
		t.Fatal("removable accepted with unknown source")
	}
}

func TestCheckLiveSourceTczCaseAndVersion(t *testing.T) {
	d := t.TempDir()
	for rel, body := range map[string]string{"boot/vmlinuz64": "k", "boot/aegis_initrd.gz": "i", "aegis_tce/optional/AEGIS.TCZ;1": "t"} {
		p := filepath.Join(d, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(body), 0o644)
	}
	if err := CheckLiveSource(d); err != nil {
		t.Fatal(err)
	}
}
