// Package installer lists internal target disks and installs Aegis OS from Live/Ventoy media to SSD/NVMe/SATA/eMMC.
package installer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"aegis/internal/state"
	"aegis/internal/update"
)

// TargetDisk describes an eligible internal/external target drive for OS installation.
type TargetDisk struct {
	Device    string `json:"device"`
	Name      string `json:"name"`
	Model     string `json:"model"`
	SizeBytes uint64 `json:"size_bytes"`
	SizeLabel string `json:"size_label"`
	Transport string `json:"transport"`
	Removable bool   `json:"removable"`
	// Existing: AegisOS already on this disk. The UI offers "Actualizar" first; erasing needs confirm_wipe.
	Existing *Existing `json:"existing,omitempty"`
}

// InstallStatus tracks live installation progress across UI and HTTP polling.
type InstallStatus struct {
	Active bool   `json:"active"`
	Done   bool   `json:"done"`
	Error  string `json:"error,omitempty"`
	// Warning: the install finished but BIOS (i386-pc) boot may not work. UEFI boot is fine.
	Warning string       `json:"warning,omitempty"`
	Target  string       `json:"target,omitempty"`
	Step    string       `json:"step,omitempty"`
	Percent int          `json:"percent"`
	NewUUID string       `json:"new_uuid,omitempty"`
	BootDev string       `json:"boot_dev,omitempty"`
	Disks   []TargetDisk `json:"disks,omitempty"`
}

// Service manages target disk discovery and asynchronous Aegis OS installation.
type Service struct {
	SysBlockRoot string
	BootDisk     string
	LiveRoot     string
	// Version is written to slot.info of space A (wave 4b). Empty: read it from the live media.
	Version string

	mu     sync.Mutex
	status InstallStatus
}

// NewService constructs an installer Service using live OS paths by default.
func NewService() *Service {
	return &Service{
		SysBlockRoot: "/sys/block",
	}
}

// PartitionPath builds the partition block device path for diskDev and 1-based partition number.
func PartitionPath(diskDev string, partNum int) string {
	base := filepath.Base(diskDev)
	if len(base) > 0 && base[len(base)-1] >= '0' && base[len(base)-1] <= '9' {
		return fmt.Sprintf("%sp%d", diskDev, partNum)
	}
	return fmt.Sprintf("%s%d", diskDev, partNum)
}

// BaseDiskOf strips partition suffixes to return the parent block device path (e.g. /dev/nvme0n1p3 -> /dev/nvme0n1).
func BaseDiskOf(dev string) string {
	b := filepath.Base(strings.TrimSpace(dev))
	if b == "" || b == "." {
		return ""
	}
	if strings.HasPrefix(b, "sr") {
		return "/dev/" + b
	}
	if strings.HasPrefix(b, "nvme") || strings.HasPrefix(b, "mmcblk") {
		if idx := strings.LastIndex(b, "p"); idx > 0 {
			allDigits := true
			for i := idx + 1; i < len(b); i++ {
				if b[i] < '0' || b[i] > '9' {
					allDigits = false
					break
				}
			}
			if allDigits && idx+1 < len(b) {
				return "/dev/" + b[:idx]
			}
		}
		return "/dev/" + b
	}
	trimmed := strings.TrimRight(b, "0123456789")
	if trimmed == "" {
		return "/dev/" + b
	}
	return "/dev/" + trimmed
}

// UnknownSource is the boot-disk value meaning "the live source disk could not be resolved".
// Format of /tmp/aegis_live_boot_dev (written by BOOTLOCAL_SH base_disk_of in cpio.py):
//   - "/dev/sdb"  : the real disk holding the live source;
//   - "?dm"       : the source is a device-mapper device (Ventoy) whose slaves could not be read.
//
// Any value starting with "?" is "unknown": every removable disk is then refused as target.
const UnknownSource = "?dm"

// sysBlockDir is where dm slaves are read from. A variable so tests can point it elsewhere.
var sysBlockDir = "/sys/block"

func isUnknownSource(d string) bool { return strings.HasPrefix(strings.TrimSpace(d), "?") }

// resolveDevice follows /dev/mapper/* and /dev/dm-* down to the underlying block device
// (via EvalSymlinks and /sys/block/dm-N/slaves). ok is false when a dm device cannot be resolved.
func resolveDevice(dev, sysBlock string) (string, bool) {
	dev = strings.TrimSpace(dev)
	for i := 0; i < 4; i++ {
		p := dev
		if strings.HasPrefix(p, "/dev/mapper/") || strings.HasPrefix(filepath.Base(p), "dm-") {
			if r, err := filepath.EvalSymlinks(p); err == nil {
				p = r
			}
		}
		b := filepath.Base(p)
		if !strings.HasPrefix(b, "dm-") {
			if strings.HasPrefix(p, "/dev/mapper/") {
				return "", false
			}
			return p, true
		}
		ents, err := os.ReadDir(filepath.Join(sysBlock, b, "slaves"))
		if err != nil || len(ents) == 0 {
			return "", false
		}
		dev = "/dev/" + ents[0].Name()
	}
	return "", false
}

// diskOfSource returns the base disk of dev, or UnknownSource when it cannot be resolved.
func diskOfSource(dev string) string {
	if isUnknownSource(dev) {
		return UnknownSource
	}
	r, ok := resolveDevice(dev, sysBlockDir)
	if !ok {
		return UnknownSource
	}
	return BaseDiskOf(r)
}

// DetectBootDisk resolves the current Live/Ventoy/USB boot disk so it is excluded from targets.
// It may return UnknownSource.
func DetectBootDisk() string {
	if raw, err := os.ReadFile("/tmp/aegis_live_boot_dev"); err == nil {
		if d := strings.TrimSpace(string(raw)); d != "" {
			return diskOfSource(d)
		}
	}
	tceParent := state.DataDir()
	if mounts, err := os.ReadFile("/proc/mounts"); err == nil {
		for _, ln := range strings.Split(string(mounts), "\n") {
			f := strings.Fields(ln)
			if len(f) >= 2 && f[1] == tceParent && strings.HasPrefix(f[0], "/dev/") {
				return diskOfSource(f[0])
			}
		}
	}
	return ""
}

// DetectLiveRoot locates the mounted Live ISO / media tree holding boot/ and aegis_tce/.
func DetectLiveRoot() string {
	if raw, err := os.ReadFile("/tmp/aegis_live_root_mnt"); err == nil {
		p := strings.TrimSpace(string(raw))
		if p != "" {
			if _, stErr := os.Stat(filepath.Join(p, "boot", "vmlinuz64")); stErr == nil {
				return p
			}
		}
	}
	// The installed data dir is never a valid source: it lives on a target-type disk.
	return "/mnt/aegis_live"
}

// ListTargetDisks enumerates physical non-boot block drives from sysBlockRoot.
func ListTargetDisks(sysBlockRoot, bootDisk string) ([]TargetDisk, error) {
	if sysBlockRoot == "" {
		sysBlockRoot = "/sys/block"
	}
	bootBase := filepath.Base(strings.TrimSpace(bootDisk))
	entries, err := os.ReadDir(sysBlockRoot)
	if err != nil {
		return nil, err
	}
	var out []TargetDisk
	for _, ent := range entries {
		name := ent.Name()
		if strings.HasPrefix(name, "loop") ||
			strings.HasPrefix(name, "ram") ||
			strings.HasPrefix(name, "sr") ||
			strings.HasPrefix(name, "dm-") ||
			strings.HasPrefix(name, "zram") ||
			strings.HasPrefix(name, "fd") {
			continue
		}
		if bootBase != "" && name == bootBase {
			continue
		}
		dir := filepath.Join(sysBlockRoot, name)
		sizeRaw, err := os.ReadFile(filepath.Join(dir, "size"))
		if err != nil {
			continue
		}
		sectors, err := strconv.ParseUint(strings.TrimSpace(string(sizeRaw)), 10, 64)
		if err != nil || sectors < 262144 { // Skip <128 MiB media
			continue
		}
		sizeBytes := sectors * 512
		remRaw, _ := os.ReadFile(filepath.Join(dir, "removable"))
		removable := strings.TrimSpace(string(remRaw)) == "1"
		modelRaw, _ := os.ReadFile(filepath.Join(dir, "device", "model"))
		vendorRaw, _ := os.ReadFile(filepath.Join(dir, "device", "vendor"))
		model := strings.TrimSpace(strings.TrimSpace(string(vendorRaw)) + " " + strings.TrimSpace(string(modelRaw)))
		if model == "" {
			model = strings.ToUpper(name)
		}
		transport := "SATA/Disco"
		if strings.HasPrefix(name, "nvme") {
			transport = "NVMe"
		} else if strings.HasPrefix(name, "mmcblk") {
			transport = "eMMC/SD"
		} else if removable {
			transport = "USB"
		}
		sizeGB := float64(sizeBytes) / (1024.0 * 1024.0 * 1024.0)
		sizeLabel := fmt.Sprintf("%.1f GB", sizeGB)
		if sizeGB < 1.0 {
			sizeLabel = fmt.Sprintf("%d MB", sizeBytes/(1024*1024))
		}
		out = append(out, TargetDisk{
			Device:    "/dev/" + name,
			Name:      name,
			Model:     model,
			SizeBytes: sizeBytes,
			SizeLabel: sizeLabel,
			Transport: transport,
			Removable: removable,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Device < out[j].Device })
	return out, nil
}

// RefreshDisks updates the cached target disk list and returns the current InstallStatus.
func (s *Service) RefreshDisks() InstallStatus {
	boot := s.BootDisk
	if boot == "" {
		boot = DetectBootDisk()
	}
	disks, _ := ListTargetDisks(s.SysBlockRoot, boot)
	for i := range disks {
		disks[i].Existing = detectExisting(disks[i].Device)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.BootDev = boot
	s.status.Disks = disks
	cp := s.status
	cp.Disks = append([]TargetDisk(nil), disks...)
	return cp
}

// Status returns a snapshot of the installation state and available target disks.
func (s *Service) Status() InstallStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := s.status
	cp.Disks = append([]TargetDisk(nil), s.status.Disks...)
	return cp
}

func (s *Service) setProgress(step string, pct int) {
	s.mu.Lock()
	s.status.Step = step
	s.status.Percent = pct
	s.mu.Unlock()
}

// StartInstall validates targetDev and asynchronously installs Aegis OS onto it.
// A disk that already holds AegisOS is never erased here: use StartInstallConfirmed with WipeConfirmPhrase.
func (s *Service) StartInstall(targetDev string, copyArcade bool) (InstallStatus, error) {
	return s.StartInstallConfirmed(targetDev, copyArcade, "")
}

// StartInstallConfirmed is StartInstall plus the explicit confirmation needed to erase an existing AegisOS.
func (s *Service) StartInstallConfirmed(targetDev string, copyArcade bool, confirmWipe string) (InstallStatus, error) {
	targetDev = strings.TrimSpace(targetDev)
	if targetDev == "" {
		return s.Status(), errors.New("missing_target_device")
	}
	snap := s.RefreshDisks()
	if snap.Active {
		return snap, errors.New("install_already_running")
	}
	eligible, removable := false, false
	for _, d := range snap.Disks {
		if d.Device == targetDev {
			eligible, removable = true, d.Removable
			break
		}
	}
	if !eligible {
		return snap, fmt.Errorf("ineligible_target_disk: %s", targetDev)
	}
	// Data protection: never erase an installed AegisOS (ROMs, BIOS, settings) without the exact phrase.
	if ex := detectExisting(targetDev); ex != nil && strings.TrimSpace(confirmWipe) != WipeConfirmPhrase {
		return snap, fmt.Errorf("instalacion_existente: %s ya tiene AegisOS %s. Usa Actualizar (conserva tus datos) o confirma el borrado con %q", targetDev, ex.Version, WipeConfirmPhrase)
	}
	liveRoot := s.LiveRoot
	if liveRoot == "" {
		liveRoot = DetectLiveRoot()
	}
	// Check the source BEFORE touching any disk. Nothing is written if it fails.
	if err := CheckLiveSource(liveRoot); err != nil {
		return snap, err
	}
	if err := checkSourceNotOnTarget(liveRoot, targetDev, snap.BootDev, removable); err != nil {
		return snap, err
	}

	s.mu.Lock()
	s.status = InstallStatus{
		Active:  true,
		Done:    false,
		Target:  targetDev,
		Step:    "Preparando instalacion...",
		Percent: 5,
		BootDev: snap.BootDev,
		Disks:   snap.Disks,
	}
	s.mu.Unlock()

	go s.runInstall(targetDev, liveRoot, copyArcade)
	return s.Status(), nil
}

func (s *Service) fail(err error) {
	s.mu.Lock()
	s.status.Active = false
	s.status.Done = false
	s.status.Error = err.Error()
	s.status.Step = "Error: " + err.Error()
	s.mu.Unlock()
}

func (s *Service) runInstall(targetDev, liveRoot string, copyArcade bool) {
	newUUID := newRandomUUID()
	s.setProgress("Cargando herramientas de disco...", 12)
	if err := ensureInstallerTools(); err != nil {
		s.fail(err)
		return
	}

	// Copy kernel and initrd to RAM first. If the source is bad or vanishes later, the disk is still untouched.
	stage, err := stageLiveFiles(liveRoot)
	if err != nil {
		s.fail(err)
		return
	}
	defer os.RemoveAll(stage)

	_ = unmountDevicePartitions(targetDev)
	// M-2: if anything of the target is still mounted, stop now. The disk has not been touched yet.
	if raw, err := os.ReadFile("/proc/mounts"); err == nil {
		if busy := mountedOnDisk(string(raw), targetDev); len(busy) > 0 {
			s.fail(fmt.Errorf("disco_en_uso: %s sigue montado (%s). No se toco ningun disco. Cierra lo que lo usa y vuelve a instalar", targetDev, strings.Join(busy, ", ")))
			return
		}
	}

	s.setProgress("Borrando firmas de la instalacion anterior...", 20)
	wipeDisk(targetDev)

	// Drop the kernel's view of the old partitions first: parted cannot tell the kernel about a new table while old ones are in use.
	_, _ = runRoot("blockdev", "--rereadpt", targetDev)
	_, _ = runRoot("udevadm", "settle", "--timeout=5")

	s.setProgress("Creando tabla GPT y particiones...", 25)
	for _, args := range [][]string{
		{"-s", targetDev, "mklabel", "gpt"},
		{"-s", targetDev, "mkpart", "primary", "1MiB", "2MiB"},
		{"-s", targetDev, "set", "1", "bios_grub", "on"},
		{"-s", targetDev, "mkpart", "ESP", "fat32", "2MiB", "130MiB"},
		{"-s", targetDev, "set", "2", "esp", "on"},
		{"-s", targetDev, "mkpart", "AEGIS_TCE", "ext4", "130MiB", "100%"},
	} {
		if out, err := runRoot("parted", args...); err != nil && !kernelNotInformed(out) {
			s.fail(fmt.Errorf("parted %v: %v (%s)", args, err, strings.TrimSpace(out)))
			return
		}
	}
	// M-1: the kernel must see exactly the table parted wrote (same start and size, no extra old partitions).
	// Otherwise mkfs would write where the kernel still believes an old partition is.
	want, err := readPartedTable(targetDev)
	if err != nil {
		s.fail(err)
		return
	}
	var mismatch string
	for i := 0; i < 5; i++ { // the kernel may still hold the old table for a moment
		if _, err := runRoot("blockdev", "--rereadpt", targetDev); err != nil {
			_, _ = runRoot("partprobe", targetDev)
		}
		_, _ = runRoot("udevadm", "settle", "--timeout=5")
		if mismatch = kernelTableMismatch(sysBlockDir, targetDev, want); mismatch == "" {
			break
		}
		time.Sleep(time.Second)
	}
	if mismatch != "" {
		s.fail(fmt.Errorf("tabla_no_releida: el sistema no logra releer la tabla de particiones de %s (%s). No se formateo nada. Desconecta el disco, vuelve a conectarlo o reinicia, y reinstala", targetDev, mismatch))
		return
	}
	_, _ = runRoot("udevadm", "trigger", targetDev)
	_, _ = runRoot("udevadm", "settle", "--timeout=5")

	p2 := PartitionPath(targetDev, 2)
	p3 := PartitionPath(targetDev, 3)
	for i := 0; i < 20; i++ {
		if _, e2 := os.Stat(p2); e2 == nil {
			if _, e3 := os.Stat(p3); e3 == nil {
				break
			}
		}
		time.Sleep(250 * time.Millisecond)
	}

	s.setProgress("Formateando EFI (FAT32) y Datos (ext4)...", 38)
	if out, err := runRoot("mkfs.vfat", "-F", "32", "-n", "AEGIS_EFI", p2); err != nil {
		s.fail(fmt.Errorf("mkfs.vfat: %v (%s)", err, strings.TrimSpace(out)))
		return
	}
	if out, err := runRoot("mkfs.ext4", "-F", "-L", "AEGIS_TCE", "-U", newUUID, p3); err != nil {
		s.fail(fmt.Errorf("mkfs.ext4: %v (%s)", err, strings.TrimSpace(out)))
		return
	}

	const efiMnt = "/tmp/aegis_inst_efi"
	const tceMnt = "/tmp/aegis_inst_tce"
	_ = os.MkdirAll(efiMnt, 0o755)
	_ = os.MkdirAll(tceMnt, 0o755)
	uid := os.Getuid()
	gid := os.Getgid()
	if uid == 0 {
		if out, err := runRoot("mount", p2, efiMnt); err != nil {
			s.fail(fmt.Errorf("mount efi: %v (%s)", err, strings.TrimSpace(out)))
			return
		}
	} else {
		opts := fmt.Sprintf("uid=%d,gid=%d,umask=0022", uid, gid)
		if out, err := runRoot("mount", "-o", opts, p2, efiMnt); err != nil {
			s.fail(fmt.Errorf("mount efi: %v (%s)", err, strings.TrimSpace(out)))
			return
		}
	}
	defer func() { _, _ = runRoot("umount", efiMnt) }()
	if out, err := runRoot("mount", p3, tceMnt); err != nil {
		s.fail(fmt.Errorf("mount tce: %v (%s)", err, strings.TrimSpace(out)))
		return
	}
	defer func() { _, _ = runRoot("umount", tceMnt) }()
	if uid != 0 {
		if out, err := runRoot("chown", fmt.Sprintf("%d:%d", uid, gid), tceMnt); err != nil {
			s.fail(fmt.Errorf("chown tce: %v (%s)", err, strings.TrimSpace(out)))
			return
		}
	}

	s.setProgress("Instalando arranque dual UEFI / BIOS...", 52)
	bootDst := filepath.Join(efiMnt, "boot")
	efiBootDst := filepath.Join(efiMnt, "EFI", "BOOT")
	_ = os.MkdirAll(filepath.Join(bootDst, "grub"), 0o755)
	_ = os.MkdirAll(efiBootDst, 0o755)

	// Wave 4b: two spaces (A and B). A holds this version; B stays empty until an update is applied.
	slotBoot := filepath.Join(bootDst, "A")
	var slotFiles []update.FileEntry
	for _, name := range []string{"vmlinuz64", "aegis_initrd.gz"} {
		fe, err := copyFileHash(filepath.Join(stage, name), filepath.Join(slotBoot, name), "boot/"+name)
		if err != nil {
			s.fail(fmt.Errorf("copy %s: %w", name, err))
			return
		}
		slotFiles = append(slotFiles, fe)
	}

	if out, err := runRoot("grub-install", "--target=x86_64-efi", "--efi-directory="+efiMnt, "--boot-directory="+bootDst, "--removable", "--no-nvram", "--modules=part_gpt fat ext2 normal linux boot configfile all_video efi_gop efi_uga gfxterm"); err != nil {
		s.fail(fmt.Errorf("grub-install efi: %v (%s)", err, strings.TrimSpace(out)))
		return
	}
	if out, err := runRoot("grub-install", "--target=i386-pc", "--boot-directory="+bootDst, targetDev); err != nil {
		s.mu.Lock()
		s.status.Warning = fmt.Sprintf("grub-install BIOS fallo: %v (%s). El arranque UEFI funciona; en BIOS legado puede no arrancar.", err, strings.TrimSpace(out))
		s.mu.Unlock()
	}

	devBoot := false
	if rawCmd, err := os.ReadFile("/proc/cmdline"); err == nil && strings.Contains(string(rawCmd), "aegisdev") {
		devBoot = true
	}
	grubCfg := update.BuildABGrubCfg(newUUID, devBoot)
	if err := os.WriteFile(filepath.Join(bootDst, "grub", "grub.cfg"), []byte(grubCfg), 0o644); err != nil {
		s.fail(err)
		return
	}
	_ = os.WriteFile(filepath.Join(efiBootDst, "grub.cfg"), []byte(grubCfg), 0o644)
	// The block GRUB reads with load_env: space A is the good one, no trial running.
	if err := update.WriteEnv(filepath.Join(bootDst, "grub", "grubenv"), map[string]string{"slot": "A", "tries": "0"}); err != nil {
		s.fail(fmt.Errorf("grubenv: %w", err))
		return
	}

	s.setProgress("Copiando sistema y extensiones TCZ...", 72)
	tceSrc := filepath.Join(liveRoot, "aegis_tce")
	if _, err := os.Stat(tceSrc); err != nil {
		tceSrc = filepath.Join(liveRoot, "tce")
	}
	tceDst := filepath.Join(tceMnt, "tceA")
	optDst := filepath.Join(tceDst, "optional")
	_ = os.MkdirAll(optDst, 0o755)
	optFiles, err := copyDirHash(filepath.Join(tceSrc, "optional"), optDst, "optional")
	if err != nil {
		s.fail(fmt.Errorf("copy optional tcz: %w", err))
		return
	}
	slotFiles = append(slotFiles, optFiles...)
	onboot := []byte("aegis.tcz\n")
	_ = os.WriteFile(filepath.Join(tceDst, "onboot.lst"), onboot, 0o644)
	sum := sha256.Sum256(onboot)
	slotFiles = append(slotFiles, update.FileEntry{Path: "onboot.lst", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(onboot))})
	// slot.info is written last: a space without it is not a valid "previous version".
	siBytes, _ := json.MarshalIndent(update.SlotInfo{Version: s.slotVersion(liveRoot), Written: time.Now().UTC().Format(time.RFC3339), Files: slotFiles}, "", "  ")
	if err := os.WriteFile(filepath.Join(slotBoot, "slot.info"), siBytes, 0o644); err != nil {
		s.fail(fmt.Errorf("slot.info: %w", err))
		return
	}
	// Space B starts empty. aegisd (user tc) removes and rewrites it, so the data partition root belongs to tc too.
	_ = os.MkdirAll(filepath.Join(bootDst, "B"), 0o755)
	_ = os.MkdirAll(filepath.Join(tceMnt, "tceB"), 0o755)
	if _, err := os.Stat(filepath.Join(tceSrc, "mydata.tgz")); err == nil {
		_ = copyFile(filepath.Join(tceSrc, "mydata.tgz"), filepath.Join(tceDst, "mydata.tgz"))
	}

	s.setProgress("Configurando persistencia y ROMs...", 88)
	for _, d := range []string{
		filepath.Join(tceMnt, "arcade", "roms"),
		filepath.Join(tceMnt, "arcade", "bios"),
		filepath.Join(tceMnt, "arcade", "covers"),
		filepath.Join(tceMnt, "arcade", "meta"),
		filepath.Join(tceMnt, "arcade", "backdrops"),
		filepath.Join(tceMnt, "arcade", "saves"),
		filepath.Join(tceMnt, "arcade", "states"),
		filepath.Join(tceMnt, "browser_profile"),
		filepath.Join(tceMnt, "app_icons"),
		filepath.Join(tceMnt, "local_apps"),
	} {
		_ = os.MkdirAll(d, 0o755)
	}
	if copyArcade {
		arcSrc := filepath.Join(liveRoot, "arcade")
		if info, err := os.Stat(arcSrc); err == nil && info.IsDir() {
			_ = copyDirContents(arcSrc, filepath.Join(tceMnt, "arcade"))
		}
	}
	if out, err := runRoot("chown", "-R", "1001:50", tceDst, filepath.Join(tceMnt, "tceB"), filepath.Join(tceMnt, "arcade"), filepath.Join(tceMnt, "browser_profile"), filepath.Join(tceMnt, "app_icons"), filepath.Join(tceMnt, "local_apps")); err != nil {
		s.fail(fmt.Errorf("chown: %v (%s). Los archivos quedarian con otro dueno", err, strings.TrimSpace(out)))
		return
	}
	if out, err := runRoot("chown", "1001:50", tceMnt); err != nil {
		s.fail(fmt.Errorf("chown tce root: %v (%s)", err, strings.TrimSpace(out)))
		return
	}
	if out, err := runRoot("sync"); err != nil {
		s.fail(fmt.Errorf("sync: %v (%s). Los datos pueden no estar escritos en el disco", err, strings.TrimSpace(out)))
		return
	}
	// Unmount here (not only in the defers) so a failed flush is an error and not a silent "Done".
	if out, err := runRoot("umount", efiMnt); err != nil {
		s.fail(fmt.Errorf("umount efi: %v (%s)", err, strings.TrimSpace(out)))
		return
	}
	if out, err := runRoot("umount", tceMnt); err != nil {
		s.fail(fmt.Errorf("umount tce: %v (%s)", err, strings.TrimSpace(out)))
		return
	}

	s.mu.Lock()
	s.status.Active = false
	s.status.Done = true
	s.status.Percent = 100
	s.status.NewUUID = newUUID
	s.status.Step = "Instalacion completa - Retira el USB y reinicia"
	s.mu.Unlock()
}

// BuildInstalledGrubCfg formats the installed grub.cfg targeting newUUID cleanly.
func BuildInstalledGrubCfg(newUUID string, devSerial bool) string {
	devArg := ""
	if devSerial {
		devArg = " aegisdev"
	}
	return fmt.Sprintf(`set timeout=1
set default=0
insmod all_video
insmod efi_gop
insmod efi_uga
insmod gfxterm
set gfxmode=1280x720,1024x768,auto
terminal_output gfxterm
set gfxpayload=keep

menuentry "Aegis OS (Universal x86_64)" {
    linux /boot/vmlinuz64 quiet console=tty0 loglevel=3 waitusb=4:UUID=%s tce=UUID=%s%s
    initrd /boot/aegis_initrd.gz
}

menuentry "Aegis OS (modo seguro)" {
    linux /boot/vmlinuz64 quiet console=tty0 loglevel=3 waitusb=4:UUID=%s tce=UUID=%s aegis_safe=1%s
    initrd /boot/aegis_initrd.gz
}

menuentry "Aegis OS (Diagnostico / Consola)" {
    linux /boot/vmlinuz64 loglevel=7 waitusb=8:UUID=%s tce=UUID=%s aegispause%s
    initrd /boot/aegis_initrd.gz
}
`, newUUID, newUUID, devArg, newUUID, newUUID, devArg, newUUID, newUUID, devArg)
}

const sourceHint = " No se toco ningun disco. Reinicia el equipo, arranca desde el USB (en Ventoy elige aegis_os.iso; no arranques desde el disco duro) y vuelve a instalar."

// liveTceDir returns aegis_tce (or legacy tce) under liveRoot.
func liveTceDir(liveRoot string) string {
	d := filepath.Join(liveRoot, "aegis_tce")
	if _, err := os.Stat(d); err != nil {
		d = filepath.Join(liveRoot, "tce")
	}
	return d
}

// CheckLiveSource verifies the live media holds everything needed to install.
// It writes nothing. Call it before touching the target disk.
func CheckLiveSource(liveRoot string) error {
	for _, rel := range []string{"boot/vmlinuz64", "boot/aegis_initrd.gz"} {
		p := filepath.Join(liveRoot, filepath.FromSlash(rel))
		st, err := os.Stat(p)
		if err != nil || st.IsDir() || st.Size() == 0 {
			return fmt.Errorf("fuente_incompleta: falta %s en %s.%s", rel, liveRoot, sourceHint)
		}
	}
	opt := filepath.Join(liveTceDir(liveRoot), "optional")
	ents, err := os.ReadDir(opt)
	n := 0
	for _, e := range ents {
		// Tolerate ISO9660 names without Rock Ridge: upper case and a ";1" version suffix.
		if strings.HasSuffix(strings.TrimSuffix(strings.ToLower(e.Name()), ";1"), ".tcz") {
			n++
		}
	}
	if err != nil || n == 0 {
		return fmt.Errorf("fuente_incompleta: faltan las extensiones .tcz en %s.%s", opt, sourceHint)
	}
	return nil
}

// mountedDeviceAt returns the device mounted exactly at path in /proc/mounts text, or "".
func mountedDeviceAt(mounts, path string) string {
	path = filepath.Clean(path)
	dev := ""
	for _, ln := range strings.Split(mounts, "\n") {
		f := strings.Fields(ln)
		if len(f) >= 2 && filepath.Clean(f[1]) == path {
			dev = f[0] // last mount wins
		}
	}
	return dev
}

// checkSourceNotOnTarget refuses a target disk that holds the live source.
// When the source disk cannot be resolved (Ventoy/dm without slaves), every removable disk is refused.
func checkSourceNotOnTarget(liveRoot, targetDev, bootDev string, removable bool) error {
	target := BaseDiskOf(targetDev)
	unknown := isUnknownSource(bootDev)
	if bootDev != "" && !unknown && BaseDiskOf(bootDev) == target {
		return fmt.Errorf("destino_es_el_medio_live: %s es el disco desde el que arrancaste.%s", targetDev, sourceHint)
	}
	if raw, err := os.ReadFile("/proc/mounts"); err == nil {
		if dev := mountedDeviceAt(string(raw), liveRoot); strings.HasPrefix(dev, "/dev/") && !strings.HasPrefix(dev, "/dev/loop") {
			if r, ok := resolveDevice(dev, sysBlockDir); !ok {
				unknown = true
			} else if BaseDiskOf(r) == target {
				return fmt.Errorf("destino_es_el_medio_live: %s contiene la fuente (%s en %s).%s", targetDev, dev, liveRoot, sourceHint)
			}
		}
	}
	if unknown && removable {
		return fmt.Errorf("origen_desconocido: no se pudo saber en que disco esta el medio de arranque (Ventoy), asi que %s (disco extraible) no es seguro como destino. Elige un disco interno.%s", targetDev, sourceHint)
	}
	return nil
}

// stageLiveFiles copies kernel and initrd into a temp dir (RAM on the live system) and returns it.
func stageLiveFiles(liveRoot string) (string, error) {
	if err := CheckLiveSource(liveRoot); err != nil {
		return "", err
	}
	need := stageSize(liveRoot)
	base, err := pickStageBase(need)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(base, "aegis_stage")
	if err != nil {
		return "", fmt.Errorf("sin_espacio_temporal: %v. No se toco ningun disco", err)
	}
	for _, name := range []string{"vmlinuz64", "aegis_initrd.gz"} {
		if err := copyFile(filepath.Join(liveRoot, "boot", name), filepath.Join(dir, name)); err != nil {
			_ = os.RemoveAll(dir)
			return "", fmt.Errorf("no_se_pudo_leer_%s: %v.%s", name, err, sourceHint)
		}
	}
	return dir, nil
}

// kernelNotInformed: parted wrote the table but the kernel kept the old one ("unable to inform the kernel").
// That is not fatal: the code below rereads the table and waits for the new partitions.
func kernelNotInformed(out string) bool {
	return strings.Contains(out, "unable to inform the kernel") || strings.Contains(out, "have been written")
}

// stageMargin is the free space kept on top of the staged files (kernel + initrd), so the stage never fills the disk or RAM.
const stageMargin = 64 << 20

// stageDirs are the places to stage kernel+initrd, in order: AEGIS_STAGE_DIR (a data partition, if the image sets it),
// then the temp dir (RAM on the live system). The kernel+initrd of the ISO weigh about 100 MB in total.
func stageDirs() []string {
	var d []string
	if v := os.Getenv("AEGIS_STAGE_DIR"); v != "" {
		d = append(d, v)
	}
	return append(d, os.TempDir())
}

// stageSize is the size of the files that stageLiveFiles copies (0 when unknown).
func stageSize(liveRoot string) uint64 {
	var n uint64
	for _, name := range []string{"vmlinuz64", "aegis_initrd.gz"} {
		if fi, err := os.Stat(filepath.Join(liveRoot, "boot", name)); err == nil {
			n += uint64(fi.Size())
		}
	}
	return n
}

// pickStageBase returns the first stage dir with room for need+stageMargin, or a clear error (no disk touched yet).
func pickStageBase(need uint64) (string, error) {
	var last string
	for _, d := range stageDirs() {
		if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
			continue
		}
		free, err := freeBytes(d)
		if err != nil {
			continue
		}
		if free >= need+stageMargin {
			return d, nil
		}
		last = fmt.Sprintf("%s tiene %d MB libres y hacen falta %d MB", d, free>>20, (need+stageMargin)>>20)
	}
	if last == "" {
		last = "no hay un directorio temporal usable"
	}
	return "", fmt.Errorf("sin_espacio_temporal: %s. No se toco ningun disco", last)
}

// wipeDisk clears old signatures (an older Aegis install, GPT, filesystems). Best effort: every step may be missing.
func wipeDisk(targetDev string) {
	for _, m := range partitionGlob(targetDev) {
		_, _ = runRoot("wipefs", "-a", "-f", m)
	}
	_, _ = runRoot("wipefs", "-a", "-f", targetDev)
	_, _ = runRoot("sgdisk", "-Z", targetDev)
	_, _ = runRoot("dd", "if=/dev/zero", "of="+targetDev, "bs=1M", "count=4", "conv=fsync")
}

func newRandomUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Deadlines for external commands (C10): a hung tool must not freeze the installer forever.
const (
	defaultExecTimeout = 2 * time.Minute
	slowExecTimeout    = 10 * time.Minute // formatting, grub-install, wiping and tce-load can take a while on old disks
)

// execTimeout picks the deadline for bin.
func execTimeout(bin string) time.Duration {
	switch bin {
	case "mkfs.ext4", "mkfs.vfat", "grub-install", "dd", "wipefs", "sgdisk", "tce-load", "parted", "sync", "chown", "umount", "mount":
		return slowExecTimeout
	}
	return defaultExecTimeout
}

// runWithTimeout runs bin and kills it when d expires. The error then starts with "timeout:".
func runWithTimeout(d time.Duration, bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	// M-3: with sudo the child keeps the output pipe open after sudo dies. WaitDelay frees us anyway,
	// and on Linux the whole process group is killed (see proc_linux.go).
	cmd.WaitDelay = 5 * time.Second
	killGroupOnCancel(cmd)
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return string(out), fmt.Errorf("timeout: %s no termino en %s", bin, d)
	}
	return string(out), err
}

func runRoot(bin string, args ...string) (string, error) {
	d := execTimeout(bin)
	if os.Geteuid() == 0 {
		return runWithTimeout(d, bin, args...)
	}
	return runWithTimeout(d, "sudo", append([]string{bin}, args...)...)
}

func ensureInstallerTools() error {
	for _, req := range []string{"parted", "mkfs.vfat", "mkfs.ext4", "grub-install"} {
		if _, err := exec.LookPath(req); err == nil {
			continue
		}
		if tceLoad, err := exec.LookPath("tce-load"); err == nil {
			_, _ = runWithTimeout(slowExecTimeout, "su", "-", "tc", "-c", "tce-load -i parted dosfstools e2fsprogs grub2-multi")
			_ = tceLoad
			break
		}
	}
	for _, req := range []string{"parted", "mkfs.vfat", "mkfs.ext4", "grub-install"} {
		if _, err := exec.LookPath(req); err != nil {
			return fmt.Errorf("missing_tool_%s", req)
		}
	}
	return nil
}

// partitionGlob lists the partitions of diskDev only (sda1, nvme0n1p2), never another disk such as sdaa.
func partitionGlob(diskDev string) []string {
	pat := diskDev + "[0-9]*"
	if b := filepath.Base(diskDev); b != "" && b[len(b)-1] >= '0' && b[len(b)-1] <= '9' {
		pat = diskDev + "p[0-9]*"
	}
	m, _ := filepath.Glob(pat)
	return m
}

func unmountDevicePartitions(targetDev string) error {
	for _, m := range append(partitionGlob(targetDev), targetDev) {
		_, _ = runRoot("umount", m)
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// copyFileHash copies src to dst and returns the manifest entry (SHA-256 of what was read).
func copyFileHash(src, dst, rel string) (update.FileEntry, error) {
	in, err := os.Open(src)
	if err != nil {
		return update.FileEntry{}, err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return update.FileEntry{}, err
	}
	out, err := os.Create(dst)
	if err != nil {
		return update.FileEntry{}, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), in)
	if err != nil {
		_ = out.Close()
		return update.FileEntry{}, err
	}
	if err := out.Close(); err != nil {
		return update.FileEntry{}, err
	}
	return update.FileEntry{Path: rel, SHA256: hex.EncodeToString(h.Sum(nil)), Size: n}, nil
}

// copyDirHash copies srcDir into dstDir (like copyDirContents) and lists every regular file as relPrefix/<name>.
func copyDirHash(srcDir, dstDir, relPrefix string) ([]update.FileEntry, error) {
	var out []update.FileEntry
	err := filepath.WalkDir(srcDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil || rel == "." {
			return err
		}
		target := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		real := path
		if d.Type()&os.ModeSymlink != 0 {
			r, rerr := filepath.EvalSymlinks(path)
			if rerr != nil {
				return nil
			}
			real = r
		}
		fe, err := copyFileHash(real, target, relPrefix+"/"+filepath.ToSlash(rel))
		if err == nil {
			out = append(out, fe)
		}
		return err
	})
	return out, err
}

func (s *Service) slotVersion(liveRoot string) string {
	if s.Version != "" {
		return s.Version
	}
	return installedVersion(liveRoot)
}

// installedVersion reads the version of the live media (aegis_tce/VERSION or boot/VERSION), or "instalado" when it has none.
func installedVersion(liveRoot string) string {
	for _, p := range []string{filepath.Join(liveRoot, "aegis_tce", "VERSION"), filepath.Join(liveRoot, "boot", "VERSION"), filepath.Join(liveRoot, "VERSION")} {
		if b, err := os.ReadFile(p); err == nil {
			if v := strings.TrimSpace(string(b)); v != "" && len(v) < 40 {
				return v
			}
		}
	}
	return "instalado"
}

func copyDirContents(srcDir, dstDir string) error {
	return filepath.WalkDir(srcDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil || rel == "." {
			return err
		}
		target := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			realSrc, rerr := filepath.EvalSymlinks(path)
			if rerr == nil {
				return copyFile(realSrc, target)
			}
			return nil
		}
		return copyFile(path, target)
	})
}
