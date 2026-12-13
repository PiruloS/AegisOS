package arcade

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"aegis/internal/state"
)

// StorageVolume describes a primary, secondary internal, or USB storage partition visible in the ROM Explorer.
type StorageVolume struct {
	ID         string `json:"id"`
	Device     string `json:"device"`
	MountPoint string `json:"mount_point"`
	Label      string `json:"label"`
	FSType     string `json:"fs_type"`
	SizeLabel  string `json:"size_label"`
	FreeMB     int64  `json:"free_mb"`
	Removable  bool   `json:"removable"`
	ReadOnly   bool   `json:"read_only"`
	IsPrimary  bool   `json:"is_primary"`
}

// BrowserEntry represents a folder, ROM, archive pack, or BIOS file inside BrowsePath.
type BrowserEntry struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	IsDir       bool   `json:"is_dir"`
	SizeBytes   int64  `json:"size_bytes"`
	Kind        string `json:"kind"`         // dir, rom, archive, bios, other
	DetectedSys string `json:"detected_sys"` // neogeo, snes, gba, arcade, bios, ""
}

// ImportReport summarizes one SmartImport run.
type ImportReport struct {
	ImportedRoms    int  `json:"imported_roms"`
	ExtractedPacks  int  `json:"extracted_packs"`
	CopiedBios      int  `json:"copied_bios"`
	Skipped         int  `json:"skipped"`
	Failed          int  `json:"failed"`
	Canceled        bool `json:"canceled,omitempty"`
	GamelistsCopied int  `json:"gamelists_copied,omitempty"`
	// Unclassified lists files whose console could not be told apart; they were not copied.
	Unclassified []string `json:"unclassified,omitempty"`
	// UnclassifiedPaths are the full source paths of Unclassified, same order (R3: the TV asks for the console, then arcade_classify).
	UnclassifiedPaths []string `json:"unclassified_paths,omitempty"`
	// BiosWarnings lists firmware files that were copied but look wrong (bad checksum, broken zip).
	BiosWarnings     []string `json:"bios_warnings,omitempty"`
	TargetRoot       string   `json:"target_root"`
	DetectedSystems  []string `json:"detected_systems"`
	TriggeredScraper bool     `json:"triggered_scraper"`
	Errors           []string `json:"errors,omitempty"`
}

var singleExtSystem = map[string]string{
	".smc":  "snes",
	".sfc":  "snes",
	".nes":  "nes",
	".fds":  "fds",
	".z64":  "n64",
	".n64":  "n64",
	".v64":  "n64",
	".gba":  "gba",
	".gb":   "gb",
	".gbc":  "gbc",
	".vb":   "virtualboy",
	".vboy": "virtualboy",
	".md":   "genesis",
	".gen":  "genesis",
	".32x":  "sega32x",
	".sms":  "sms",
	".gg":   "gg",
	".sg":   "sg1000",
	".pce":  "pce",
	".sgx":  "supergrafx",
	".pbp":  "ps1",
	".iso":  "ps1",
	".chd":  "ps1",
	".cue":  "ps1",
	".m3u":  "ps1",
	".cso":  "psp",
	".cdi":  "dreamcast",
	".gdi":  "dreamcast",
	".ngp":  "ngp",
	".ngc":  "ngpc",
	".ws":   "wswan",
	".wsc":  "wswan",
	".a26":  "atari2600",
	".a52":  "atari5200",
	".a78":  "atari7800",
	".lnx":  "lynx",
	".mx1":  "msx",
	".mx2":  "msx",
	".col":  "colecovision",
	".int":  "intellivision",
	".vec":  "vectrex",
	".gam":  "vectrex",
	".smd":  "genesis",
	".unf":  "nes",
	".swc":  "snes",
	".fig":  "snes",
	".sgb":  "gb",
	".ccd":  "ps1",
	".mdf":  "ps1",
}

var folderAliasToSystem = map[string]string{
	"arcade":             "arcade",
	"mame":               "arcade",
	"fbneo":              "arcade",
	"fba":                "arcade",
	"cps1":               "arcade",
	"cps2":               "arcade",
	"cps3":               "arcade",
	"verticalarcade":     "arcade",
	"mortalkombat":       "arcade",
	"streetfighterhacks": "arcade",
	"neogeo":             "neogeo",
	"neo geo":            "neogeo",
	"kofhacks":           "neogeo",
	"snes":               "snes",
	"sfc":                "snes",
	"nes":                "nes",
	"famicom":            "nes",
	"fds":                "fds",
	"n64":                "n64",
	"gba":                "gba",
	"gb":                 "gb",
	"gbc":                "gbc",
	"virtualboy":         "virtualboy",
	"genesis":            "genesis",
	"megadrive":          "genesis",
	"md":                 "genesis",
	"sega32x":            "sega32x",
	"32x":                "sega32x",
	"segacd":             "segacd",
	"megacd":             "segacd",
	"saturn":             "saturn",
	"segasaturn":         "saturn",
	"sms":                "sms",
	"mastersystem":       "sms",
	"gg":                 "gg",
	"gamegear":           "gg",
	"sg1000":             "sg1000",
	"pce":                "pce",
	"pcengine":           "pce",
	"tg16":               "pce",
	"supergrafx":         "supergrafx",
	"ps1":                "ps1",
	"psx":                "ps1",
	"playstation":        "ps1",
	"psp":                "psp",
	"pspminis":           "psp",
	"dreamcast":          "dreamcast",
	"naomi":              "naomi",
	"atomiswave":         "atomiswave",
	"ngp":                "ngp",
	"ngpc":               "ngpc",
	"wswan":              "wswan",
	"wswanc":             "wswan",
	"wonderswan":         "wswan",
	"atari2600":          "atari2600",
	"atari5200":          "atari5200",
	"atari7800":          "atari7800",
	"lynx":               "lynx",
	"msx":                "msx",
	"msx2":               "msx",
	"colecovision":       "colecovision",
	"coleco":             "colecovision",
	"intellivision":      "intellivision",
	"vectrex":            "vectrex",
	// Names people give console folders (letters and digits only; resolveFolderAlias drops - _ and spaces).
	"psone": "ps1", "ps": "ps1", "sonyplaystation": "ps1", "playstation1": "ps1",
	"segagenesis": "genesis", "segamegadrive": "genesis", "megadrivegenesis": "genesis",
	"nintendo64": "n64", "gameboyadvance": "gba", "gameboycolor": "gbc", "gameboy": "gb",
	"supernintendo": "snes", "supernes": "snes", "superfamicom": "snes", "nintendoentertainmentsystem": "nes",
	"pcenginecd": "pce", "turbografx16": "pce", "turbografx": "pce", "tgcd": "pce",
	"segamastersystem": "sms", "segagamegear": "gg", "segadreamcast": "dreamcast", "dcast": "dreamcast",
	"neogeopocket": "ngp", "neogeopocketcolor": "ngpc", "atarilynx": "lynx",
	"segacd32x": "sega32x", "famicomdisksystem": "fds",
}

func resolveFolderAlias(hint string) string {
	low := strings.ToLower(strings.TrimSpace(hint))
	if low == "" {
		return ""
	}
	if sys, ok := folderAliasToSystem[low]; ok {
		return sys
	}
	norm := strings.NewReplacer("-", "", "_", "", " ", "").Replace(low)
	if sys, ok := folderAliasToSystem[norm]; ok {
		return sys
	}
	return ""
}

// ListStorageVolumes returns the primary Aegis storage first, followed by secondary disks and USB drives.
func ListStorageVolumes(repo *Repository) []StorageVolume {
	var vols []StorageVolume
	seenMnt := make(map[string]bool)

	if repo != nil && repo.BaseDir != "" {
		_ = os.MkdirAll(repo.RomsDir(), 0o755)
		vols = append(vols, StorageVolume{
			ID:         "primary",
			Device:     "primary",
			MountPoint: repo.BaseDir,
			Label:      "Disco Principal Aegis",
			FSType:     "ext4",
			SizeLabel:  "Principal",
			FreeMB:     freeMBForPath(repo.BaseDir),
			Removable:  false,
			ReadOnly:   false,
			IsPrimary:  true,
		})
		seenMnt[filepath.Clean(repo.BaseDir)] = true
	}

	baseDir := ""
	if repo != nil {
		baseDir = repo.BaseDir
	}
	for _, lv := range discoverLinuxBlockVolumes(baseDir) {
		clean := filepath.Clean(lv.MountPoint)
		if seenMnt[clean] {
			continue
		}
		seenMnt[clean] = true
		vols = append(vols, lv)
	}

	for _, u := range DefaultUSBVolumes() {
		clean := filepath.Clean(u)
		if seenMnt[clean] {
			continue
		}
		seenMnt[clean] = true
		vols = append(vols, StorageVolume{
			ID:         filepath.Base(u),
			Device:     u,
			MountPoint: u,
			Label:      "USB " + filepath.Base(u),
			FSType:     "usb",
			SizeLabel:  "USB",
			FreeMB:     freeMBForPath(u),
			Removable:  true,
			ReadOnly:   false,
			IsPrimary:  false,
		})
	}
	return vols
}

// inspectZipClassification distinguishes intact Arcade/NeoGeo ROMsets from multi-ROM console archives.
func inspectZipClassification(zipPath, parentHint string) (kind string, sysKey string) {
	aliasSys := resolveFolderAlias(parentHint)
	if aliasSys == "neogeo" || aliasSys == "arcade" || aliasSys == "naomi" || aliasSys == "atomiswave" {
		return "rom", aliasSys
	}

	r, err := zip.OpenReader(zipPath)
	if err != nil {
		if aliasSys != "" {
			return "rom", aliasSys
		}
		return "archive", ""
	}
	defer r.Close()

	hasConsoleRom := false
	hasNestedArchive := false
	hasArcadeEntries := false
	hasNeoGeo := false
	hasDiscImage := false
	consoleSys := ""

	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		base := strings.ToLower(filepath.Base(f.Name))
		ext := strings.ToLower(filepath.Ext(base))
		if ext == ".iso" || ext == ".cue" || ext == ".chd" || ext == ".cdi" || ext == ".gdi" || ext == ".cso" || ext == ".pbp" || ext == ".m3u" {
			hasDiscImage = true
		}
		if sys, ok := singleExtSystem[ext]; ok && !isDiscExt(ext) {
			hasConsoleRom = true
			if consoleSys == "" {
				consoleSys = sys
			}
		} else if ext == ".7z" || ext == ".zip" || ext == ".rar" {
			hasNestedArchive = true
		} else if reModernRom.MatchString(base) || reLegacyRom.MatchString(base) ||
			ext == ".rom" || ext == ".c1" || ext == ".p1" || ext == ".v1" || ext == ".m1" || ext == ".s1" ||
			base == "000-lo.lo" || base == "sfix.sfix" || base == "sp-s2.sp1" {
			hasArcadeEntries = true
			if ext == ".c1" || ext == ".p1" || base == "000-lo.lo" || strings.Contains(base, "-c1.") || strings.Contains(base, "_c1.") {
				hasNeoGeo = true
			}
		}
	}

	if hasDiscImage || hasConsoleRom || hasNestedArchive {
		if consoleSys == "" {
			consoleSys = aliasSys
		}
		return "archive", consoleSys
	}
	if aliasSys != "" {
		return "archive", aliasSys
	}
	lowParent := strings.ToLower(parentHint)
	if hasNeoGeo || strings.Contains(lowParent, "neogeo") || strings.Contains(lowParent, "neo geo") {
		return "rom", "neogeo"
	}
	if hasArcadeEntries || strings.Contains(lowParent, "arcade") || strings.Contains(lowParent, "mame") || strings.Contains(lowParent, "fbneo") {
		return "rom", "arcade"
	}
	for _, spec := range SystemsOrder {
		if strings.Contains(lowParent, spec.Key) {
			return "rom", spec.Key
		}
	}
	return "archive", ""
}

// ClassifyFile classifies a single file on disk as bios, rom (with system key), archive, or other.
func ClassifyFile(filePath, parentHint string) (kind string, sysKey string) {
	base := strings.ToLower(filepath.Base(filePath))
	if knownBiosFiles[base] || biosZipIgnore[base] {
		return "bios", "bios"
	}
	if strings.HasSuffix(base, ".img.gz") {
		return "archive", "img"
	}
	ext := strings.ToLower(filepath.Ext(base))
	if ext == ".img" {
		if isDiskImageFile(filePath) {
			return "archive", "img"
		}
		lp := strings.ToLower(parentHint)
		if strings.Contains(lp, "ps1") || strings.Contains(lp, "psx") || strings.Contains(lp, "playstation") {
			return "rom", "ps1"
		}
		return "other", ""
	}
	aliasSys := resolveFolderAlias(parentHint)
	if sys, ok := singleExtSystem[ext]; ok {
		if isDiscExt(ext) {
			if aliasSys != "" {
				return "rom", aliasSys
			}
			if strings.Contains(strings.ToLower(parentHint), "pce") {
				return "rom", "pce"
			}
			// A loose disc image has no folder to tell the console: read the header, or leave it unclassified
			// (the import reports it so the user picks the console). Never assume PlayStation.
			return "rom", sniffDiscSystem(filePath)
		}
		return "rom", sys
	}
	if ext == ".bin" || ext == ".rom" {
		if aliasSys != "" && aliasSys != "arcade" && aliasSys != "neogeo" {
			return "rom", aliasSys
		}
		lp := strings.ToLower(parentHint)
		if strings.Contains(lp, "atari") || strings.Contains(lp, "2600") {
			return "rom", "atari2600"
		}
		if strings.Contains(lp, "ps1") || strings.Contains(lp, "psx") || strings.Contains(lp, "playstation") {
			return "rom", "ps1"
		}
		if ext == ".bin" && isCueTrack(filePath) {
			return "other", ""
		}
		if ext == ".rom" {
			if sniffMSX(filePath) {
				return "rom", "msx"
			}
			return "rom", ""
		}
		if sniffGenesis(filePath) {
			return "rom", "genesis"
		}
		return "rom", ""
	}
	if ext == ".zip" {
		return inspectZipClassification(filePath, parentHint)
	}
	if ext == ".7z" || ext == ".rar" {
		return "archive", ""
	}
	return "other", ""
}

// BrowsePath lists folders and files inside dirPath ordered folders-first with detected ROM/archive types.
func BrowsePath(dirPath string) ([]BrowserEntry, error) {
	clean := filepath.Clean(strings.TrimSpace(dirPath))
	if clean == "" {
		return nil, errors.New("empty_path")
	}
	ents, err := os.ReadDir(clean)
	if err != nil {
		return nil, err
	}
	parentHint := filepath.Base(clean)
	var dirs, files []BrowserEntry
	for _, e := range ents {
		name := e.Name()
		low := strings.ToLower(name)
		if strings.HasPrefix(name, ".") || low == "lost+found" || low == "system volume information" || low == "$recycle.bin" {
			continue
		}
		full := filepath.Join(clean, name)
		info, ierr := e.Info()
		var sz int64
		if ierr == nil {
			sz = info.Size()
		}
		if e.IsDir() {
			dirs = append(dirs, BrowserEntry{
				Name:  name,
				Path:  full,
				IsDir: true,
				Kind:  "dir",
			})
			continue
		}
		k, sys := ClassifyFile(full, parentHint)
		files = append(files, BrowserEntry{
			Name:        name,
			Path:        full,
			IsDir:       false,
			SizeBytes:   sz,
			Kind:        k,
			DetectedSys: sys,
		})
	}
	sort.Slice(dirs, func(i, j int) bool { return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name) })
	sort.Slice(files, func(i, j int) bool { return strings.ToLower(files[i].Name) < strings.ToLower(files[j].Name) })
	return append(dirs, files...), nil
}

// extractZipArchive unpacks zipPath into dstDir. It refuses paths that escape dstDir, never writes more than the
// free space allows, and returns an error when any entry could not be extracted.
func extractZipArchive(zipPath, dstDir string) error {
	return extractZipLimited(zipPath, dstDir, defaultExtractBudget(dstDir))
}
func extractSevenZipArchive(arcPath, dstDir string) error {
	for _, bin := range []string{"7zz", "7z", "7za"} {
		if p, err := exec.LookPath(bin); err == nil {
			return runCmd(sevenZTimeout, p, "x", "-y", "-o"+dstDir, arcPath)
		}
	}
	return errors.New("7zz_not_installed")
}

type diskPartOffset struct {
	Index       int
	OffsetBytes uint64
	SizeBytes   uint64
	TypeHint    string
}

func isDiskImageFile(filePath string) bool {
	ext := filepath.Ext(filePath)
	ccd := strings.TrimSuffix(filePath, ext) + ".ccd"
	if _, err := os.Stat(ccd); err == nil {
		return false
	}
	f, err := os.Open(filePath)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 2048)
	n, _ := io.ReadFull(f, buf)
	if n >= 512 && buf[510] == 0x55 && buf[511] == 0xAA {
		return true
	}
	if n >= 520 && string(buf[512:520]) == "EFI PART" {
		return true
	}
	if n >= 1082 && binary.LittleEndian.Uint16(buf[1080:1082]) == 0xEF53 {
		return true
	}
	return false
}

func parseDiskImagePartitions(imgPath string) ([]diskPartOffset, error) {
	f, err := os.Open(imgPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var mbr [512]byte
	if _, err := io.ReadFull(f, mbr[:]); err != nil {
		return nil, err
	}

	var parts []diskPartOffset
	if mbr[510] == 0x55 && mbr[511] == 0xAA {
		isProtectiveGPT := false
		for i := 0; i < 4; i++ {
			if mbr[446+i*16+4] == 0xEE {
				isProtectiveGPT = true
				break
			}
		}
		if isProtectiveGPT {
			var gptHdr [92]byte
			if _, err := f.Seek(512, io.SeekStart); err == nil {
				if _, err := io.ReadFull(f, gptHdr[:]); err == nil && string(gptHdr[0:8]) == "EFI PART" {
					partLBA := binary.LittleEndian.Uint64(gptHdr[72:80])
					numEnt := binary.LittleEndian.Uint32(gptHdr[80:84])
					entSize := binary.LittleEndian.Uint32(gptHdr[84:88])
					if numEnt > 128 {
						numEnt = 128
					}
					if entSize >= 128 && entSize <= 512 && partLBA > 0 {
						if _, err := f.Seek(int64(partLBA*512), io.SeekStart); err == nil {
							entBuf := make([]byte, entSize)
							var zeroGUID [16]byte
							for idx := uint32(0); idx < numEnt; idx++ {
								if _, err := io.ReadFull(f, entBuf); err != nil {
									break
								}
								if bytes.Equal(entBuf[0:16], zeroGUID[:]) {
									continue
								}
								firstLBA := binary.LittleEndian.Uint64(entBuf[32:40])
								lastLBA := binary.LittleEndian.Uint64(entBuf[40:48])
								if firstLBA > 0 && lastLBA >= firstLBA {
									parts = append(parts, diskPartOffset{
										Index:       int(idx) + 1,
										OffsetBytes: firstLBA * 512,
										SizeBytes:   (lastLBA - firstLBA + 1) * 512,
									})
								}
							}
						}
					}
				}
			}
		}
		if len(parts) == 0 {
			for i := 0; i < 4; i++ {
				ent := mbr[446+i*16 : 462+i*16]
				ptype := ent[4]
				startLBA := uint64(binary.LittleEndian.Uint32(ent[8:12]))
				numSectors := uint64(binary.LittleEndian.Uint32(ent[12:16]))
				if ptype == 0 || ptype == 0x05 || ptype == 0x0F || ptype == 0x82 || ptype == 0xEE || startLBA == 0 || numSectors == 0 {
					continue
				}
				hint := ""
				switch ptype {
				case 0x06, 0x0B, 0x0C, 0x0E:
					hint = "vfat"
				case 0x83:
					hint = "ext4"
				}
				parts = append(parts, diskPartOffset{
					Index:       i + 1,
					OffsetBytes: startLBA * 512,
					SizeBytes:   numSectors * 512,
					TypeHint:    hint,
				})
			}
		}
	}
	if len(parts) == 0 && isDiskImageFile(imgPath) {
		parts = append(parts, diskPartOffset{Index: 0, OffsetBytes: 0})
	}
	return parts, nil
}

func pickDiskTempDir(destRomsRoot string, minFreeMB int64) (string, error) {
	return pickWorkDir(destRomsRoot, minFreeMB, ".aegis_img_tmp_")
}
func decompressGzipToTemp(gzPath, destRomsRoot string) (tmpImgPath string, cleanup func(), err error) {
	st, err := os.Stat(gzPath)
	if err != nil {
		return "", nil, err
	}
	gzMB := st.Size() / (1024 * 1024)
	if gzMB < 16 {
		gzMB = 16
	}
	tmpDir, err := pickDiskTempDir(destRomsRoot, gzMB+256)
	if err != nil {
		return "", nil, err
	}
	cleanup = func() { _ = os.RemoveAll(tmpDir) }

	inF, err := os.Open(gzPath)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	defer inF.Close()

	gzr, err := gzip.NewReader(inF)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	defer gzr.Close()

	base := strings.TrimSuffix(filepath.Base(gzPath), ".gz")
	if !strings.HasSuffix(strings.ToLower(base), ".img") {
		base += ".img"
	}
	outPath := filepath.Join(tmpDir, base)
	outF, err := os.Create(outPath)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	buf := make([]byte, 1024*1024)
	_, copyErr := io.CopyBuffer(outF, gzr, buf)
	closeErr := outF.Close()
	if copyErr != nil {
		cleanup()
		return "", nil, copyErr
	}
	if closeErr != nil {
		cleanup()
		return "", nil, closeErr
	}
	return outPath, cleanup, nil
}

func collectImageRomRoots(mntDir string) []string {
	candidates := []string{
		"RetroPie/roms",
		"home/pi/RetroPie/roms",
		"pi/RetroPie/roms",
		"share/roms",
		"recalbox/share/roms",
		"batocera/roms",
		"roms",
		"ROMs",
		"RetroPie/BIOS",
		"home/pi/RetroPie/BIOS",
		"pi/RetroPie/BIOS",
		"share/bios",
		"recalbox/share/bios",
		"batocera/bios",
		"bios",
		"BIOS",
	}
	var found []string
	seen := make(map[string]bool)
	for _, rel := range candidates {
		p := filepath.Join(mntDir, filepath.FromSlash(rel))
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			clean := filepath.Clean(p)
			if !seen[clean] {
				seen[clean] = true
				found = append(found, clean)
			}
		}
	}
	if len(found) > 0 {
		return found
	}
	return []string{mntDir}
}

var skipLinuxImageDirs = map[string]bool{
	"bin": true, "boot": true, "dev": true, "etc": true,
	"lib": true, "lib32": true, "lib64": true, "lost+found": true,
	"proc": true, "run": true, "sbin": true, "snap": true,
	"sys": true, "tmp": true, "usr": true, "var": true,
}

func resolveDestRomsRoot(repo *Repository, statePath, targetDisk string) (string, error) {
	t := strings.TrimSpace(targetDisk)
	if t == "" || t == "primary" {
		if err := os.MkdirAll(repo.RomsDir(), 0o755); err != nil {
			return "", err
		}
		return repo.RomsDir(), nil
	}
	vols := ListStorageVolumes(repo)
	for _, v := range vols {
		if v.ID == t || v.Device == t || filepath.Clean(v.MountPoint) == filepath.Clean(t) {
			if v.IsPrimary {
				_ = os.MkdirAll(repo.RomsDir(), 0o755)
				return repo.RomsDir(), nil
			}
			if err := ensureMountRW(v); err != nil {
				return "", err
			}
			root := filepath.Join(v.MountPoint, "AegisArcade", "roms")
			if err := ensureWritableDir(root); err != nil {
				return "", err
			}
			if statePath != "" {
				state.AddExtraArcadeDir(statePath, root)
			}
			return root, nil
		}
	}
	// Direct filesystem path fallback (e.g., unit tests passing temp dir)
	if info, err := os.Stat(t); err == nil && info.IsDir() {
		root := filepath.Join(t, "AegisArcade", "roms")
		if err := os.MkdirAll(root, 0o755); err != nil {
			return "", err
		}
		if statePath != "" {
			state.AddExtraArcadeDir(statePath, root)
		}
		return root, nil
	}
	return "", errors.New("target_disk_not_found")
}

// SmartImport classifies, selectively extracts archives, copies BIOS/ROMs into destRomsRoot, updates extra_arcade_dirs, and runs scraper.
func SmartImport(repo *Repository, statePath, srcPath, targetDisk string, autoScrape bool) (ImportReport, error) {
	if repo == nil {
		return ImportReport{}, errors.New("repo_nil")
	}
	cleanSrc := filepath.Clean(strings.TrimSpace(srcPath))
	info, err := os.Stat(cleanSrc)
	if err != nil {
		return ImportReport{}, err
	}
	destRomsRoot, err := resolveDestRomsRoot(repo, statePath, targetDisk)
	if err != nil {
		return ImportReport{}, err
	}
	_ = os.MkdirAll(repo.BiosDir(), 0o755)

	run, berr := beginImport("explorer")
	if berr != nil {
		return ImportReport{}, berr
	}
	defer run.end()
	run.countTree(cleanSrc, importCountWait)

	rep := ImportReport{TargetRoot: destRomsRoot}
	sysSeen := make(map[string]bool)
	fail := func(name string, err error) {
		if errors.Is(err, ErrImportCanceled) {
			return
		}
		run.err(name, err)
		rep.Failed++
		if len(rep.Errors) < maxReportErrors {
			rep.Errors = append(rep.Errors, name+": "+err.Error())
		}
	}

	var handleItem func(p, hint string, depth int)
	handleItem = func(p, hint string, depth int) {
		if depth > 12 || run.canceled.Load() {
			return
		}
		st, err := os.Stat(p)
		if err != nil {
			fail(filepath.Base(p), err)
			return
		}
		if st.IsDir() {
			ents, err := os.ReadDir(p)
			if err != nil {
				fail(filepath.Base(p), err)
				return
			}
			// A BIOS or emulator pack: take only its firmware, never its files as games.
			if isPackRoot(ents) || isBiosishDirName(strings.ToLower(filepath.Base(p))) || packTreeNames[strings.ToLower(filepath.Base(p))] {
				progPhase("bios", p)
				pl := planPackTree(p)
				for _, b := range pl.Bios {
					res, berr := repo.InstallBiosAs(b.Src, b.Hint, b.As)
					if berr != nil {
						fail(filepath.Base(b.Src), berr)
					} else if res.Copied {
						rep.CopiedBios++
					} else {
						rep.Skipped++
					}
					if res.Warning != "" && len(rep.BiosWarnings) < maxReportErrors {
						rep.BiosWarnings = append(rep.BiosWarnings, res.Warning)
					}
				}
				if pl.Machines != "" {
					c, f := repo.copyBiosFolder(pl.Machines, filepath.Join(repo.BiosDir(), "Machines"))
					rep.CopiedBios += c
					for _, e := range f {
						fail("Machines", errors.New(e))
					}
				}
				progSkipTree(p)
				return
			}
			nextHint := filepath.Base(p)
			if resolveFolderAlias(nextHint) == "" && resolveFolderAlias(hint) != "" {
				nextHint = hint
			}
			for _, e := range ents {
				if strings.HasPrefix(e.Name(), ".") {
					continue
				}
				if e.IsDir() && strings.Contains(p, "aegis_img_mnt_") && skipLinuxImageDirs[strings.ToLower(e.Name())] {
					continue
				}
				handleItem(filepath.Join(p, e.Name()), nextHint, depth+1)
			}
			return
		}

		defer run.fileDone(st.Size())
		progPhase("copiando", p)

		// gamelist.xml (EmulationStation, Batocera, RetroPie) carries the players of each game: keep it beside the ROMs.
		if strings.EqualFold(filepath.Base(p), "gamelist.xml") {
			if sys := resolveFolderAlias(hint); sys != "" {
				dst := filepath.Join(destRomsRoot, sys, "gamelist.xml")
				if _, serr := os.Stat(dst); serr != nil { // lists are not merged: an existing one is kept
					if _, cerr := copyFile(p, dst); cerr != nil {
						fail("gamelist.xml", cerr)
					} else {
						rep.GamelistsCopied++
					}
				}
			}
			return
		}

		kind, sysKey := ClassifyFile(p, hint)
		switch kind {
		case "bios":
			progPhase("bios", p)
			dstBios := filepath.Join(repo.BiosDir(), filepath.Base(p))
			res, berr := repo.InstallBios(p, filepath.Base(filepath.Dir(p)))
			if berr != nil {
				fail(filepath.Base(p), berr)
			} else if res.Copied {
				rep.CopiedBios++
			} else {
				rep.Skipped++
			}
			if res.Warning != "" && len(rep.BiosWarnings) < maxReportErrors {
				rep.BiosWarnings = append(rep.BiosWarnings, res.Warning)
			}
			if berr == nil && strings.EqualFold(filepath.Base(p), "neogeo.zip") {
				targets := append(repo.NeoGeoReplicaTargets(),
					filepath.Join(destRomsRoot, "neogeo", "neogeo.zip"),
					filepath.Join(destRomsRoot, "arcade", "neogeo.zip"),
				)
				_ = EnsureUniversalNeoGeoBios(dstBios, targets...)
			}
		case "rom":
			if sysKey == "" {
				rep.Skipped++
				if len(rep.Unclassified) < maxReportErrors {
					rep.Unclassified = append(rep.Unclassified, filepath.Base(p))
					rep.UnclassifiedPaths = append(rep.UnclassifiedPaths, p)
				}
				return
			}
			dstDir := filepath.Join(destRomsRoot, sysKey)
			if ok, cerr := copyFile(p, filepath.Join(dstDir, filepath.Base(p))); cerr != nil {
				fail(filepath.Base(p), cerr)
			} else if ok {
				rep.ImportedRoms++
				if !sysSeen[sysKey] {
					sysSeen[sysKey] = true
					rep.DetectedSystems = append(rep.DetectedSystems, sysKey)
				}
			} else {
				rep.Skipped++
			}
			if strings.EqualFold(filepath.Ext(p), ".m3u") {
				copyM3UDiscs(p, dstDir, fail)
			}
			if strings.EqualFold(filepath.Ext(p), ".cue") {
				copyCueTracks(p, dstDir, fail)
			}
		case "archive":
			low := strings.ToLower(p)
			progPhase("extrayendo", p)
			if strings.HasSuffix(low, ".img.gz") || (strings.HasSuffix(low, ".img") && sysKey == "img") {
				if ierr := importDiskImage(p, destRomsRoot, func(subDir string) {
					handleItem(subDir, filepath.Base(subDir), 0)
				}); ierr != nil {
					fail(filepath.Base(p), ierr)
					return
				}
				rep.ExtractedPacks++
				return
			}
			tmpDir, err := pickWorkDir(destRomsRoot, estimateExtractMB(p), workDirPrefix)
			if err != nil {
				fail(filepath.Base(p), err)
				return
			}
			var uerr error
			if strings.HasSuffix(low, ".zip") {
				uerr = extractZipArchive(p, tmpDir)
			} else {
				uerr = extractSevenZipArchive(p, tmpDir)
			}
			if uerr != nil {
				_ = os.RemoveAll(tmpDir)
				fail(filepath.Base(p), uerr)
				return
			}
			rep.ExtractedPacks++
			effHint := hint
			if sysKey != "" {
				effHint = sysKey
			}
			handleItem(tmpDir, effHint, depth+1)
			_ = os.RemoveAll(tmpDir)
		default:
			rep.Skipped++
		}
	}

	parentHint := filepath.Base(filepath.Dir(cleanSrc))
	if info.IsDir() {
		parentHint = filepath.Base(cleanSrc)
	}
	handleItem(cleanSrc, parentHint, 0)

	rep.Canceled = run.canceled.Load()
	sort.Strings(rep.DetectedSystems)
	repo.InvalidateCache()
	if autoScrape && rep.ImportedRoms > 0 {
		rep.TriggeredScraper = true
		go RunScraper(repo, "", nil, nil)
	}
	return rep, nil
}

func copyM3UDiscs(m3uPath, dstDir string, fail func(string, error)) {
	srcDir := filepath.Dir(m3uPath)
	for _, ref := range parseM3ULines(m3uPath) {
		srcDisc := filepath.Join(srcDir, ref)
		info, err := os.Stat(srcDisc)
		if err != nil {
			fail(ref, err)
			continue
		}
		if info.IsDir() {
			continue
		}
		if _, cerr := copyFile(srcDisc, filepath.Join(dstDir, ref)); cerr != nil {
			fail(ref, cerr)
		}
	}
}
