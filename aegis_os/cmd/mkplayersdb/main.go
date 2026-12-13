// mkplayersdb builds internal/arcade/players_db.bin.gz from libretro-database metadat/maxusers/*.dat and the MAME
// 2003-Plus XML listing (both downloaded by hand; only metadata). Usage:
//
//	go run ./cmd/mkplayersdb -dats <dir with maxusers dats> -mame "<MAME 2003-Plus XML.xml>" -out internal/arcade/players_db.bin.gz [-roms eval_roms.tsv]
//
// With -roms (tab separated: system, file name) it prints the coverage per system.
package main

import (
	"bytes"
	"compress/gzip"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"aegis/internal/arcade"
)

// system key -> dat file (without .dat)
var sections = map[string]string{
	"nes": "Nintendo - Nintendo Entertainment System", "snes": "Nintendo - Super Nintendo Entertainment System",
	"megadrive": "Sega - Mega Drive - Genesis", "atari2600": "Atari - 2600", "gbc": "Nintendo - Game Boy Color",
	"msx": "Microsoft - MSX", "gb": "Nintendo - Game Boy", "mastersystem": "Sega - Master System - Mark III",
	"pcengine": "NEC - PC Engine - TurboGrafx 16", "gba": "Nintendo - Game Boy Advance", "gamegear": "Sega - Game Gear",
	"fds": "Nintendo - Family Computer Disk System", "colecovision": "Coleco - ColecoVision",
	"intellivision": "Mattel - Intellivision", "msx2": "Microsoft - MSX2", "atari5200": "Atari - 5200",
	"wswanc": "Bandai - WonderSwan Color", "wswan": "Bandai - WonderSwan", "n64": "Nintendo - Nintendo 64",
	"lynx": "Atari - Lynx", "ngpc": "SNK - Neo Geo Pocket Color", "ngp": "SNK - Neo Geo Pocket",
	"vectrex": "GCE - Vectrex", "sg1000": "Sega - SG-1000", "atari7800": "Atari - 7800", "sega32x": "Sega - 32X",
	"virtualboy": "Nintendo - Virtual Boy", "supergrafx": "NEC - PC Engine SuperGrafx",
}

var (
	reGame = regexp.MustCompile(`(?s)comment "([^"]*)"\s*users (\d+)`)
	reMame = regexp.MustCompile(`(?s)<game name="([^"]+)"(.*?)</game>`)
	rePl   = regexp.MustCompile(`<input players="(\d+)"`)
)

func main() {
	dats := flag.String("dats", "", "folder with the maxusers .dat files")
	mame := flag.String("mame", "", "MAME 2003-Plus XML")
	out := flag.String("out", "internal/arcade/players_db.bin.gz", "output")
	roms := flag.String("roms", "", "optional list system<TAB>file to measure coverage")
	flag.Parse()
	secs := map[string][]uint32{}
	for sys, f := range sections {
		raw, err := os.ReadFile(filepath.Join(*dats, f+".dat"))
		if err != nil {
			fmt.Fprintln(os.Stderr, "skip", sys, err)
			continue
		}
		for _, m := range reGame.FindAllStringSubmatch(string(raw), -1) {
			n, _ := strconv.Atoi(m[2])
			if k := arcade.PlayersKey(m[1]); k != "" && n > 0 {
				secs[sys] = append(secs[sys], arcade.PlayersDBEntry(k, n))
			}
		}
	}
	if *mame != "" {
		raw, err := os.ReadFile(*mame)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		for _, m := range reMame.FindAllStringSubmatch(string(raw), -1) {
			if p := rePl.FindStringSubmatch(m[2]); p != nil {
				n, _ := strconv.Atoi(p[1])
				if n > 0 {
					secs["arcade"] = append(secs["arcade"], arcade.PlayersDBEntry(strings.ToLower(m[1]), n))
				}
			}
		}
	}
	bin := arcade.EncodePlayersDB(secs)
	var gz bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	zw.Write(bin)
	zw.Close()
	if err := os.WriteFile(*out, gz.Bytes(), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("wrote %s: %d bytes gz (%d raw)\n", *out, gz.Len(), len(bin))
	if *roms != "" {
		coverage(*roms)
	}
}

func coverage(path string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	tot, hit := map[string]int{}, map[string]int{}
	dist := map[int]int{}
	for _, l := range strings.Split(string(raw), "\n") {
		f := strings.Split(strings.TrimRight(l, "\r"), "\t")
		if len(f) < 2 {
			continue
		}
		tot[f[0]]++
		if n := arcade.LookupPlayers(f[0], f[1]); n > 0 {
			hit[f[0]]++
			dist[n]++
		}
	}
	keys := make([]string, 0, len(tot))
	for k := range tot {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return tot[keys[i]] > tot[keys[j]] })
	T, H := 0, 0
	for _, k := range keys {
		fmt.Printf("%s\t%d\t%d\t%d%%\n", k, tot[k], hit[k], 100*hit[k]/tot[k])
		T += tot[k]
		H += hit[k]
	}
	fmt.Printf("TOTAL\t%d\t%d\t%.1f%%\tdist %v\n", T, H, 100*float64(H)/float64(T), dist)
}
