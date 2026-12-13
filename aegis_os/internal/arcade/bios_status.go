package arcade

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// healSoonEvery is how long healBiosSoon trusts the last check. The TV asks about every console once a second and
// each ask used to walk the bios folder again (review 0.9.0 M-2).
const healSoonEvery = 5 * time.Second

// resetHealSoon makes the next healBiosSoon run for real (a BIOS was just installed).
func (r *Repository) resetHealSoon() {
	healMu.Lock()
	delete(healAt, r.BiosDir())
	healMu.Unlock()
}

// healBiosSoon is healBios, but not more than once every healSoonEvery seconds per bios folder.
func (r *Repository) healBiosSoon() int {
	dir := r.BiosDir()
	healMu.Lock()
	last, ok := healAt[dir]
	if ok && time.Since(last) < healSoonEvery {
		healMu.Unlock()
		return 0
	}
	healAt[dir] = time.Now()
	healMu.Unlock()
	return r.healBios()
}

// One source of truth for "is this firmware here?": the web page, the TV badge (MissingRequiredBios) and the
// import report all go through healBios + biosEntryPresent.
//
// healBios fixes files that are in the bios folder under another spelling or name than the cores want
// (Linux is case sensitive): "Scph5501.BIN", "PGM.ZIP", a renamed dump found by MD5, "machines", naomi.zip in
// bios/ instead of bios/dc/. It only adds copies, it never deletes the original.

var (
	healMu   sync.Mutex
	healRun  sync.Mutex               // review 0.9.0 M-3: one repair at a time (web and TV may ask together)
	healAt   = map[string]time.Time{} // bios dir -> when healBiosSoon last ran (M-2)
	healSigs = map[string]string{}    // bios dir -> signature of the tree after the last heal
	md5Cache = map[string]string{}    // path|size|mtime -> md5
)

const healMaxHashSize = 4 << 20 // firmware files that have a known MD5 are all under 4 MB

type biosFile struct {
	rel  string // slash separated, relative to the bios dir
	abs  string
	size int64
	mod  int64
}

func (r *Repository) listBiosFiles() (files []biosFile, dirs []string) {
	root := r.BiosDir()
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		depth := strings.Count(rel, "/") + 1
		if d.IsDir() {
			if depth == 1 {
				dirs = append(dirs, d.Name())
			}
			if depth >= 2 {
				return filepath.SkipDir // files at most one folder deep (dc/, fbneo/, ...); Machines is checked by name
			}
			return nil
		}
		if info, ierr := d.Info(); ierr == nil && !strings.HasSuffix(d.Name(), ".part") {
			files = append(files, biosFile{rel: rel, abs: p, size: info.Size(), mod: info.ModTime().UnixNano()})
		}
		return nil
	})
	return
}

func biosSig(files []biosFile, dirs []string) string {
	var b strings.Builder
	for _, f := range files {
		b.WriteString(f.rel)
		b.WriteByte('|')
		b.WriteString(itoa64(f.size))
		b.WriteByte('|')
		b.WriteString(itoa64(f.mod))
		b.WriteByte(';')
	}
	sort.Strings(dirs)
	b.WriteString(strings.Join(dirs, ","))
	return b.String()
}

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func cachedMD5(f biosFile) string {
	key := f.abs + "|" + itoa64(f.size) + "|" + itoa64(f.mod)
	healMu.Lock()
	v, ok := md5Cache[key]
	healMu.Unlock()
	if ok {
		return v
	}
	sum, err := fileMD5(f.abs)
	if err != nil {
		return ""
	}
	healMu.Lock()
	md5Cache[key] = sum
	healMu.Unlock()
	return sum
}

// healBios copies misnamed firmware to the exact name and place the cores read. It returns how many it fixed.
// It is cheap when nothing changed: one walk of the (small) bios folder and a signature compare.
func (r *Repository) healBios() int {
	healRun.Lock()
	defer healRun.Unlock()
	files, dirs := r.listBiosFiles()
	if len(files) == 0 && len(dirs) == 0 {
		return 0
	}
	sig := biosSig(files, dirs)
	healMu.Lock()
	last, seen := healSigs[r.BiosDir()]
	healMu.Unlock()
	if seen && last == sig {
		return 0
	}
	fixed := 0
	root := r.BiosDir()
	exact := map[string]bool{}
	for _, f := range files {
		exact[f.rel] = true
	}
	// 1. folder "machines" -> "Machines"
	hasMachines := false
	for _, d := range dirs {
		if d == "Machines" {
			hasMachines = true
		}
	}
	if !hasMachines {
		for _, d := range dirs {
			if strings.EqualFold(d, "machines") {
				// B-4: a copy; the owner's folder is not renamed
				a, ea := os.Stat(filepath.Join(root, d))
				b, eb := os.Stat(filepath.Join(root, "Machines"))
				if ea == nil && eb == nil && os.SameFile(a, b) {
					break // case-insensitive disk: it is the same folder
				}
				if copyTree(filepath.Join(root, d), filepath.Join(root, "Machines")) == nil {
					fixed++
				}
				break
			}
		}
	}
	// 2. arcade zips in capitals -> lower case, also where FBNeo and MAME2003-Plus read them
	for _, f := range files {
		if strings.Contains(f.rel, "/") {
			continue
		}
		low := strings.ToLower(f.rel)
		if low == f.rel || !biosZipIgnore[low] {
			continue
		}
		if !exact[low] {
			if ok, err := copyFile(f.abs, filepath.Join(root, low)); err == nil && ok {
				fixed++
				exact[low] = true
			}
		}
		if isArcadeBiosZip(low) {
			for _, sub := range []string{"fbneo", "mame2003-plus"} {
				if !exact[sub+"/"+low] {
					if ok, err := copyFile(f.abs, filepath.Join(root, sub, low)); err == nil && ok {
						fixed++
						exact[sub+"/"+low] = true
					}
				}
			}
		}
	}
	// 3. catalog files that are missing by exact name: find them by name (any case, any folder) or by MD5
	// (M-4: a file that already sits under a catalog name is that firmware, so it is not hashed again)
	catalogName := map[string]bool{}
	for _, c := range BiosCatalog {
		catalogName[c.File] = true
	}
	for _, e := range BiosCatalog {
		if e.Dir || exact[e.File] {
			continue
		}
		baseLow := strings.ToLower(path.Base(e.File))
		var src *biosFile
		for i := range files {
			if strings.ToLower(path.Base(files[i].rel)) == baseLow {
				src = &files[i]
				break
			}
		}
		if src == nil && len(e.MD5) > 0 {
			for i := range files {
				f := files[i]
				if f.size == 0 || f.size > healMaxHashSize || catalogName[f.rel] {
					continue
				}
				if containsString(e.MD5, cachedMD5(f)) {
					src = &files[i]
					break
				}
			}
		}
		if src == nil {
			continue
		}
		dst := filepath.Join(root, filepath.FromSlash(e.File))
		if si, e1 := os.Stat(src.abs); e1 == nil {
			if di, e2 := os.Stat(dst); e2 == nil && os.SameFile(si, di) {
				continue // case-insensitive disk: same file
			}
		}
		if ok, err := copyFile(src.abs, dst); err == nil && ok {
			fixed++
			exact[e.File] = true
		}
	}
	nf, nd := r.listBiosFiles()
	healMu.Lock()
	healSigs[r.BiosDir()] = biosSig(nf, nd)
	healMu.Unlock()
	return fixed
}

// BiosFileState is one firmware group of a system on the BIOS page.
type BiosFileState struct {
	Files []string `json:"files"`
	Level string   `json:"level"` // required, recommended, optional
	Met   bool     `json:"met"`
	Disc  bool     `json:"disc_only,omitempty"`
}

// BiosRow is the BIOS state of one system. State: "present" (everything it wants is here), "missing" (the user
// has games of it and the emulator will not start without a required file), "optional" (it starts, a
// recommended or optional file is not here).
type BiosRow struct {
	System string          `json:"system"`
	Label  string          `json:"label"`
	Games  int             `json:"games"`
	State  string          `json:"state"`
	Files  []BiosFileState `json:"files"`
}

// biosGroups builds the firmware groups of one system (entries of one Group satisfy each other).
func (r *Repository) biosGroups(sysKey string) []BiosFileState {
	groups := map[string]*BiosFileState{}
	var order []*BiosFileState
	for _, e := range BiosCatalog {
		if !containsString(e.Systems, sysKey) {
			continue
		}
		key := e.Group
		if key == "" {
			key = "file:" + e.File
		}
		g := groups[key]
		if g == nil {
			g = &BiosFileState{Level: e.Level, Disc: e.DiscOnly}
			groups[key] = g
			order = append(order, g)
		}
		g.Files = append(g.Files, path.Base(e.File))
		if r.biosEntryPresent(e, "") {
			g.Met = true
		}
	}
	out := make([]BiosFileState, 0, len(order))
	for _, g := range order {
		out = append(out, *g)
	}
	return out
}

// BiosRows is the per-system table for the web page: only systems the user has games for, or whose firmware
// is already installed. "missing" needs games of that system and a required file that is not here.
func BiosRows(r *Repository, gameCounts map[string]int) []BiosRow {
	r.healBios()
	rows := []BiosRow{}
	for _, spec := range SystemsOrder {
		groups := r.biosGroups(spec.Key)
		if spec.RequiredBios != "" {
			found := false
			for _, g := range groups {
				for _, f := range g.Files {
					if strings.EqualFold(f, spec.RequiredBios) {
						found = true
					}
				}
			}
			if !found {
				groups = append(groups, BiosFileState{Files: []string{spec.RequiredBios}, Level: BiosRequired, Met: r.IsBiosPresent(spec.RequiredBios, "")})
			}
		}
		if len(groups) == 0 {
			continue
		}
		games := gameCounts[spec.Key]
		anyMet := false
		missingReq, unmetOther := false, false
		for _, g := range groups {
			if g.Met {
				anyMet = true
				continue
			}
			if g.Level == BiosRequired && !g.Disc {
				missingReq = true
			} else {
				unmetOther = true
			}
		}
		if games == 0 && !anyMet {
			continue
		}
		state := "present"
		switch {
		case missingReq && games > 0:
			state = "missing"
		case missingReq || unmetOther:
			state = "optional"
		}
		rows = append(rows, BiosRow{System: spec.Key, Label: spec.Label, Games: games, State: state, Files: groups})
	}
	return rows
}

// copyTree copies every file under src to dst (existing files are kept). The source is never changed.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, rerr := filepath.Rel(src, p)
		if rerr != nil {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		_, cerr := copyFile(p, target)
		return cerr
	})
}
