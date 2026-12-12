package arcade

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"aegis/internal/state"
)

// USBScanResult summarizes ROMs and BIOS files found on attached USB volumes.
type USBScanResult struct {
	RomCount    int    `json:"rom_count"`
	BiosCount   int    `json:"bios_count"`
	VolumeLabel string `json:"volume_label"`
}

var knownBiosFiles = map[string]bool{
	"neogeo.zip": true, "pgm.zip": true, "naomi.zip": true, "awbios.zip": true,
	"disksys.rom": true, "dc_boot.bin": true, "dc_flash.bin": true, "lynxboot.img": true,
	"scph5500.bin": true, "scph5501.bin": true, "scph5502.bin": true,
	"scph1001.bin": true, "scph7502.bin": true,
	"syscard3.pce":  true,
	"bios_cd_u.bin": true, "bios_cd_e.bin": true, "bios_cd_j.bin": true,
}

// usbVolumePatterns lists where removable volumes show up. SD cards (mmcblk), NVMe and desktop auto-mounts
// are included, but those need a check that they are not the running system disk.
var usbVolumePatterns = []string{"/mnt/sd[b-z]*", "/media/*", "/mnt/mmcblk*", "/mnt/nvme*", "/run/media/*/*"}

var systemOnlyPatterns = map[string]bool{"/mnt/mmcblk*": true, "/mnt/nvme*": true}

// looksLikeSystemDisk is true for a mount that holds the Tiny Core / Aegis system (tce or aegis_tce folders).
func looksLikeSystemDisk(mnt string) bool {
	for _, marker := range []string{"tce", "aegis_tce", "boot/grub"} {
		if info, err := os.Stat(filepath.Join(mnt, marker)); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

// DefaultUSBVolumes discovers mounted removable drives (see usbVolumePatterns).
func DefaultUSBVolumes() []string {
	var vols []string
	seen := make(map[string]bool)
	for _, pat := range usbVolumePatterns {
		matches, _ := filepath.Glob(pat)
		for _, m := range matches {
			if systemOnlyPatterns[pat] && looksLikeSystemDisk(m) {
				continue
			}
			info, err := os.Stat(m)
			if err != nil || !info.IsDir() {
				continue
			}
			// Must contain mount contents (or Arcade/roms dirs)
			entries, err := os.ReadDir(m)
			if err != nil || len(entries) == 0 {
				continue
			}
			if !seen[m] {
				seen[m] = true
				vols = append(vols, m)
			}
		}
	}
	return vols
}

// ScanUSB inspects volumes (or DefaultUSBVolumes when nil) for importable ROMs and BIOS files.
func ScanUSB(volumes []string) USBScanResult {
	if volumes == nil {
		volumes = DefaultUSBVolumes()
	}
	var res USBScanResult
	for _, vol := range volumes {
		if res.VolumeLabel == "" {
			res.VolumeLabel = filepath.Base(vol)
		}
		for _, spec := range SystemsOrder {
			for _, sub := range []string{filepath.Join(vol, "Arcade", "roms", spec.Key), filepath.Join(vol, "roms", spec.Key)} {
				entries, err := os.ReadDir(sub)
				if err != nil {
					continue
				}
				for _, e := range entries {
					if !e.IsDir() {
						res.RomCount++
					}
				}
			}
		}
		for _, bdir := range []string{filepath.Join(vol, "Arcade", "bios"), filepath.Join(vol, "bios"), vol} {
			entries, err := os.ReadDir(bdir)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if !e.IsDir() && knownBiosFiles[strings.ToLower(e.Name())] {
					res.BiosCount++
				}
			}
		}
	}
	return res
}

// ImportFromUSB copies new ROMs, covers, and BIOS files from USB volumes into repo and returns the copied count.
func ImportFromUSB(repo *Repository, volumes []string) int {
	return ImportFromUSBReport(repo, volumes).Copied
}

// USBImportReport summarizes one ImportFromUSBReport run, including every copy that failed.
type USBImportReport struct {
	Copied int      `json:"copied"`
	Failed int      `json:"failed"`
	Errors []string `json:"errors,omitempty"`
	// Warnings lists firmware files that were copied but look wrong (bad checksum, broken zip).
	Warnings []string `json:"warnings,omitempty"`
}

const maxReportErrors = 50

// addBiosTree installs the firmware under dir (sub-folders such as dc/ and fbneo/ included) and folds the result in.
func (r *USBImportReport) addBiosTree(repo *Repository, dir string) {
	t := repo.ImportBiosTree(dir, false)
	r.Copied += t.Copied
	r.Failed += t.Failed
	for _, e := range t.Errors {
		if len(r.Errors) < maxReportErrors {
			r.Errors = append(r.Errors, e)
		}
	}
	for _, w := range t.Warnings {
		if len(r.Warnings) < maxReportErrors {
			r.Warnings = append(r.Warnings, w)
		}
	}
}

func (r *USBImportReport) fail(src string, err error) {
	r.Failed++
	if len(r.Errors) < maxReportErrors {
		r.Errors = append(r.Errors, filepath.Base(src)+": "+err.Error())
	}
}

func (r *USBImportReport) copy(src, dst string) bool {
	ok, err := copyFile(src, dst)
	if err != nil {
		r.fail(src, err)
		return false
	}
	if ok {
		r.Copied++
	}
	return ok
}

// ImportFromUSBReport is ImportFromUSB with a full report of copies and failures.
func ImportFromUSBReport(repo *Repository, volumes []string) USBImportReport {
	var rep USBImportReport
	if volumes == nil {
		volumes = DefaultUSBVolumes()
	}
	if err := os.MkdirAll(repo.BiosDir(), 0o755); err != nil {
		rep.fail(repo.BiosDir(), err)
	}

	for _, vol := range volumes {
		for _, spec := range SystemsOrder {
			dstDir := filepath.Join(repo.RomsDir(), spec.Key)
			for _, srcDir := range []string{filepath.Join(vol, "Arcade", "roms", spec.Key), filepath.Join(vol, "roms", spec.Key)} {
				entries, err := os.ReadDir(srcDir)
				if err != nil {
					continue
				}
				_ = os.MkdirAll(dstDir, 0o755)
				for _, e := range entries {
					if e.IsDir() {
						continue
					}
					srcPath := filepath.Join(srcDir, e.Name())
					low := strings.ToLower(e.Name())
					if knownBiosFiles[low] {
						res, berr := repo.InstallBios(srcPath, "")
						if berr != nil {
							rep.fail(srcPath, berr)
						} else if res.Copied {
							rep.Copied++
						}
						if res.Warning != "" && len(rep.Warnings) < maxReportErrors {
							rep.Warnings = append(rep.Warnings, res.Warning)
						}
						continue
					}
					rep.copy(srcPath, filepath.Join(dstDir, e.Name()))
				}
			}

			covSrc := filepath.Join(vol, "Arcade", "covers", spec.Key)
			if entries, err := os.ReadDir(covSrc); err == nil {
				covDst := filepath.Join(repo.CoversDir(), spec.Key)
				_ = os.MkdirAll(covDst, 0o755)
				for _, ce := range entries {
					if !ce.IsDir() {
						rep.copy(filepath.Join(covSrc, ce.Name()), filepath.Join(covDst, ce.Name()))
					}
				}
			}
		}

		for _, bdir := range []string{filepath.Join(vol, "Arcade", "bios"), filepath.Join(vol, "bios")} {
			rep.addBiosTree(repo, bdir)
		}
		// Loose firmware files in the volume root (no sub-folders, so a whole disk is not scanned).
		if entries, err := os.ReadDir(vol); err == nil {
			for _, e := range entries {
				if e.IsDir() || !knownBiosFiles[strings.ToLower(e.Name())] {
					continue
				}
				res, berr := repo.InstallBios(filepath.Join(vol, e.Name()), "")
				if berr != nil {
					rep.fail(e.Name(), berr)
				} else if res.Copied {
					rep.Copied++
				}
				if res.Warning != "" && len(rep.Warnings) < maxReportErrors {
					rep.Warnings = append(rep.Warnings, res.Warning)
				}
			}
		}
	}
	if len(volumes) > 0 {
		repo.InvalidateCache()
	}
	return rep
}

var (
	usbCacheMu sync.Mutex
	usbCached  USBScanResult
	usbCacheAt time.Time
)

// CachedScanUSB returns the cached USB ROM/BIOS count refreshed at most every ttl.
func CachedScanUSB(ttl time.Duration) USBScanResult {
	usbCacheMu.Lock()
	defer usbCacheMu.Unlock()
	if !usbCacheAt.IsZero() && (ttl <= 0 || time.Since(usbCacheAt) < ttl) {
		return usbCached
	}
	usbCached = ScanUSB(DefaultUSBVolumes())
	usbCacheAt = time.Now()
	return usbCached
}

// copyIfDifferent copies src to dst when dst is missing or differs in size or content.
// It returns false both when nothing was needed and when the copy failed; use copyFile to tell them apart.
func copyIfDifferent(src, dst string) bool {
	copied, _ := copyFile(src, dst)
	return copied
}

// copyFile copies src to dst. copied is true when a new file was written. A nil error with copied=false
// means dst already held the same bytes. Any failure (open, create, write, disk full, rename) is returned.
func copyFile(src, dst string) (copied bool, err error) {
	sInfo, err := os.Stat(src)
	if err != nil {
		return false, err
	}
	if dInfo, derr := os.Stat(dst); derr == nil && dInfo.Size() == sInfo.Size() {
		if sameFileTimes(sInfo.ModTime(), dInfo.ModTime()) {
			return false, nil
		}
		// Same size but another date: only skip when the bytes really match.
		if same, _ := sameContent(src, dst); same {
			_ = os.Chtimes(dst, sInfo.ModTime(), sInfo.ModTime())
			return false, nil
		}
	}
	in, err := os.Open(src)
	if err != nil {
		return false, err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false, err
	}
	// Say "no room" before the copy starts, not as a raw write error half way.
	if err := state.CheckSpace(filepath.Dir(dst), sInfo.Size()); err != nil {
		return false, err
	}
	tmp := dst + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return false, err
	}
	_, err = io.Copy(out, in)
	closeErr := out.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(tmp)
		if se := state.DiskFullError(err, filepath.Base(dst)); se != nil {
			return false, se
		}
		return false, err
	}
	if err := renameRetry(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return false, err
	}
	_ = os.Chtimes(dst, sInfo.ModTime(), sInfo.ModTime())
	return true, nil
}
