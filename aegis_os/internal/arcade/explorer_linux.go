//go:build linux

package arcade

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func freeMBForPath(p string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(p, &st); err != nil {
		return 0
	}
	return (int64(st.Bavail) * int64(st.Bsize)) / (1024 * 1024)
}

func runMountPriv(args ...string) error {
	if os.Geteuid() == 0 {
		return runCmd(mountTimeout, "mount", args...)
	}
	return runCmd(mountTimeout, "sudo", append([]string{"mount"}, args...)...)
}

type procMountInfo struct {
	Device string
	Point  string
	FSType string
	RO     bool
}

func readProcMounts() map[string]procMountInfo {
	out := make(map[string]procMountInfo)
	raw, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || !strings.HasPrefix(f[0], "/dev/") {
			continue
		}
		ro := false
		for _, opt := range strings.Split(f[3], ",") {
			if opt == "ro" {
				ro = true
			}
		}
		out[f[0]] = procMountInfo{Device: f[0], Point: f[1], FSType: f[2], RO: ro}
	}
	return out
}

func readBlkidKV(dev string) (label, fsType string) {
	out, err := outputCmd(blkidTimeout, "blkid", dev)
	if err != nil {
		if os.Geteuid() != 0 {
			out, err = outputCmd(blkidTimeout, "sudo", "blkid", dev)
		}
	}
	if err != nil {
		return "", ""
	}
	line := string(out)
	extract := func(key string) string {
		pat := key + `="`
		idx := strings.Index(line, pat)
		if idx < 0 {
			return ""
		}
		rest := line[idx+len(pat):]
		end := strings.IndexByte(rest, '"')
		if end < 0 {
			return ""
		}
		return rest[:end]
	}
	return extract("LABEL"), extract("TYPE")
}

func readPartBytes(sysPartDir string) uint64 {
	b, err := os.ReadFile(filepath.Join(sysPartDir, "size"))
	if err != nil {
		return 0
	}
	sectors, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	if err != nil {
		return 0
	}
	return sectors * 512
}

func formatSizeGB(b uint64) string {
	gb := float64(b) / (1024.0 * 1024.0 * 1024.0)
	if gb >= 1.0 {
		return fmt.Sprintf("%.1f GB", gb)
	}
	mb := float64(b) / (1024.0 * 1024.0)
	return fmt.Sprintf("%.0f MB", mb)
}

func ensureWritableDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err == nil {
		probe := filepath.Join(dir, ".aegis_wtest")
		if os.WriteFile(probe, []byte("1"), 0o644) == nil {
			_ = os.Remove(probe)
			return nil
		}
	}
	if os.Geteuid() == 0 {
		return os.MkdirAll(dir, 0o755)
	}
	_ = runCmd(miscTimeout, "sudo", "mkdir", "-p", dir)
	uid := strconv.Itoa(os.Getuid())
	gid := strconv.Itoa(os.Getgid())
	rootArcade := dir
	if filepath.Base(dir) == "roms" {
		rootArcade = filepath.Dir(dir)
	}
	if err := runCmd(miscTimeout, "sudo", "chown", "-R", uid+":"+gid, rootArcade); err != nil {
		return err
	}
	return os.MkdirAll(dir, 0o755)
}

func mountPartitionSafe(dev, mnt, fsType string, rw bool) error {
	if err := os.MkdirAll(mnt, 0o755); err != nil && os.Geteuid() != 0 {
		_ = runCmd(miscTimeout, "sudo", "mkdir", "-p", mnt)
	}
	_ = runCmd(miscTimeout, "modprobe", "-a", "exfat", "ntfs3")
	modeOpt := "ro"
	if rw {
		modeOpt = "rw"
	}
	uidOpt := modeOpt + ",uid=" + strconv.Itoa(os.Getuid()) + ",gid=" + strconv.Itoa(os.Getgid())
	tryMount := func(cand string) error {
		if cand == "vfat" || cand == "exfat" || cand == "ntfs3" {
			if err := runMountPriv("-t", cand, "-o", uidOpt, dev, mnt); err == nil {
				return nil
			}
		}
		if cand != "" {
			return runMountPriv("-t", cand, "-o", modeOpt, dev, mnt)
		}
		return runMountPriv("-o", modeOpt, dev, mnt)
	}
	if fsType != "" {
		if err := tryMount(fsType); err == nil {
			return nil
		}
	}
	for _, cand := range []string{"", "exfat", "ntfs3", "vfat", "ext4"} {
		if err := tryMount(cand); err == nil {
			return nil
		}
	}
	return fmt.Errorf("no se pudo montar %s", dev)
}

func discoverLinuxBlockVolumes(primaryBase string) []StorageVolume {
	var vols []StorageVolume
	mounts := readProcMounts()
	primaryDev := ""
	if primaryBase != "" {
		for dev, m := range mounts {
			if m.Point != "/" && strings.HasPrefix(primaryBase, m.Point) {
				primaryDev = dev
				break
			}
		}
	}
	disks, err := os.ReadDir("/sys/block")
	if err != nil {
		return vols
	}
	for _, d := range disks {
		dname := d.Name()
		if strings.HasPrefix(dname, "loop") || strings.HasPrefix(dname, "ram") || strings.HasPrefix(dname, "sr") {
			continue
		}
		dpath := filepath.Join("/sys/block", dname)
		remBytes, _ := os.ReadFile(filepath.Join(dpath, "removable"))
		removable := strings.TrimSpace(string(remBytes)) == "1"

		subEntries, _ := os.ReadDir(dpath)
		var partNames []string
		for _, se := range subEntries {
			if strings.HasPrefix(se.Name(), dname) && se.Name() != dname {
				partNames = append(partNames, se.Name())
			}
		}
		if len(partNames) == 0 {
			partNames = []string{dname}
		}
		for _, pname := range partNames {
			dev := "/dev/" + pname
			if dev == primaryDev {
				continue
			}
			pSys := filepath.Join(dpath, pname)
			if pname == dname {
				pSys = dpath
			}
			sz := readPartBytes(pSys)
			if sz < 64*1024*1024 {
				continue
			}
			mInfo, mounted := mounts[dev]
			label, fsType := readBlkidKV(dev)
			if fsType == "" && mounted {
				fsType = mInfo.FSType
			}
			if strings.EqualFold(label, "AEGIS_EFI") || fsType == "swap" || fsType == "squashfs" {
				continue
			}
			mntPoint := mInfo.Point
			ro := mInfo.RO
			if !mounted {
				candMnt := filepath.Join("/mnt/aegis_disks", pname)
				if err := mountPartitionSafe(dev, candMnt, fsType, false); err == nil {
					mntPoint = candMnt
					ro = true
				} else {
					continue
				}
			}
			if mntPoint == "" || mntPoint == "/" {
				continue
			}
			if label == "" {
				label = pname
			}
			vols = append(vols, StorageVolume{
				ID:         pname,
				Device:     dev,
				MountPoint: mntPoint,
				Label:      label,
				FSType:     fsType,
				SizeLabel:  formatSizeGB(sz),
				FreeMB:     freeMBForPath(mntPoint),
				Removable:  removable,
				ReadOnly:   ro,
				IsPrimary:  false,
			})
		}
	}
	return vols
}

func ensureMountRW(vol StorageVolume) error {
	if !vol.ReadOnly {
		return nil
	}
	if err := runMountPriv("-o", "remount,rw", vol.MountPoint); err == nil {
		return nil
	}
	// BusyBox umount + remount rw fallback
	if vol.Device != "" {
		if os.Geteuid() == 0 {
			_ = runCmd(umountTimeout, "umount", vol.MountPoint)
		} else {
			_ = runCmd(umountTimeout, "sudo", "umount", vol.MountPoint)
		}
		return mountPartitionSafe(vol.Device, vol.MountPoint, vol.FSType, true)
	}
	return nil
}

// EnsureExtraDisksMounted remounts persisted extra_arcade_dirs partitions under /mnt/aegis_disks/<part> at boot.
func EnsureExtraDisksMounted(dirs []string) {
	mounts := readProcMounts()
	for _, dir := range dirs {
		clean := filepath.Clean(strings.TrimSpace(dir))
		if !strings.HasPrefix(clean, "/mnt/aegis_disks/") {
			continue
		}
		rest := strings.TrimPrefix(clean, "/mnt/aegis_disks/")
		part := strings.SplitN(rest, "/", 2)[0]
		if part == "" {
			continue
		}
		mnt := filepath.Join("/mnt/aegis_disks", part)
		dev := "/dev/" + part
		already := false
		for _, m := range mounts {
			if m.Point == mnt {
				already = true
				break
			}
		}
		if !already {
			if _, err := os.Stat(dev); err == nil {
				_, fsType := readBlkidKV(dev)
				_ = mountPartitionSafe(dev, mnt, fsType, true)
			}
		}
	}
}

func umountSafe(mnt string) {
	if os.Geteuid() == 0 {
		if runCmd(umountTimeout, "umount", mnt) != nil {
			_ = runCmd(umountTimeout, "umount", "-l", mnt)
		}
		return
	}
	if runCmd(umountTimeout, "sudo", "umount", mnt) != nil {
		_ = runCmd(umountTimeout, "sudo", "umount", "-l", mnt)
	}
}

func mountPartitionOffsetSafe(imgPath, mnt string, offsetBytes uint64, fsHint string) error {
	if err := os.MkdirAll(mnt, 0o755); err != nil && os.Geteuid() != 0 {
		_ = runCmd(miscTimeout, "sudo", "mkdir", "-p", mnt)
	}
	_ = runCmd(miscTimeout, "modprobe", "-a", "loop", "exfat", "ntfs3")
	opts := "ro,loop"
	if offsetBytes > 0 {
		opts = fmt.Sprintf("ro,loop,offset=%d", offsetBytes)
	}
	tryMount := func(fsType string) error {
		if fsType != "" {
			return runMountPriv("-t", fsType, "-o", opts, imgPath, mnt)
		}
		return runMountPriv("-o", opts, imgPath, mnt)
	}
	if fsHint != "" {
		if err := tryMount(fsHint); err == nil {
			return nil
		}
	}
	for _, cand := range []string{"", "ext4", "vfat", "exfat", "ntfs3"} {
		if err := tryMount(cand); err == nil {
			return nil
		}
	}
	return fmt.Errorf("no se pudo montar particion offset=%d de %s", offsetBytes, filepath.Base(imgPath))
}

func importDiskImage(imgPath, destRomsRoot string, scanDir func(dir string)) error {
	rawPath := imgPath
	if strings.HasSuffix(strings.ToLower(imgPath), ".img.gz") {
		tmpRaw, cleanup, err := decompressGzipToTemp(imgPath, destRomsRoot)
		if err != nil {
			return err
		}
		defer cleanup()
		rawPath = tmpRaw
	}

	parts, err := parseDiskImagePartitions(rawPath)
	if err != nil {
		return err
	}

	mountedAny := false
	for _, part := range parts {
		mntDir, merr := os.MkdirTemp("", "aegis_img_mnt_")
		if merr != nil {
			continue
		}
		func() {
			defer os.RemoveAll(mntDir)
			if err := mountPartitionOffsetSafe(rawPath, mntDir, part.OffsetBytes, part.TypeHint); err != nil {
				return
			}
			defer umountSafe(mntDir)
			mountedAny = true
			for _, root := range collectImageRomRoots(mntDir) {
				scanDir(root)
			}
		}()
	}
	if mountedAny {
		return nil
	}

	// Fallback to 7zz if loop mount is unavailable
	tmpDir, err := pickWorkDir(destRomsRoot, fileSizeMB(rawPath)+64, workDirPrefix)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)
	if err := extractSevenZipArchive(rawPath, tmpDir); err != nil {
		return fmt.Errorf("img_mount_and_7zz_failed: %w", err)
	}
	for _, root := range collectImageRomRoots(tmpDir) {
		scanDir(root)
	}
	return nil
}
