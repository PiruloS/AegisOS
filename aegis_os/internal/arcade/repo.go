package arcade

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"aegis/internal/state"
)

const DefaultBaseDir = "/mnt/sda1/arcade"

type metaEntry struct {
	Title   string `json:"title"`
	Players int    `json:"players"`
}

// Repository manages ROMs, BIOS files, metadata, and covers on disk.
type Repository struct {
	BaseDir        string
	CoreDir        string
	ExtraRoots     func() []string
	CoreOverrideFn func(systemKey, fileName string) string

	mu          sync.RWMutex
	cachedGames []GameEntry
	cacheValid  bool
}

// InvalidateCache clears the cached ScanGames snapshot so the next scan reflects disk changes.
func (r *Repository) InvalidateCache() {
	r.mu.Lock()
	r.cachedGames = nil
	r.cacheValid = false
	r.mu.Unlock()
}

// NewRepository creates a Repository backed by baseDir (default AEGIS_ARCADE_DIR, tcedir/arcade, or /mnt/sda1/arcade).
func NewRepository(baseDir, coreDir string) *Repository {
	if baseDir == "" {
		if v := os.Getenv("AEGIS_ARCADE_DIR"); v != "" {
			baseDir = v
		} else {
			baseDir = filepath.Join(state.DataDir(), "arcade")
		}
	}
	if coreDir == "" {
		if v := os.Getenv("AEGIS_LIBRETRO_DIR"); v != "" {
			coreDir = v
		} else {
			coreDir = "/usr/local/lib/libretro"
		}
	}
	return &Repository{BaseDir: baseDir, CoreDir: coreDir}
}

func (r *Repository) RomsDir() string      { return filepath.Join(r.BaseDir, "roms") }
func (r *Repository) BiosDir() string      { return filepath.Join(r.BaseDir, "bios") }
func (r *Repository) CoversDir() string    { return filepath.Join(r.BaseDir, "covers") }
func (r *Repository) BackdropsDir() string { return filepath.Join(r.BaseDir, "backdrops") }
func (r *Repository) MetaDir() string      { return filepath.Join(r.BaseDir, "meta") }

// NeoGeoReplicaTargets returns all paths where neogeo.zip should stay synchronized.
func (r *Repository) NeoGeoReplicaTargets() []string {
	return []string{
		filepath.Join(r.BiosDir(), "neogeo.zip"),
		filepath.Join(r.BiosDir(), "fbneo", "neogeo.zip"),
		filepath.Join(r.BiosDir(), "mame2003-plus", "neogeo.zip"),
		filepath.Join(r.RomsDir(), "neogeo", "neogeo.zip"),
		filepath.Join(r.RomsDir(), "arcade", "neogeo.zip"),
	}
}

// IsBiosPresent checks whether biosName exists in bios directories or alongside romPath.
func (r *Repository) IsBiosPresent(biosName, romPath string) bool {
	if biosName == "" {
		return true
	}
	cands := []string{
		filepath.Join(r.BiosDir(), biosName),
		filepath.Join(r.BiosDir(), "fbneo", biosName),
		filepath.Join(r.BiosDir(), "mame2003-plus", biosName),
		filepath.Join(r.BiosDir(), "dc", biosName),
	}
	if romPath != "" {
		cands = append(cands, filepath.Join(filepath.Dir(romPath), biosName))
	}
	for _, c := range cands {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return true
		}
	}
	if strings.EqualFold(biosName, "neogeo.zip") && romPath != "" && strings.HasSuffix(strings.ToLower(romPath), ".zip") {
		if ZipContainsEntry(romPath, "sp-s2.sp1") && (ZipContainsEntry(romPath, "sfix.sfix") || ZipContainsEntry(romPath, "000-lo.lo")) {
			return true
		}
	}
	return false
}

// FindNeoGeoBios returns the first available neogeo.zip path, if any.
func (r *Repository) FindNeoGeoBios(romPath string) string {
	cands := append(r.NeoGeoReplicaTargets(), "")
	if romPath != "" {
		cands[len(cands)-1] = filepath.Join(filepath.Dir(romPath), "neogeo.zip")
	}
	for _, c := range cands {
		if c == "" {
			continue
		}
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

func loadSystemMeta(metaFile string) map[string]metaEntry {
	out := make(map[string]metaEntry)
	raw, err := os.ReadFile(metaFile)
	if err != nil {
		return out
	}
	var parsed map[string]metaEntry
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return out
	}
	for k, v := range parsed {
		if strings.TrimSpace(v.Title) != "" {
			// Players stays 0 when the file does not say: resolvePlayers then tries gamelist.xml and the name.
			out[strings.ToLower(k)] = v
		}
	}
	return out
}

func findImage(baseDir, sysKey, romName string) string {
	stem := stemOf(romName)
	for _, ext := range []string{".png", ".jpg", ".jpeg"} {
		cand := filepath.Join(baseDir, sysKey, stem+ext)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	return ""
}

// ScanGames lists all ROM entries across primary BaseDir and any extra rom roots.
func (r *Repository) ScanGames(extraRomsRoots ...string) []GameEntry {
	useExtra := extraRomsRoots
	if len(useExtra) == 0 && r.ExtraRoots != nil {
		useExtra = r.ExtraRoots()
	}
	if len(useExtra) == 0 {
		r.mu.RLock()
		if r.cacheValid {
			cp := make([]GameEntry, len(r.cachedGames))
			copy(cp, r.cachedGames)
			r.mu.RUnlock()
			return cp
		}
		r.mu.RUnlock()
	}
	roots := append([]string{r.RomsDir()}, useExtra...)
	seen := make(map[string]bool)
	var games []GameEntry

	metaCache := make(map[string]map[string]metaEntry)
	for _, spec := range SystemsOrder {
		metaCache[spec.Key] = loadSystemMeta(filepath.Join(r.MetaDir(), spec.Key+".json"))
	}

	for _, romsRoot := range roots {
		if romsRoot == "" {
			continue
		}
		for _, spec := range SystemsOrder {
			sysDir := filepath.Join(romsRoot, spec.Key)
			entries, err := os.ReadDir(sysDir)
			if err != nil {
				continue
			}
			m3uSkip := collectM3UDiscs(sysDir, entries)
			sysMeta := metaCache[spec.Key]
			gamelist := loadGamelistPlayers(sysDir)
			for _, ent := range entries {
				if ent.IsDir() {
					continue
				}
				low := strings.ToLower(ent.Name())
				if m3uSkip[low] {
					continue
				}
				if biosZipIgnore[low] || !matchesExt(low, spec.Extensions) {
					continue
				}
				full := filepath.Join(sysDir, ent.Name())
				canon, err := filepath.EvalSymlinks(full)
				if err != nil {
					canon, _ = filepath.Abs(full)
				}
				if seen[canon] {
					continue
				}
				seen[canon] = true

				stem := stemOf(ent.Name())
				title := cleanTitle(spec.Key, ent.Name())
				metaPlayers := 0
				if m, ok := sysMeta[low]; ok {
					title = m.Title
					metaPlayers = m.Players
				} else if m, ok := sysMeta[strings.ToLower(stem)]; ok {
					title = m.Title
					metaPlayers = m.Players
				}
				players, playersKnown := resolvePlayers(metaPlayers, gamelist, ent.Name())
				cover := findImage(r.CoversDir(), spec.Key, ent.Name())
				backdrop := findImage(r.BackdropsDir(), spec.Key, ent.Name())
				ovr := ""
				if r.CoreOverrideFn != nil {
					ovr = r.CoreOverrideFn(spec.Key, ent.Name())
				}
				games = append(games, GameEntry{
					Title:         title,
					SystemKey:     spec.Key,
					SystemLabel:   spec.Label,
					ProfileFamily: spec.ProfileFamily,
					CoreName:      ResolveCoreForGame(r.CoreDir, full, spec.Key, ovr),
					RomPath:       full,
					FileName:      ent.Name(),
					CoverPath:     cover,
					BackdropPath:  backdrop,
					HasCover:      cover != "",
					Players:       players,
					PlayersKnown:  playersKnown,
				})
			}
		}
	}
	sort.Slice(games, func(i, j int) bool {
		return strings.ToLower(games[i].Title) < strings.ToLower(games[j].Title)
	})
	if len(useExtra) == 0 {
		r.mu.Lock()
		cp := make([]GameEntry, len(games))
		copy(cp, games)
		r.cachedGames = cp
		r.cacheValid = true
		r.mu.Unlock()
	}
	return games
}

// SanitizeFilename returns a safe single-segment basename or empty string.
func SanitizeFilename(raw string) string {
	clean := strings.ReplaceAll(raw, "\\", "/")
	base := strings.TrimSpace(filepath.Base(clean))
	if base == "" || base == "." || base == ".." || strings.ContainsAny(base, `/\`) {
		return ""
	}
	return base
}

// SaveUpload writes a ROM or BIOS stream atomically and enriches neogeo.zip if uploaded.
func (r *Repository) SaveUpload(target, sysKey, rawFilename string, src io.Reader) (string, int64, error) {
	safe := SanitizeFilename(rawFilename)
	if safe == "" {
		return "", 0, errors.New("invalid_filename")
	}
	isBios := target == "bios" || strings.EqualFold(safe, "neogeo.zip")
	var dstDir string
	if isBios {
		dstDir = r.BiosDir()
	} else {
		spec, ok := GetSystemSpec(sysKey)
		if !ok {
			return "", 0, errors.New("unknown_system")
		}
		dstDir = filepath.Join(r.RomsDir(), spec.Key)
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return "", 0, err
	}
	dst := filepath.Join(dstDir, safe)
	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return "", 0, err
	}
	n, err := io.Copy(f, src)
	closeErr := f.Close()
	if err != nil {
		_ = os.Remove(tmp)
		return "", 0, err
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return "", 0, closeErr
	}
	if n == 0 {
		_ = os.Remove(tmp)
		return "", 0, errors.New("empty_upload")
	}
	if err := renameRetry(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", 0, err
	}
	if strings.EqualFold(safe, "neogeo.zip") {
		_ = EnsureUniversalNeoGeoBios(dst, r.NeoGeoReplicaTargets()...)
	}
	r.InvalidateCache()
	return safe, n, nil
}

// DeleteRom deletes a ROM file from primary roms/<sysKey>/<fileName> or extra arcade roots.
func (r *Repository) DeleteRom(sysKey, fileName string) bool {
	spec, ok := GetSystemSpec(sysKey)
	safe := SanitizeFilename(fileName)
	if !ok || safe == "" {
		return false
	}
	roots := []string{r.RomsDir()}
	if r.ExtraRoots != nil {
		roots = append(roots, r.ExtraRoots()...)
	}
	removed := false
	for _, root := range roots {
		if root == "" {
			continue
		}
		target := filepath.Join(root, spec.Key, safe)
		if os.Remove(target) == nil {
			removed = true
		}
	}
	if removed {
		r.InvalidateCache()
	}
	return removed
}

func parseM3ULines(m3uPath string) []string {
	raw, err := os.ReadFile(m3uPath)
	if err != nil {
		return nil
	}
	var refs []string
	for _, line := range strings.Split(string(raw), "\n") {
		entry := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if entry == "" || strings.HasPrefix(entry, "#") {
			continue
		}
		// Keep only relative single-folder filenames to avoid directory traversal.
		base := filepath.Base(strings.ReplaceAll(entry, "\\", "/"))
		if base == "" || base == "." || base == ".." {
			continue
		}
		refs = append(refs, base)
	}
	return refs
}

func collectM3UDiscs(sysDir string, entries []os.DirEntry) map[string]bool {
	skip := make(map[string]bool)
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(strings.ToLower(ent.Name()), ".m3u") {
			continue
		}
		for _, ref := range parseM3ULines(filepath.Join(sysDir, ent.Name())) {
			skip[strings.ToLower(ref)] = true
		}
	}
	return skip
}
