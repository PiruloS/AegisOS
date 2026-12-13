package arcade

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Smart USB scan (0.8.4). The scan does not trust folder names like "bios": firmware is told by its file name in
// any folder, or by its MD5 when it was renamed; games are told by a recognised console folder at any level.

const (
	scanMaxDepth   = 8
	scanMaxEntries = 150000
	scanMaxHashMB  = 64
	scanHashBudget = 1 << 30 // bytes hashed per scan
)

// scanSkipDirs are never entered (lower case).
var scanSkipDirs = map[string]bool{
	"system volume information": true, "$recycle.bin": true, "recycler": true, "distros": true,
	"lost+found": true, "found.000": true, "windows": true, "program files": true,
}

// packTreeNames are folders of emulator packs (saves, databases, core data). Nothing under them is a game.
var packTreeNames = map[string]bool{
	"saves": true, "states": true, "savestates": true, "savefiles": true, "databases": true, "database": true,
	"cores": true, "shaders": true, "overlays": true, "assets": true, "cheats": true, "config": true,
	"autoconfig": true, "playlists": true, "thumbnails": true, "screenshots": true, "samples": true,
	"fbneo": true, "mame2003-plus": true, "mame2003": true, "mame2000": true, "mame2010": true, "mame2015": true,
	"fba2012": true, "hyperscanemu": true,
}

// packRootMarkers: a folder holding 3 or more of these is the root of an emulator or BIOS pack.
var packRootMarkers = map[string]bool{
	"databases": true, "saves": true, "machines": true, "dc": true, "fbneo": true, "mame": true, "mame2003": true,
	"mame2003-plus": true, "mame2000": true, "mame2010": true, "fba2012": true, "pcsx2": true, "ppsspp": true,
	"dolphin-emu": true, "scummvm": true, "mupen64plus": true, "cemu": true, "kronos": true, "vice": true,
	"openmsx": true, "np2kai": true, "hatari": true, "fuse": true, "quasi88": true, "sc55-roms": true,
	"mt32-roms": true, "rtp": true, "whdboot": true, "uae_data": true, "neocd": true, "same_cdi": true,
	"supermodel": true, "xemu": true, "system": true, "cores": true,
}

// junkExt are side files in a game folder that are not games.
var junkExt = map[string]bool{
	".txt": true, ".xml": true, ".nfo": true, ".db": true, ".ini": true, ".png": true, ".jpg": true, ".jpeg": true,
	".gif": true, ".bmp": true, ".url": true, ".md": false, ".pdf": true, ".srm": true, ".sav": true, ".state": true,
	".cfg": true, ".dat": true, ".log": true, ".tmp": true, ".part": true, ".bak": true, ".sha1": true, ".md5": true,
	".torrent": true, ".exe": true, ".dll": true, ".bat": true, ".scr": true, ".lnk": true, ".html": true, ".htm": true,
	".json": true, ".csv": true, ".jar": true, ".sfv": true, ".nomedia": true, ".ds_store": true, ".ini~": true,
}

// ambiguousExt cannot tell the console by themselves, so they count as games only inside a console folder.
func unambiguousRomExt(ext string) (string, bool) {
	sys, ok := singleExtSystem[ext]
	if !ok || isDiscExt(ext) {
		return "", false
	}
	return sys, true
}

// biosHashSizes are the byte sizes of the firmware files whose MD5 the catalog knows.
var biosHashSizes = map[int64]bool{256: true, 512: true, 2048: true, 2304: true, 8192: true, 16384: true,
	131072: true, 262144: true, 524288: true, 2097152: true}

var biosByMD5 map[string]BiosEntry

func md5Index() map[string]BiosEntry {
	if biosByMD5 == nil {
		biosByMD5 = map[string]BiosEntry{}
		for _, e := range BiosCatalog {
			for _, m := range e.MD5 {
				biosByMD5[strings.ToLower(m)] = e
			}
		}
	}
	return biosByMD5
}

type planBios struct {
	Src     string
	Hint    string // folder name the file came from
	As      string // catalog name when found by MD5 under another name
	Key     string // destination, lower case: duplicates share it
	Checked bool   // the MD5 was really computed (false: file too big or hash budget used up)
	Valid   bool   // MD5 equals the catalog's
	ByMD5   bool
}

type planRom struct {
	Src, Sys string
	Meta     bool // gamelist.xml: copied beside the games, not counted
}

// usbPlan is what a scan found. Nothing is copied while planning.
type usbPlan struct {
	Bios          []planBios
	Roms          []planRom
	Machines      string // blueMSX Machines folder to copy ("" = none)
	MachinesFiles int
	Visited       int
	Truncated     bool

	maxDepth int // 0 = scanMaxDepth
	hash     bool
	hashed   int64
	byKey    map[string]int
	byRom    map[string]bool
}

func isBiosishDirName(low string) bool {
	return strings.Contains(low, "bios") || strings.Contains(low, "firmware")
}

// isPackRoot is true when a folder holds 3 or more pack markers.
func isPackRoot(ents []fs.DirEntry) bool {
	n := 0
	for _, e := range ents {
		if e.IsDir() && packRootMarkers[strings.ToLower(e.Name())] {
			n++
		}
	}
	return n >= 3
}

// planVolume scans root (a whole USB volume). hash=false skips the MD5 step (fast count for the status page).
func planVolume(root string, hash bool) *usbPlan {
	p := newPlan(hash)
	p.walk(root, 0, "", false)
	p.finish()
	return p
}

// planPackTree scans a folder that is already known to be an emulator or BIOS pack: firmware only.
func planPackTree(root string) *usbPlan {
	p := newPlan(true)
	p.walk(root, 0, "", true)
	p.finish()
	return p
}

func newPlan(hash bool) *usbPlan {
	return &usbPlan{hash: hash, byKey: map[string]int{}, byRom: map[string]bool{}}
}

func (p *usbPlan) finish() {
	sort.SliceStable(p.Bios, func(i, j int) bool { return p.Bios[i].Key < p.Bios[j].Key })
}

func (p *usbPlan) addBios(c planBios) {
	if i, ok := p.byKey[c.Key]; ok {
		if !p.Bios[i].Valid && c.Valid {
			p.Bios[i] = c
		}
		return
	}
	p.byKey[c.Key] = len(p.Bios)
	p.Bios = append(p.Bios, c)
}

func (p *usbPlan) addRom(r planRom) {
	k := r.Sys + "/" + strings.ToLower(filepath.Base(r.Src))
	if p.byRom[k] {
		return
	}
	p.byRom[k] = true
	p.Roms = append(p.Roms, r)
}

func (p *usbPlan) countFiles(dir string) int {
	n := 0
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if n++; n >= 2000 {
				return filepath.SkipAll
			}
		}
		return nil
	})
	return n
}

func (p *usbPlan) walk(dir string, depth int, sys string, pack bool) {
	limit := scanMaxDepth
	if p.maxDepth > 0 {
		limit = p.maxDepth
	}
	if depth > limit || p.Visited > scanMaxEntries {
		p.Truncated = p.Truncated || p.Visited > scanMaxEntries
		return
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	if !pack && isPackRoot(ents) {
		pack = true
	}
	for _, e := range ents {
		p.Visited++
		name := e.Name()
		low := strings.ToLower(name)
		if strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.Join(dir, name)
		if e.IsDir() {
			if scanSkipDirs[low] {
				continue
			}
			if low == "machines" {
				if n := p.countFiles(full); n > p.MachinesFiles {
					p.Machines, p.MachinesFiles = full, n
				}
				continue
			}
			childSys, childPack := sys, pack
			if isBiosishDirName(low) || packTreeNames[low] {
				childPack = true
			} else if a := resolveFolderAlias(name); a != "" && !pack {
				childSys = a
			}
			p.walk(full, depth+1, childSys, childPack)
			continue
		}
		if e.Type()&fs.ModeSymlink != 0 {
			continue
		}
		p.file(full, name, low, filepath.Base(dir), sys, pack)
	}
}

func (p *usbPlan) file(full, name, low, parent, sys string, pack bool) {
	ext := filepath.Ext(low)
	if IsBiosFileName(low) {
		c := planBios{Src: full, Hint: parent, Key: biosKey(low, parent)}
		if ent, ok := findBiosEntry(low); ok {
			c.Key = strings.ToLower(ent.File)
			if len(ent.MD5) > 0 && p.hash {
				c.Valid, c.Checked = p.md5Check(full, ent.MD5)
			}
		}
		p.addBios(c)
		return
	}
	if p.hash && !junkExt[ext] && (pack || sys == "" || func() bool { _, rom := unambiguousRomExt(ext); return !rom }()) {
		if info, err := os.Stat(full); err == nil && info.Size() <= scanMaxHashMB<<20 && biosHashSizes[info.Size()] && p.hashed+info.Size() <= scanHashBudget {
			p.hashed += info.Size()
			if sum, err := fileMD5(full); err == nil {
				if ent, ok := md5Index()[sum]; ok {
					p.addBios(planBios{Src: full, Hint: parent, As: path.Base(ent.File), Key: strings.ToLower(ent.File), Valid: true, ByMD5: true})
					return
				}
			}
		}
	}
	if pack {
		return
	}
	if low == "gamelist.xml" {
		if sys != "" {
			p.addRom(planRom{Src: full, Sys: sys, Meta: true})
		}
		return
	}
	if junkExt[ext] || strings.HasSuffix(low, "~") {
		return
	}
	if sys != "" {
		p.addRom(planRom{Src: full, Sys: sys})
	} else if s, ok := unambiguousRomExt(ext); ok {
		p.addRom(planRom{Src: full, Sys: s})
	}
}

// biosKey is where InstallBios stores a file that is not in the catalog.
func biosKey(low, parent string) string {
	if h := strings.ToLower(parent); biosSubdirs[h] && !IsBiosFileNameCatalog(low) {
		return h + "/" + low
	}
	return low
}

// IsBiosFileNameCatalog is true when the catalog names the file (so it has a fixed place).
func IsBiosFileNameCatalog(low string) bool {
	_, ok := findBiosEntry(low)
	return ok
}

// md5Check says whether the file matches one of want, and whether the checksum could be computed at all.
func (p *usbPlan) md5Check(full string, want []string) (match, checked bool) {
	info, err := os.Stat(full)
	if err != nil || info.Size() > scanMaxHashMB<<20 || p.hashed+info.Size() > scanHashBudget {
		return false, false
	}
	p.hashed += info.Size()
	sum, err := fileMD5(full)
	if err != nil {
		return false, false
	}
	return containsString(want, sum), true
}

// romCounts counts planned games (not metadata) per system.
func (p *usbPlan) romCounts() map[string]int {
	m := map[string]int{}
	for _, r := range p.Roms {
		if !r.Meta {
			m[r.Sys]++
		}
	}
	return m
}

func (p *usbPlan) romTotal() int {
	n := 0
	for _, r := range p.Roms {
		if !r.Meta {
			n++
		}
	}
	return n
}

// biosTotal counts firmware files plus the Machines folder.
func (p *usbPlan) biosTotal() int {
	n := len(p.Bios)
	if p.Machines != "" {
		n++
	}
	return n
}

// ScanListing is the list-only result of a scan, for tools and tests.
type ScanListing struct {
	Bios     []string `json:"bios"` // "dest <- source [md5|name]"
	Roms     map[string]int
	Machines string `json:"machines,omitempty"`
	Visited  int    `json:"visited"`
}

// ListUSB scans vol without copying anything and describes what an import would take.
func ListUSB(vol string) ScanListing {
	p := planVolume(vol, true)
	l := ScanListing{Roms: p.romCounts(), Machines: p.Machines, Visited: p.Visited}
	for _, b := range p.Bios {
		how := "nombre"
		if b.ByMD5 {
			how = "md5"
		} else if b.Valid {
			how = "nombre+md5"
		}
		l.Bios = append(l.Bios, b.Key+" <- "+b.Src+" ["+how+"]")
	}
	return l
}
