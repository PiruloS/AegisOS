// Package arcade manages ROM scanning, core routing, Neo Geo BIOS enrichment, cover scraping, USB import, and RetroArch launching.
package arcade

import (
	"archive/zip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

const (
	CoreFBNeo        = "fbneo_libretro.so"
	CoreMame2003Plus = "mame2003_plus_libretro.so"
)

// SystemSpec defines a supported console/arcade platform and its Linux libretro core.
type SystemSpec struct {
	Key           string   `json:"key"`
	Label         string   `json:"label"`
	Core          string   `json:"core"`
	ProfileFamily string   `json:"profile_family"`
	AccentColor   string   `json:"accent_color"`
	RequiredBios  string   `json:"required_bios"`
	Extensions    []string `json:"extensions"`
	// NeedsGPU marks cores that render with OpenGL: they may not open on a virtual or software GPU.
	NeedsGPU bool `json:"needs_gpu,omitempty"`
}

// GameEntry describes one scanned ROM on disk.
type GameEntry struct {
	Title         string `json:"title"`
	SystemKey     string `json:"systemKey"`
	SystemLabel   string `json:"systemLabel"`
	ProfileFamily string `json:"profileFamily"`
	CoreName      string `json:"coreName"`
	RomPath       string `json:"romPath"`
	FileName      string `json:"fileName"`
	CoverPath     string `json:"coverPath,omitempty"`
	BackdropPath  string `json:"backdropPath,omitempty"`
	HasCover      bool   `json:"hasCover"`
	Players       int    `json:"players"`
	PlayersKnown  bool   `json:"playersKnown"` // false: no meta, gamelist.xml or name tag said how many; Players is a guess of 1
	// MissingBios is filled by AnnotateMissingBios: firmware files this game needs and the box lacks (R2 P2-05).
	MissingBios []string `json:"missingBios,omitempty"`
}

var SystemsOrder = []SystemSpec{
	{Key: "arcade", Label: "Arcade", Core: CoreFBNeo, ProfileFamily: "arcade", AccentColor: "#38BDF8", Extensions: []string{".zip", ".7z"}},
	{Key: "neogeo", Label: "Neo Geo", Core: CoreFBNeo, ProfileFamily: "neogeo", AccentColor: "#0EA5E9", RequiredBios: "neogeo.zip", Extensions: []string{".zip", ".7z"}},
	{Key: "snes", Label: "Super Nintendo", Core: "snes9x_libretro.so", ProfileFamily: "snes", AccentColor: "#818CF8", Extensions: []string{".smc", ".sfc", ".swc", ".fig", ".zip"}},
	{Key: "nes", Label: "NES", Core: "fceumm_libretro.so", ProfileFamily: "nes", AccentColor: "#EF4444", Extensions: []string{".nes", ".unf", ".zip"}},
	{Key: "fds", Label: "Famicom Disk", Core: "fceumm_libretro.so", ProfileFamily: "nes", AccentColor: "#F87171", RequiredBios: "disksys.rom", Extensions: []string{".fds", ".zip"}},
	{Key: "n64", Label: "Nintendo 64", Core: "mupen64plus_next_libretro.so", ProfileFamily: "n64", AccentColor: "#22C55E", NeedsGPU: true, Extensions: []string{".z64", ".n64", ".v64", ".zip"}},
	{Key: "gba", Label: "Game Boy Advance", Core: "mgba_libretro.so", ProfileFamily: "gba", AccentColor: "#6366F1", Extensions: []string{".gba", ".zip"}},
	{Key: "gb", Label: "Game Boy", Core: "gambatte_libretro.so", ProfileFamily: "gb", AccentColor: "#84CC16", Extensions: []string{".gb", ".sgb", ".zip"}},
	{Key: "gbc", Label: "Game Boy Color", Core: "gambatte_libretro.so", ProfileFamily: "gb", AccentColor: "#A855F7", Extensions: []string{".gbc", ".zip"}},
	{Key: "virtualboy", Label: "Virtual Boy", Core: "mednafen_vb_libretro.so", ProfileFamily: "virtualboy", AccentColor: "#DC2626", Extensions: []string{".vb", ".vboy", ".zip"}},
	{Key: "genesis", Label: "Mega Drive", Core: "genesis_plus_gx_libretro.so", ProfileFamily: "genesis", AccentColor: "#3B82F6", Extensions: []string{".md", ".smd", ".bin", ".gen", ".zip"}},
	{Key: "sega32x", Label: "Sega 32X", Core: "picodrive_libretro.so", ProfileFamily: "genesis", AccentColor: "#2563EB", Extensions: []string{".32x", ".zip"}},
	{Key: "segacd", Label: "Sega CD", Core: "genesis_plus_gx_libretro.so", ProfileFamily: "genesis", AccentColor: "#1D4ED8", Extensions: []string{".chd", ".cue", ".iso", ".m3u", ".ccd", ".mdf"}},
	{Key: "saturn", Label: "Sega Saturn", Core: "mednafen_saturn_libretro.so", ProfileFamily: "saturn", AccentColor: "#0F766E", Extensions: []string{".chd", ".cue", ".iso", ".m3u", ".ccd", ".mdf"}},
	{Key: "sms", Label: "Master System", Core: "genesis_plus_gx_libretro.so", ProfileFamily: "sms", AccentColor: "#0EA5E9", Extensions: []string{".sms", ".zip"}},
	{Key: "gg", Label: "Game Gear", Core: "genesis_plus_gx_libretro.so", ProfileFamily: "sms", AccentColor: "#EC4899", Extensions: []string{".gg", ".zip"}},
	{Key: "sg1000", Label: "SG-1000", Core: "genesis_plus_gx_libretro.so", ProfileFamily: "sms", AccentColor: "#38BDF8", Extensions: []string{".sg", ".zip"}},
	{Key: "pce", Label: "PC Engine", Core: "mednafen_pce_fast_libretro.so", ProfileFamily: "pce", AccentColor: "#F97316", Extensions: []string{".pce", ".cue", ".chd", ".zip", ".m3u", ".ccd"}},
	{Key: "supergrafx", Label: "SuperGrafx", Core: "mednafen_pce_fast_libretro.so", ProfileFamily: "pce", AccentColor: "#FB923C", Extensions: []string{".sgx", ".pce", ".zip"}},
	{Key: "ps1", Label: "PlayStation", Core: "pcsx_rearmed_libretro.so", ProfileFamily: "ps1", AccentColor: "#38BDF8", Extensions: []string{".chd", ".cue", ".iso", ".pbp", ".m3u", ".ccd", ".mdf"}},
	{Key: "psp", Label: "PSP", Core: "ppsspp_libretro.so", ProfileFamily: "psp", AccentColor: "#0284C7", NeedsGPU: true, Extensions: []string{".iso", ".cso", ".pbp", ".chd"}},
	{Key: "dreamcast", Label: "Dreamcast", Core: "flycast_libretro.so", ProfileFamily: "dreamcast", AccentColor: "#F97316", NeedsGPU: true, Extensions: []string{".chd", ".cdi", ".gdi", ".cue", ".m3u"}},
	{Key: "naomi", Label: "NAOMI", Core: "flycast_libretro.so", ProfileFamily: "dreamcast", AccentColor: "#FB7185", RequiredBios: "naomi.zip", NeedsGPU: true, Extensions: []string{".zip", ".7z", ".chd"}},
	{Key: "atomiswave", Label: "Atomiswave", Core: "flycast_libretro.so", ProfileFamily: "dreamcast", AccentColor: "#F43F5E", RequiredBios: "awbios.zip", NeedsGPU: true, Extensions: []string{".zip", ".7z"}},
	{Key: "ngp", Label: "Neo Geo Pocket", Core: "mednafen_ngp_libretro.so", ProfileFamily: "ngp", AccentColor: "#14B8A6", Extensions: []string{".ngp", ".zip"}},
	{Key: "ngpc", Label: "NGP Color", Core: "mednafen_ngp_libretro.so", ProfileFamily: "ngp", AccentColor: "#06B6D4", Extensions: []string{".ngc", ".ngp", ".zip"}},
	{Key: "wswan", Label: "WonderSwan", Core: "mednafen_wswan_libretro.so", ProfileFamily: "wswan", AccentColor: "#8B5CF6", Extensions: []string{".ws", ".wsc", ".zip"}},
	{Key: "atari2600", Label: "Atari 2600", Core: "stella_libretro.so", ProfileFamily: "atari2600", AccentColor: "#D97706", Extensions: []string{".a26", ".bin", ".zip"}},
	{Key: "atari5200", Label: "Atari 5200", Core: "atari800_libretro.so", ProfileFamily: "atari2600", AccentColor: "#F59E0B", Extensions: []string{".a52", ".bin", ".zip"}},
	{Key: "atari7800", Label: "Atari 7800", Core: "prosystem_libretro.so", ProfileFamily: "atari2600", AccentColor: "#B45309", Extensions: []string{".a78", ".zip"}},
	{Key: "lynx", Label: "Atari Lynx", Core: "handy_libretro.so", ProfileFamily: "lynx", AccentColor: "#EAB308", Extensions: []string{".lnx", ".zip"}},
	{Key: "msx", Label: "MSX / MSX2", Core: "bluemsx_libretro.so", ProfileFamily: "msx", AccentColor: "#64748B", Extensions: []string{".mx1", ".mx2", ".rom", ".zip"}},
	{Key: "colecovision", Label: "ColecoVision", Core: "bluemsx_libretro.so", ProfileFamily: "msx", AccentColor: "#94A3B8", Extensions: []string{".col", ".rom", ".zip"}},
	{Key: "intellivision", Label: "Intellivision", Core: "freeintv_libretro.so", ProfileFamily: "msx", AccentColor: "#A16207", Extensions: []string{".int", ".rom", ".zip"}},
	{Key: "vectrex", Label: "Vectrex", Core: "vecx_libretro.so", ProfileFamily: "atari2600", AccentColor: "#475569", Extensions: []string{".vec", ".gam", ".zip"}},
}

var biosZipIgnore = map[string]bool{
	"neogeo.zip": true, "pgm.zip": true, "skns.zip": true, "cpzn1.zip": true, "cpzn2.zip": true,
	"coh1000w.zip": true, "acpsx.zip": true, "taitofx1.zip": true, "decocass.zip": true, "isgsm.zip": true,
	"stvbios.zip": true, "qsound.zip": true, "neocdz.zip": true, "naomi.zip": true, "awbios.zip": true,
}

var arcadeAliases = map[string]string{
	"snowbros": "Snow Bros. - Nick & Tom",
	"snowbro2": "Snow Bros. 2",
	"mslug":    "Metal Slug - Super Vehicle-001",
	"mslug2":   "Metal Slug 2",
	"mslugx":   "Metal Slug X",
	"mslug3":   "Metal Slug 3",
	"sf2":      "Street Fighter II: The World Warrior",
	"sf2ce":    "Street Fighter II': Champion Edition",
	"ssf2t":    "Super Street Fighter II Turbo",
	"mk":       "Mortal Kombat",
	"mk2":      "Mortal Kombat II",
	"umk3":     "Ultimate Mortal Kombat 3",
	"pacman":   "Pac-Man",
	"mspacman": "Ms. Pac-Man",
	"dkong":    "Donkey Kong",
	"galaga":   "Galaga",
	"dino":     "Cadillacs and Dinosaurs",
	"captcomm": "Captain Commando",
	"ffight":   "Final Fight",
	"tmnt":     "Teenage Mutant Ninja Turtles",
	"tmnt2":    "TMNT: Turtles in Time",
	"simpsons": "The Simpsons",
	"kof97":    "The King of Fighters '97",
	"kof98":    "The King of Fighters '98",
	"kof2002":  "The King of Fighters 2002",
	"samsho2":  "Samurai Shodown II",
	"pbobble":  "Puzzle Bobble",
	"pang":     "Pang! / Buster Bros.",
}

var (
	reLegacyRom = regexp.MustCompile(`.*[_-][cpsmv]\d+\.(rom|bin)$`)
	reModernRom = regexp.MustCompile(`^\d{3}-[cpsmv]\d+\.[cpsmv]\d+$`)
	reTagParens = regexp.MustCompile(`\s*[\(\[][^\)\]]*[\)\]]`)
)

// GetSystemSpec returns the SystemSpec matching key (case-insensitive).
func GetSystemSpec(key string) (SystemSpec, bool) {
	low := strings.ToLower(strings.TrimSpace(key))
	for _, s := range SystemsOrder {
		if s.Key == low {
			return s, true
		}
	}
	return SystemSpec{}, false
}

// IsLegacyMame2003Zip inspects ZIP entries to distinguish MAME2003 sets from modern FBNeo sets.
// The answer is remembered per file (path, size, modified time) so a rescan does not reopen 9,000 zips.
func IsLegacyMame2003Zip(zipPath string) bool {
	st, err := os.Stat(zipPath)
	if err != nil {
		return false
	}
	k := legacyKey{zipPath, st.Size(), st.ModTime().UnixNano()}
	if v, ok := legacyZipIndex.Load(k); ok {
		return v.(bool)
	}
	v := isLegacyMame2003ZipDisk(zipPath)
	legacyZipIndex.Store(k, v)
	return v
}

type legacyKey struct {
	path string
	size int64
	mod  int64
}

var legacyZipIndex sync.Map

func isLegacyMame2003ZipDisk(zipPath string) bool {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return false
	}
	defer r.Close()
	hasLegacy := false
	hasModern := false
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := strings.ToLower(filepath.Base(f.Name))
		if reLegacyRom.MatchString(name) {
			hasLegacy = true
		}
		if reModernRom.MatchString(name) || strings.HasSuffix(name, ".c1") || strings.HasSuffix(name, ".p1") ||
			name == "000-lo.lo" || name == "neopen.sp1" || name == "sp-s2.sp1" || name == "japan-j3.bin" {
			hasModern = true
		}
	}
	return hasLegacy && !hasModern
}

// ResolveCoreForGame selects the best available libretro core .so file for the game.
func ResolveCoreForGame(coreDir, romPath, sysKey, override string) string {
	fileExists := func(name string) bool {
		if name == "" || coreDir == "" {
			return false
		}
		info, err := os.Stat(filepath.Join(coreDir, name))
		return err == nil && !info.IsDir()
	}
	// An override is only a file name inside coreDir; a path ("../x_libretro.so") must never reach another folder.
	if override != "" && override != "auto" && override == filepath.Base(override) && !strings.ContainsAny(override, `/\`) && fileExists(override) {
		return override
	}
	spec, ok := GetSystemSpec(sysKey)
	defaultCore := CoreFBNeo
	if ok {
		defaultCore = spec.Core
	}
	if (sysKey == "neogeo" || sysKey == "arcade") && strings.HasSuffix(strings.ToLower(romPath), ".zip") {
		if IsLegacyMame2003Zip(romPath) && fileExists(CoreMame2003Plus) {
			return CoreMame2003Plus
		}
	}
	if fileExists(defaultCore) {
		return defaultCore
	}
	if (sysKey == "neogeo" || sysKey == "arcade") && fileExists(CoreMame2003Plus) {
		return CoreMame2003Plus
	}
	return defaultCore
}

func cleanTitle(sysKey, fileName string) string {
	base := stemOf(fileName)
	if sysKey == "arcade" || sysKey == "neogeo" {
		if alias, ok := arcadeAliases[strings.ToLower(base)]; ok {
			return alias
		}
	}
	return strings.TrimSpace(reTagParens.ReplaceAllString(base, ""))
}

func stemOf(fileName string) string {
	ext := filepath.Ext(fileName)
	if ext == "" {
		return fileName
	}
	return strings.TrimSuffix(fileName, ext)
}

func matchesExt(lowerName string, exts []string) bool {
	for _, e := range exts {
		if strings.HasSuffix(lowerName, e) {
			return true
		}
	}
	return false
}
