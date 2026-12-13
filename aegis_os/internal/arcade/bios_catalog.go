package arcade

import (
	"archive/zip"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// BIOS levels. Only "required" and "recommended" gaps are reported to the user.
const (
	BiosRequired    = "required"
	BiosRecommended = "recommended"
	BiosOptional    = "optional"
)

// BiosEntry describes one firmware file a libretro core looks for in RetroArch's system directory.
// MD5 values come from the libretro documentation (docs.libretro.com); an empty list means
// the file is only checked for presence (arcade BIOS zips change with every MAME/FBNeo version).
type BiosEntry struct {
	File    string   // canonical path under the bios folder, slash separated (for example "dc/dc_boot.bin")
	Label   string   // human readable name
	Systems []string // system keys that use it
	Level   string
	Group   string   // entries sharing a group satisfy each other (any region will do)
	MD5     []string // accepted checksums, lowercase hex
	// DiscOnly: the file is needed only by disc games (a PC Engine cartridge does not need the CD system card).
	DiscOnly bool
	// Dir: File names a folder that must exist and not be empty (blueMSX "Machines").
	Dir bool
}

// BiosCatalog is the table of known firmware files.
var BiosCatalog = []BiosEntry{
	{File: "neogeo.zip", Label: "Neo Geo", Systems: []string{"neogeo"}, Level: BiosRequired},
	{File: "disksys.rom", Label: "Famicom Disk System", Systems: []string{"fds"}, Level: BiosRequired, MD5: []string{"ca30b50f880eb660a320674ed365ef7a"}},

	{File: "scph5501.bin", Label: "PlayStation EE.UU.", Systems: []string{"ps1"}, Level: BiosRecommended, Group: "ps1", MD5: []string{"490f666e1afb15b7362b406ed1cea246"}},
	{File: "scph1001.bin", Label: "PlayStation EE.UU. v2.0", Systems: []string{"ps1"}, Level: BiosRecommended, Group: "ps1", MD5: []string{"924e392ed05558ffdb115408c263dccf"}},
	{File: "scph7001.bin", Label: "PlayStation EE.UU. v4.1", Systems: []string{"ps1"}, Level: BiosRecommended, Group: "ps1", MD5: []string{"1e68c231d0896b7eadcad1d7d8e76129"}},
	{File: "scph101.bin", Label: "PS one v4.4", Systems: []string{"ps1"}, Level: BiosRecommended, Group: "ps1", MD5: []string{"6e3735ff4c7dc899ee98981385f6f3d0"}},
	{File: "PSXONPSP660.bin", Label: "PlayStation (extraida de PSP)", Systems: []string{"ps1"}, Level: BiosRecommended, Group: "ps1", MD5: []string{"c53ca5908936d412331790f4426c6c33"}},
	{File: "scph5500.bin", Label: "PlayStation Japon", Systems: []string{"ps1"}, Level: BiosRecommended, Group: "ps1", MD5: []string{"8dd7d5296a650fac7319bce665a6a53c"}},
	{File: "scph5502.bin", Label: "PlayStation Europa", Systems: []string{"ps1"}, Level: BiosRecommended, Group: "ps1"},

	{File: "dc/dc_boot.bin", Label: "Dreamcast", Systems: []string{"dreamcast"}, Level: BiosOptional, MD5: []string{"e10c53c2f8b90bab96ead2d368858623"}},
	{File: "dc/dc_flash.bin", Label: "Dreamcast (memoria flash)", Systems: []string{"dreamcast"}, Level: BiosOptional, MD5: []string{"0a93f7940c455905bea6e392dfde92a4"}},
	{File: "dc/naomi.zip", Label: "NAOMI", Systems: []string{"naomi"}, Level: BiosRequired},
	{File: "dc/awbios.zip", Label: "Atomiswave", Systems: []string{"atomiswave"}, Level: BiosRequired},

	{File: "bios_CD_U.bin", Label: "Sega CD EE.UU.", Systems: []string{"segacd"}, Level: BiosRequired, Group: "segacd", MD5: []string{"854b9150240a198070150e4566ae1290", "2efd74e3232ff260e371b99f84024f7f"}},
	{File: "bios_CD_E.bin", Label: "Mega CD Europa", Systems: []string{"segacd"}, Level: BiosRequired, Group: "segacd", MD5: []string{"e66fa1dc5820d254611fdcdba0662372"}},
	{File: "bios_CD_J.bin", Label: "Mega CD Japon", Systems: []string{"segacd"}, Level: BiosRequired, Group: "segacd", MD5: []string{"278a9397d192149e84e820ac621a8edd"}},

	{File: "syscard3.pce", Label: "PC Engine CD", Systems: []string{"pce"}, Level: BiosRequired, DiscOnly: true, MD5: []string{"38179df8f4ac870017db21ebcbf53114"}},
	{File: "syscard2.pce", Label: "PC Engine CD v2", Systems: []string{"pce"}, Level: BiosOptional, MD5: []string{"0754f903b52e3b3342202bdafb13efa5"}},
	{File: "syscard1.pce", Label: "PC Engine CD v1", Systems: []string{"pce"}, Level: BiosOptional, MD5: []string{"2b8cb4f87580683eb4d760e4ed210813"}},
	{File: "lynxboot.img", Label: "Atari Lynx", Systems: []string{"lynx"}, Level: BiosRequired, MD5: []string{"fcd403db69f54290b51035d82f835e7b"}},

	{File: "5200.rom", Label: "Atari 5200", Systems: []string{"atari5200"}, Level: BiosRequired, MD5: []string{"281f20ea4320404ec820fb7ec0693b38"}},
	{File: "7800 BIOS (U).rom", Label: "Atari 7800 EE.UU.", Systems: []string{"atari7800"}, Level: BiosOptional, Group: "a7800"},
	{File: "7800 BIOS (E).rom", Label: "Atari 7800 Europa", Systems: []string{"atari7800"}, Level: BiosOptional, Group: "a7800"},
	{File: "exec.bin", Label: "Intellivision (exec)", Systems: []string{"intellivision"}, Level: BiosRecommended, MD5: []string{"62e761035cb657903761800f4437b8af"}},
	{File: "grom.bin", Label: "Intellivision (grom)", Systems: []string{"intellivision"}, Level: BiosRecommended, MD5: []string{"0cd5946c6473e42e8e4c2137785e427f"}},
	{File: "Machines", Label: "blueMSX (carpeta Machines)", Systems: []string{"msx", "colecovision"}, Level: BiosRecommended, Dir: true},
	{File: "neocdz.zip", Label: "Neo Geo CD", Systems: []string{"neogeo"}, Level: BiosOptional},
	{File: "sega_101.bin", Label: "Saturn Japon", Systems: []string{"saturn"}, Level: BiosRequired, Group: "saturn", MD5: []string{"85ec9ca47d8f6807718151cbcca8b964"}},
	{File: "mpr-17933.bin", Label: "Saturn EE.UU./Europa", Systems: []string{"saturn"}, Level: BiosRequired, Group: "saturn", MD5: []string{"3240872c70984b6cbfda1586cab68dbe"}},

	{File: "gba_bios.bin", Label: "Game Boy Advance", Systems: []string{"gba"}, Level: BiosOptional, MD5: []string{"a860e8c0b6d573d191e4ec7db1b1e4f6"}},
	{File: "gb_bios.bin", Label: "Game Boy", Systems: []string{"gb"}, Level: BiosOptional, MD5: []string{"32fbbd84168d3482956eb3c5051637f5"}},
	{File: "gbc_bios.bin", Label: "Game Boy Color", Systems: []string{"gbc"}, Level: BiosOptional, MD5: []string{"dbfce9db9deaa2567f6a84fde55f9680"}},
	{File: "sgb_bios.bin", Label: "Super Game Boy", Systems: []string{"snes"}, Level: BiosOptional, MD5: []string{"d574d4f9c12f305074798f54c091a8b4"}},
}

// biosSubdirs are the sub-folders of the bios directory that cores read from; their names are kept on import.
var biosSubdirs = map[string]bool{"dc": true, "fbneo": true, "mame2003-plus": true}

func init() {
	// Make every file the catalog knows count as a BIOS file when classifying imports.
	for _, e := range BiosCatalog {
		if e.Dir {
			continue
		}
		knownBiosFiles[strings.ToLower(path.Base(e.File))] = true
	}
}

// findBiosEntry looks a catalog entry up by file name or relative path, ignoring case.
func findBiosEntry(name string) (BiosEntry, bool) {
	low := strings.ToLower(strings.ReplaceAll(name, "\\", "/"))
	for _, e := range BiosCatalog {
		if strings.ToLower(e.File) == low || strings.ToLower(path.Base(e.File)) == path.Base(low) {
			return e, true
		}
	}
	return BiosEntry{}, false
}

// isArcadeBiosZip is true for the shared arcade BIOS zips that FBNeo and MAME2003-Plus read from their own folders.
func isArcadeBiosZip(lowName string) bool {
	switch lowName {
	case "naomi.zip", "awbios.zip":
		return false
	}
	return biosZipIgnore[lowName]
}

// BiosInstall describes what InstallBios did with one firmware file.
type BiosInstall struct {
	Name     string `json:"name"`
	Dest     string `json:"dest"`
	Copied   bool   `json:"copied"`
	Verified string `json:"verified"` // ok, mismatch, unverified, bad_zip
	Warning  string `json:"warning,omitempty"`
}

func fileMD5(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// InstallBios copies one firmware file to the place cores look for it, replicates arcade BIOS zips where FBNeo and
// MAME2003-Plus read them, and checks the checksum when the catalog knows it. A wrong checksum only warns
// (another valid revision is common); copy failures are returned as errors. relDirHint is the name of the
// folder the file came from (for example "dc"); it is kept when it is a folder cores read from.
func (r *Repository) InstallBios(src, relDirHint string) (BiosInstall, error) {
	return r.InstallBiosAs(src, relDirHint, "")
}

// InstallBiosAs is InstallBios for a file whose own name is not the catalog name (found by checksum): asName
// is the catalog name it is stored under.
func (r *Repository) InstallBiosAs(src, relDirHint, asName string) (BiosInstall, error) {
	defer r.resetHealSoon() // R5 B-1: the "falta BIOS" badge must not wait 5 s after an import
	base := filepath.Base(src)
	if asName != "" {
		base, relDirHint = asName, ""
	}
	low := strings.ToLower(base)
	res := BiosInstall{Name: base}

	// Cores ask for arcade BIOS zips by their lowercase MAME name, and Linux file names are case sensitive,
	// so PGM.ZIP from a Windows or Android dump must be stored as pgm.zip.
	outName := base
	if biosZipIgnore[low] {
		outName = low
	}
	destRel := outName
	entry, known := findBiosEntry(low)
	switch {
	case known:
		destRel = entry.File
	case biosSubdirs[strings.ToLower(relDirHint)]:
		destRel = path.Join(strings.ToLower(relDirHint), outName)
	}
	res.Dest = destRel
	dst := filepath.Join(r.BiosDir(), filepath.FromSlash(destRel))
	copied, err := copyFile(src, dst)
	if err != nil {
		return res, err
	}
	res.Copied = copied

	if isArcadeBiosZip(low) && low != "neogeo.zip" {
		for _, sub := range []string{"fbneo", "mame2003-plus"} {
			if _, rerr := copyFile(dst, filepath.Join(r.BiosDir(), sub, outName)); rerr != nil {
				return res, rerr
			}
		}
	}
	if low == "neogeo.zip" {
		_ = EnsureUniversalNeoGeoBios(dst, r.NeoGeoReplicaTargets()...)
	}

	res.Verified = "unverified"
	if strings.HasSuffix(low, ".zip") {
		if zr, zerr := zip.OpenReader(dst); zerr != nil {
			res.Verified = "bad_zip"
			res.Warning = fmt.Sprintf("%s: el zip esta danado o incompleto (%v)", base, zerr)
		} else {
			_ = zr.Close()
		}
	}
	if known && len(entry.MD5) > 0 && res.Verified != "bad_zip" {
		sum, serr := fileMD5(dst)
		switch {
		case serr != nil:
			return res, serr
		case containsString(entry.MD5, sum):
			res.Verified = "ok"
		default:
			res.Verified = "mismatch"
			res.Warning = fmt.Sprintf("%s: la suma de control no coincide con la conocida (otra version o archivo danado). Se copio igual.", base)
		}
	}
	return res, nil
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

// BiosTreeReport summarizes ImportBiosTree.
type BiosTreeReport struct {
	Copied   int      `json:"copied"`
	Skipped  int      `json:"skipped"`
	Failed   int      `json:"failed"`
	Errors   []string `json:"errors,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

// ImportBiosTree installs the firmware files found under srcDir, keeping sub-folders such as dc/ and fbneo/.
// With all=false only files the catalog or the known-BIOS list names are installed; with all=true every file is
// (used for bundles that name their bios_dir explicitly). The walk goes at most 3 folders deep.
func (r *Repository) ImportBiosTree(srcDir string, all bool) BiosTreeReport {
	var rep BiosTreeReport
	if err := os.MkdirAll(r.BiosDir(), 0o755); err != nil {
		rep.Failed++
		rep.Errors = append(rep.Errors, "bios: "+err.Error())
		return rep
	}
	root := filepath.Clean(srcDir)
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return nil
			}
			rep.Failed++
			rep.Errors = append(rep.Errors, filepath.Base(p)+": "+err.Error())
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		depth := 0
		if rel != "." {
			depth = strings.Count(rel, string(filepath.Separator)) + 1
		}
		if d.IsDir() {
			if p != root && (strings.HasPrefix(d.Name(), ".") || depth > 3) {
				return filepath.SkipDir
			}
			// blueMSX needs its whole "Machines" folder, not single known files.
			if p != root && strings.EqualFold(d.Name(), "machines") {
				c, f := r.copyBiosFolder(p, filepath.Join(r.BiosDir(), "Machines"))
				rep.Copied += c
				for _, e := range f {
					rep.Failed++
					if len(rep.Errors) < maxReportErrors {
						rep.Errors = append(rep.Errors, e)
					}
				}
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		low := strings.ToLower(d.Name())
		if !all && !knownBiosFiles[low] && !biosZipIgnore[low] {
			return nil
		}
		hint := ""
		if dir := filepath.Dir(rel); dir != "." {
			hint = filepath.Base(dir)
		}
		res, ierr := r.InstallBios(p, hint)
		switch {
		case ierr != nil:
			rep.Failed++
			if len(rep.Errors) < maxReportErrors {
				rep.Errors = append(rep.Errors, d.Name()+": "+ierr.Error())
			}
		case res.Copied:
			rep.Copied++
		default:
			rep.Skipped++
		}
		if res.Warning != "" && len(rep.Warnings) < maxReportErrors {
			rep.Warnings = append(rep.Warnings, res.Warning)
		}
		return nil
	})
	r.InvalidateCache()
	return rep
}

// copyBiosFolder copies a whole firmware folder (files only, at most 2000) and reports how many files were new.
func (r *Repository) copyBiosFolder(src, dst string) (int, []string) {
	copied, seen := 0, 0
	var errs []string
	_ = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if seen++; seen > 2000 {
			return filepath.SkipAll
		}
		rel, rerr := filepath.Rel(src, p)
		if rerr != nil {
			return nil
		}
		ok, cerr := copyFile(p, filepath.Join(dst, rel))
		if cerr != nil {
			errs = append(errs, rel+": "+cerr.Error())
		} else if ok {
			copied++
		}
		return nil
	})
	return copied, errs
}

// BiosGap is a firmware requirement that is not met for a system the user has games for.
type BiosGap struct {
	System string   `json:"system"`
	Label  string   `json:"label"`
	Level  string   `json:"level"`
	Files  []string `json:"files"`
}

// BiosGaps lists missing required or recommended firmware for the systems that have at least one game.
func BiosGaps(r *Repository, gameCounts map[string]int) []BiosGap {
	r.healBios()
	var gaps []BiosGap
	for _, spec := range SystemsOrder {
		if gameCounts[spec.Key] == 0 {
			continue
		}
		type need struct {
			level string
			files []string
			met   bool
		}
		groups := map[string]*need{}
		var order []*need
		for _, e := range BiosCatalog {
			if !containsString(e.Systems, spec.Key) || e.Level == BiosOptional || e.DiscOnly {
				continue
			}
			key := e.Group
			if key == "" {
				key = "file:" + e.File
			}
			n := groups[key]
			if n == nil {
				n = &need{level: e.Level}
				groups[key] = n
				order = append(order, n)
			}
			n.files = append(n.files, path.Base(e.File))
			if r.biosEntryPresent(e, "") {
				n.met = true
			}
		}
		for _, n := range order {
			if !n.met {
				gaps = append(gaps, BiosGap{System: spec.Key, Label: spec.Label, Level: n.level, Files: n.files})
			}
		}
	}
	return gaps
}

// IsBiosFileName reports whether a lowercase file name is firmware (catalog, known list or shared arcade BIOS zip).
func IsBiosFileName(lowName string) bool {
	return knownBiosFiles[lowName] || biosZipIgnore[lowName]
}

// biosEntryPresent reports whether the catalog entry is installed (a Dir entry needs a non-empty folder).
func (r *Repository) biosEntryPresent(e BiosEntry, romPath string) bool {
	if e.Dir {
		ents, err := os.ReadDir(filepath.Join(r.BiosDir(), filepath.FromSlash(e.File)))
		return err == nil && len(ents) > 0
	}
	return r.IsBiosPresent(path.Base(e.File), romPath)
}

// MissingRequiredBios lists the firmware files that block sysKey from starting (empty = nothing blocks).
// It joins the spec RequiredBios with every "required" catalog entry of the system; entries of one Group satisfy
// each other, and DiscOnly entries count only when romPath is a disc image.
func (r *Repository) MissingRequiredBios(sysKey, romPath string) []string {
	r.healBiosSoon()
	var missing []string
	add := func(files ...string) {
		for _, f := range files {
			if !containsString(missing, f) {
				missing = append(missing, f)
			}
		}
	}
	if spec, ok := GetSystemSpec(sysKey); ok && spec.RequiredBios != "" && !r.IsBiosPresent(spec.RequiredBios, romPath) {
		add(spec.RequiredBios)
	}
	disc := isDiscExt(strings.ToLower(filepath.Ext(romPath)))
	type need struct {
		files []string
		met   bool
	}
	groups := map[string]*need{}
	var order []*need
	for _, e := range BiosCatalog {
		if e.Level != BiosRequired || !containsString(e.Systems, sysKey) || (e.DiscOnly && !disc) {
			continue
		}
		key := e.Group
		if key == "" {
			key = "file:" + e.File
		}
		n := groups[key]
		if n == nil {
			n = &need{}
			groups[key] = n
			order = append(order, n)
		}
		n.files = append(n.files, path.Base(e.File))
		if r.biosEntryPresent(e, romPath) {
			n.met = true
		}
	}
	for _, n := range order {
		if !n.met {
			add(strings.Join(n.files, " o "))
		}
	}
	return missing
}
