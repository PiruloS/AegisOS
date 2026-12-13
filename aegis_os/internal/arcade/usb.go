package arcade

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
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

// ScanUSB inspects volumes (or DefaultUSBVolumes when nil) for importable ROMs and BIOS files. It counts by file
// name only (no MD5) so the status page stays cheap; the import also finds renamed firmware.
func ScanUSB(volumes []string) USBScanResult {
	if volumes == nil {
		volumes = DefaultUSBVolumes()
	}
	var res USBScanResult
	for _, vol := range volumes {
		if res.VolumeLabel == "" {
			res.VolumeLabel = filepath.Base(vol)
		}
		p := planVolume(vol, false)
		res.RomCount += p.romTotal()
		res.BiosCount += p.biosTotal()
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
	// BiosFound / RomsFound count what the scan recognised (also what was already installed); Where lists the
	// folders that held most of it; Summary is the line for the TV toast.
	BiosFound int      `json:"bios_found"`
	RomsFound int      `json:"roms_found"`
	Where     []string `json:"where,omitempty"`
	Summary   string   `json:"summary,omitempty"`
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
	if errors.Is(err, ErrImportCanceled) {
		return
	}
	progErr(filepath.Base(src), err)
	r.Failed++
	if len(r.Errors) < maxReportErrors {
		r.Errors = append(r.Errors, filepath.Base(src)+": "+err.Error())
	}
}

func (r *USBImportReport) copy(src, dst string) bool {
	progPhase("", src)
	defer progFileDonePath(src)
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
// It scans each whole volume (see usbscan.go): firmware by name or MD5 in any folder, games under any
// recognised console folder.
func ImportFromUSBReport(repo *Repository, volumes []string) USBImportReport {
	var rep USBImportReport
	run, berr := beginImport("usb")
	if berr != nil {
		rep.fail("usb", berr)
		return rep
	}
	defer run.end()
	if volumes == nil {
		volumes = DefaultUSBVolumes()
	}
	if err := os.MkdirAll(repo.BiosDir(), 0o755); err != nil {
		rep.fail(repo.BiosDir(), err)
	}
	// Pass 1: scan every volume (nothing is copied) so the totals are known before the first copy.
	plans := make([]*usbPlan, len(volumes))
	for i, vol := range volumes {
		if run.canceled.Load() {
			break
		}
		p := planVolume(vol, true)
		plans[i] = p
		var bytes int64
		for _, b := range p.Bios {
			bytes += fileSizeBytes(b.Src)
		}
		for _, r := range p.Roms {
			bytes += fileSizeBytes(r.Src)
		}
		run.addTotal(int64(len(p.Bios)+len(p.Roms)+p.MachinesFiles), bytes)
		for _, spec := range SystemsOrder {
			if entries, err := os.ReadDir(filepath.Join(vol, "Arcade", "covers", spec.Key)); err == nil {
				for _, ce := range entries {
					if !ce.IsDir() {
						run.addTotal(1, 0)
					}
				}
			}
		}
	}
	where := map[string]int{}
	for i, vol := range volumes {
		p := plans[i]
		if p == nil || run.canceled.Load() {
			break
		}
		rep.BiosFound += p.biosTotal()
		rep.RomsFound += p.romTotal()
		run.setPhase("bios", "")
		for _, b := range p.Bios {
			if run.canceled.Load() {
				break
			}
			where[relDir(vol, b.Src)]++
			progPhase("bios", b.Src)
			res, berr := repo.InstallBiosAs(b.Src, b.Hint, b.As)
			progFileDonePath(b.Src)
			if berr != nil {
				rep.fail(b.Src, berr)
				continue
			}
			if res.Copied {
				rep.Copied++
			}
			if res.Warning != "" && len(rep.Warnings) < maxReportErrors {
				rep.Warnings = append(rep.Warnings, res.Warning)
			}
		}
		if p.Machines != "" {
			where[relDir(vol, p.Machines)]++
			c, f := repo.copyBiosFolder(p.Machines, filepath.Join(repo.BiosDir(), "Machines"))
			rep.Copied += c
			run.filesDone.Add(int64(p.MachinesFiles))
			for _, e := range f {
				rep.Failed++
				progErr("Machines", errors.New(e))
				if len(rep.Errors) < maxReportErrors {
					rep.Errors = append(rep.Errors, e)
				}
			}
		}
		run.setPhase("copiando", "")
		for _, r := range p.Roms {
			if run.canceled.Load() {
				break
			}
			if !r.Meta {
				where[relDir(vol, r.Src)]++
			}
			dstDir := filepath.Join(repo.RomsDir(), r.Sys)
			rep.copy(r.Src, filepath.Join(dstDir, filepath.Base(r.Src)))
		}
		run.setPhase("caratulas", "")
		for _, spec := range SystemsOrder {
			covSrc := filepath.Join(vol, "Arcade", "covers", spec.Key)
			if entries, err := os.ReadDir(covSrc); err == nil {
				covDst := filepath.Join(repo.CoversDir(), spec.Key)
				_ = os.MkdirAll(covDst, 0o755)
				for _, ce := range entries {
					if !ce.IsDir() && !run.canceled.Load() {
						rep.copy(filepath.Join(covSrc, ce.Name()), filepath.Join(covDst, ce.Name()))
					}
				}
			}
		}
	}
	if len(volumes) > 0 {
		repo.InvalidateCache()
	}
	rep.Where, rep.Summary = summarizeWhere(where, rep.BiosFound, rep.RomsFound, rep.Copied)
	return rep
}

// fileSizeBytes is the size of a file, 0 when it cannot be read.
func fileSizeBytes(p string) int64 {
	if st, err := os.Stat(p); err == nil {
		return st.Size()
	}
	return 0
}

// relDir is the folder of src relative to vol, with slashes.
func relDir(vol, src string) string {
	d, err := filepath.Rel(vol, filepath.Dir(src))
	if err != nil || d == "." {
		return "/"
	}
	return filepath.ToSlash(d)
}

// summarizeWhere lists the 5 folders with most finds and writes the one line the TV shows.
func summarizeWhere(where map[string]int, bios, roms, copied int) ([]string, string) {
	type kv struct {
		k string
		n int
	}
	var all []kv
	for k, n := range where {
		all = append(all, kv{k, n})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].n != all[j].n {
			return all[i].n > all[j].n
		}
		return all[i].k < all[j].k
	})
	var list []string
	for i, e := range all {
		if i == 5 {
			break
		}
		list = append(list, e.k+" ("+strconv.Itoa(e.n)+")")
	}
	s := "Encontradas " + strconv.Itoa(bios) + " BIOS y " + strconv.Itoa(roms) + " ROMs; copiadas nuevas: " + strconv.Itoa(copied)
	if len(list) > 0 {
		s += ". En: " + strings.Join(list, ", ")
	}
	return list, s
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
	// The scan walks whole volumes: never more often than every 30 s.
	if ttl < 30*time.Second {
		ttl = 30 * time.Second
	}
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
	var rd io.Reader = in
	if run := activeRun(); run != nil {
		if run.canceled.Load() {
			return false, ErrImportCanceled
		}
		pr := &progReader{r: in, run: run}
		defer func() { run.inflight.Add(-pr.n) }()
		rd = pr
	}
	out, err := os.Create(tmp)
	if err != nil {
		return false, err
	}
	_, err = io.Copy(out, rd)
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
