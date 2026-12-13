package arcade

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestCoversEval measures name matching with no network. It needs two local inputs and is skipped without them:
// AEGIS_EVAL_TSV (lines: system-folder <TAB> file name <TAB> 1 if the reference image has a box for it) and
// AEGIS_EVAL_IDX (folder with the <folder>.json lists of names, same format as the cache).
// The result table goes to AEGIS_EVAL_OUT (default: test log).
func TestCoversEval(t *testing.T) {
	tsv, idxDir := os.Getenv("AEGIS_EVAL_TSV"), os.Getenv("AEGIS_EVAL_IDX")
	if tsv == "" || idxDir == "" {
		t.Skip("AEGIS_EVAL_TSV / AEGIS_EVAL_IDX not set")
	}
	dirKey := evalDirKey
	idx := map[string]*folderIndex{}
	load := func(folder string) *folderIndex {
		if fi, ok := idx[folder]; ok {
			return fi
		}
		var fi *folderIndex
		if raw, err := os.ReadFile(filepath.Join(idxDir, folder+".json")); err == nil {
			var fn folderNames
			if json.Unmarshal(raw, &fn) == nil {
				fi = makeFolderIndex(&fn, "eval")
			}
		}
		idx[folder] = fi
		return fi
	}
	raw, err := os.ReadFile(tsv)
	if err != nil {
		t.Fatal(err)
	}
	type row struct{ total, truth, oldHit, newHit, newAndTruth, truthNoNew, newNoTruth, noIndex, snapHit int }
	rows := map[string]*row{}
	var misses []string
	for _, ln := range strings.Split(string(raw), "\n") {
		f := strings.Split(strings.TrimSpace(ln), "\t")
		if len(f) < 3 {
			continue
		}
		key, ok := dirKey[f[0]]
		if !ok {
			continue
		}
		name := f[1]
		stem := stemOf(name)
		r := rows[f[0]]
		if r == nil {
			r = &row{}
			rows[f[0]] = r
		}
		r.total++
		truth := f[2] == "1"
		if truth {
			r.truth++
		}
		title := cleanTitle(key, name)
		// old algorithm: only 13 systems, exact guessed names, first folder only
		if old, ok := oldFolders[key]; ok {
			if fi := load(old); fi != nil {
				for _, c := range BuildScraperCandidates(title, stem) {
					if fi.box.exact[strings.ToLower(c)] != "" {
						r.oldHit++
						break
					}
				}
			}
		}
		extra := []string{}
		if key == "arcade" || key == "neogeo" {
			extra = append(extra, arcadeTitles(stem)...)
		}
		if title != stem {
			extra = append(extra, title)
		}
		hit := false
		anyIdx := false
		for _, folder := range libretroSources[key] {
			fi := load(folder)
			if fi == nil {
				continue
			}
			anyIdx = true
			if n, _ := fi.box.match(stem, extra); n != "" {
				hit = true
				break
			}
		}
		if !hit {
			for _, folder := range libretroSources[key] {
				if fi := load(folder); fi != nil {
					if n, _ := fi.snap.match(stem, extra); n != "" {
						r.snapHit++
						break
					}
				}
			}
		}
		if !anyIdx {
			r.noIndex++
		}
		if hit {
			r.newHit++
			if truth {
				r.newAndTruth++
			} else {
				r.newNoTruth++
			}
		} else if truth {
			r.truthNoNew++
			if len(misses) < 4000 {
				misses = append(misses, f[0]+"\t"+name)
			}
		}
	}
	var keys []string
	for k := range rows {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	sb.WriteString("| carpeta imagen | ROMs | con caratula en imagen | ANTES (0.8.7) | DESPUES (0.8.8) | despues y en imagen | en imagen sin acierto | sin lista | rescate con fotos |\n|---|---|---|---|---|---|---|---|---|\n")
	var tot row
	for _, k := range keys {
		r := rows[k]
		fmt.Fprintf(&sb, "| %s | %d | %d | %d | %d | %d | %d | %d | %d |\n", k, r.total, r.truth, r.oldHit, r.newHit, r.newAndTruth, r.truthNoNew, r.noIndex, r.snapHit)
		tot.total += r.total
		tot.truth += r.truth
		tot.oldHit += r.oldHit
		tot.newHit += r.newHit
		tot.newAndTruth += r.newAndTruth
		tot.truthNoNew += r.truthNoNew
		tot.noIndex += r.noIndex
		tot.snapHit += r.snapHit
	}
	fmt.Fprintf(&sb, "| **TOTAL** | %d | %d | %d | %d | %d | %d | %d | %d |\n", tot.total, tot.truth, tot.oldHit, tot.newHit, tot.newAndTruth, tot.truthNoNew, tot.noIndex, tot.snapHit)
	if out := os.Getenv("AEGIS_EVAL_OUT"); out != "" {
		_ = os.WriteFile(out, []byte(sb.String()), 0o644)
		_ = os.WriteFile(out+".misses.tsv", []byte(strings.Join(misses, "\n")), 0o644)
	} else {
		t.Log("\n" + sb.String())
	}
}

// oldFolders is the 0.8.7 table (13 systems) used to measure "before".
var oldFolders = map[string]string{
	"arcade": "FBNeo - Arcade Games", "neogeo": "SNK - Neo Geo", "nes": "Nintendo - Nintendo Entertainment System",
	"snes": "Nintendo - Super Nintendo Entertainment System", "gb": "Nintendo - Game Boy", "gbc": "Nintendo - Game Boy Color",
	"gba": "Nintendo - Game Boy Advance", "genesis": "Sega - Mega Drive - Genesis", "sms": "Sega - Master System - Mark III",
	"gg": "Sega - Game Gear", "pce": "NEC - PC Engine - TurboGrafx 16", "ps1": "Sony - PlayStation", "atari2600": "Atari - 2600",
}

// evalDirKey maps a folder of the reference image to an AegisOS system key.
var evalDirKey = map[string]string{"nes": "nes", "snes": "snes", "megadrive": "genesis", "atari2600": "atari2600", "gbc": "gbc",
	"msx": "msx", "msx2": "msx", "gb": "gb", "mame": "arcade", "verticalarcade": "arcade", "mastersystem": "sms",
	"pcengine": "pce", "gba": "gba", "gamegear": "gg", "fds": "fds", "colecovision": "colecovision",
	"intellivision": "intellivision", "neogeo": "neogeo", "atari5200": "atari5200", "psx": "ps1", "wswanc": "wswan",
	"n64": "n64", "lynx": "lynx", "vectrex": "vectrex", "ngpc": "ngpc", "sg1000": "sg1000", "atari7800": "atari7800",
	"cps2": "arcade", "cps1": "arcade", "cps3": "arcade", "arcade": "arcade", "kofhacks": "arcade",
	"streetfighterhacks": "arcade", "mortalkombat": "arcade", "sega32x": "sega32x", "virtualboy": "virtualboy",
	"ngp": "ngp", "supergrafx": "supergrafx", "dreamcast": "dreamcast", "naomi": "naomi", "atomiswave": "atomiswave",
	"psp": "psp", "segacd": "segacd"}
