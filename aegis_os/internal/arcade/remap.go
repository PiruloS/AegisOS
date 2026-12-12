package arcade

// Wave 7: button remap per console and per game, written as RetroArch ".rmp" files.
//
// The choices live in <state dir>/remaps/ as small JSON files (global.json, sys-<console>.json, game-<hash>.json;
// the game name only goes inside the file, so no name can write outside the folder). At each launch the layers are
// merged (game > console > global) and written to a folder of the launch: <core>/<core>.rmp for the whole core and
// <core>/<game>.rmp for the game. RetroArch is pointed at it with input_remapping_directory.
// Shortcut: a core shared by two consoles (genesis_plus_gx) shares the core file; the game file is exact.

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// retroButtons are the RetroPad buttons and their RetroArch ids (RETRO_DEVICE_ID_JOYPAD_*).
var retroButtons = map[string]int{
	"b": 0, "y": 1, "select": 2, "start": 3, "up": 4, "down": 5, "left": 6, "right": 7,
	"a": 8, "x": 9, "l": 10, "r": 11, "l2": 12, "r2": 13, "l3": 14, "r3": 15,
}

// remapOrder is the order the lines are written in.
var remapOrder = []string{"b", "y", "select", "start", "up", "down", "left", "right", "a", "x", "l", "r", "l2", "r2", "l3", "r3"}

// ErrInvalidMapping and ErrInvalidPlayer are the errors of remap_save.
var (
	ErrInvalidMapping = errors.New("invalid_mapping")
	ErrInvalidPlayer  = errors.New("invalid_player")
)

// Remap is one layer: player ("1".."4") -> {button pressed: button the game gets, or "none"}.
type Remap struct {
	Scope   string                       `json:"scope"`
	System  string                       `json:"system,omitempty"`
	File    string                       `json:"file,omitempty"`
	Players map[string]map[string]string `json:"players"`
}

// ValidateRemap checks one player's mapping and returns a copy.
func ValidateRemap(player int, m map[string]string) (map[string]string, error) {
	if player < 1 || player > 4 {
		return nil, ErrInvalidPlayer
	}
	if len(m) == 0 || len(m) > len(retroButtons) {
		return nil, ErrInvalidMapping
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		k, v = strings.ToLower(strings.TrimSpace(k)), strings.ToLower(strings.TrimSpace(v))
		if _, ok := retroButtons[k]; !ok {
			return nil, ErrInvalidMapping
		}
		if _, ok := retroButtons[v]; !ok && v != "none" {
			return nil, ErrInvalidMapping
		}
		out[k] = v
	}
	return out, nil
}

// RemapStore is the folder of remap files.
type RemapStore struct {
	Dir string
	mu  sync.Mutex
}

func (s *RemapStore) file(scope, system, file string) string {
	switch scope {
	case ScopeGlobal:
		return filepath.Join(s.Dir, "global.json")
	case ScopeSystem:
		return filepath.Join(s.Dir, "sys-"+system+".json")
	}
	h := sha1.Sum([]byte(GameKey(system, file)))
	return filepath.Join(s.Dir, "game-"+hex.EncodeToString(h[:8])+".json")
}

func (s *RemapStore) read(path string) Remap {
	var r Remap
	if info, err := os.Stat(path); err == nil && info.Size() < 1<<20 {
		if raw, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(raw, &r)
		}
	}
	r.Players = cleanPlayers(r.Players)
	return r
}

// cleanPlayers keeps only players 1..4 and buttons that pass ValidateRemap (the file can come from a backup).
func cleanPlayers(in map[string]map[string]string) map[string]map[string]string {
	out := map[string]map[string]string{}
	for pl, m := range in {
		n, err := strconv.Atoi(pl)
		if err != nil || strconv.Itoa(n) != pl {
			continue
		}
		good := map[string]string{}
		for k, v := range m {
			if c, err := ValidateRemap(n, map[string]string{k: v}); err == nil {
				for kk, vv := range c {
					good[kk] = vv
				}
			}
		}
		if len(good) > 0 {
			out[pl] = good
		}
	}
	return out
}

// Get returns one layer (empty when there is none).
func (s *RemapStore) Get(scope, system, file string) (Remap, error) {
	system, err := checkTarget(scope, system, file)
	if err != nil {
		return Remap{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read(s.file(scope, system, file)), nil
}

// Save replaces the mapping of one player in one layer.
func (s *RemapStore) Save(scope, system, file string, player int, m map[string]string) error {
	system, err := checkTarget(scope, system, file)
	if err != nil {
		return err
	}
	clean, err := ValidateRemap(player, m)
	if err != nil {
		return err
	}
	if s.Dir == "" {
		return errors.New("remap_disabled")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.file(scope, system, file)
	r := s.read(p)
	r.Scope, r.System, r.File = scope, system, file
	r.Players[strconv.Itoa(player)] = clean
	return writeRemap(p, r)
}

func writeRemap(p string, r Remap) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(r, "", "  ")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Clear removes one player of a layer (player 0: the whole layer).
func (s *RemapStore) Clear(scope, system, file string, player int) error {
	system, err := checkTarget(scope, system, file)
	if err != nil {
		return err
	}
	if player < 0 || player > 4 {
		return ErrInvalidPlayer
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.file(scope, system, file)
	r := s.read(p)
	if player > 0 {
		delete(r.Players, strconv.Itoa(player))
	} else {
		r.Players = map[string]map[string]string{}
	}
	if len(r.Players) == 0 {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return writeRemap(p, r)
}

// merged joins the layers of one game, later layers winning button by button.
func (s *RemapStore) merged(system, file string, withGame bool) map[string]map[string]string {
	out := map[string]map[string]string{}
	add := func(r Remap) {
		for pl, m := range r.Players {
			if out[pl] == nil {
				out[pl] = map[string]string{}
			}
			for k, v := range m {
				out[pl][k] = v
			}
		}
	}
	add(s.read(s.file(ScopeGlobal, "", "")))
	if system != "" {
		add(s.read(s.file(ScopeSystem, system, "")))
		if withGame && file != "" {
			add(s.read(s.file(ScopeGame, system, file)))
		}
	}
	return out
}

// rmpText writes every button of every player in the map: the ones not remapped keep their own id, so the file
// does not depend on how RetroArch treats a missing key.
func rmpText(m map[string]map[string]string) string {
	players := make([]string, 0, len(m))
	for pl := range m {
		players = append(players, pl)
	}
	sort.Strings(players)
	var b strings.Builder
	for _, pl := range players {
		for _, btn := range remapOrder {
			id := retroButtons[btn]
			if dst, ok := m[pl][btn]; ok {
				if dst == "none" {
					id = -1
				} else {
					id = retroButtons[dst]
				}
			}
			fmt.Fprintf(&b, "input_player%s_btn_%s = \"%d\"\n", pl, btn, id)
		}
	}
	return b.String()
}

// RemapLibNames is the folder name RetroArch uses for each core (the core's library name).
// Shortcut: from memory, to be checked on the ISO; an unknown core falls back to its file name without _libretro.
var RemapLibNames = map[string]string{
	"snes9x_libretro.so": "Snes9x", "fceumm_libretro.so": "FCEUmm", "mupen64plus_next_libretro.so": "Mupen64Plus-Next",
	"mgba_libretro.so": "mGBA", "gambatte_libretro.so": "Gambatte", "mednafen_vb_libretro.so": "Beetle VB",
	"genesis_plus_gx_libretro.so": "Genesis Plus GX", "picodrive_libretro.so": "PicoDrive",
	"mednafen_saturn_libretro.so": "Beetle Saturn", "mednafen_pce_fast_libretro.so": "Beetle PCE Fast",
	"pcsx_rearmed_libretro.so": "PCSX-ReARMed", "ppsspp_libretro.so": "PPSSPP", "flycast_libretro.so": "Flycast",
	"mednafen_ngp_libretro.so": "Beetle NeoGeo Pocket", "mednafen_wswan_libretro.so": "Beetle WonderSwan",
	"stella_libretro.so": "Stella", "atari800_libretro.so": "Atari800", "prosystem_libretro.so": "ProSystem",
	"handy_libretro.so": "Handy", "bluemsx_libretro.so": "blueMSX", "freeintv_libretro.so": "FreeIntv",
	"vecx_libretro.so": "VecX", "fbneo_libretro.so": "FinalBurn Neo", "mame2003_plus_libretro.so": "MAME 2003-Plus",
}

func remapLibName(core string) string {
	core = filepath.Base(core)
	if n, ok := RemapLibNames[core]; ok {
		return n
	}
	return strings.TrimSuffix(core, "_libretro.so")
}

// Materialize writes the remap files of one launch into runDir (emptied first) and reports whether there is
// anything to use. stem is the game file name without extension, as RetroArch names it.
func (s *RemapStore) Materialize(runDir, core, system, file, stem string) bool {
	if s == nil || s.Dir == "" || runDir == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = os.RemoveAll(runDir)
	system = strings.ToLower(system)
	lib := remapLibName(core)
	if lib == "" || strings.ContainsAny(lib, `/\`) {
		return false
	}
	any := false
	write := func(name string, m map[string]map[string]string) {
		if len(m) == 0 {
			return
		}
		d := filepath.Join(runDir, lib)
		if os.MkdirAll(d, 0o755) != nil {
			return
		}
		if os.WriteFile(filepath.Join(d, name+".rmp"), []byte(rmpText(m)), 0o644) == nil {
			any = true
		}
	}
	write(lib, s.merged(system, file, false))
	if _, err := os.Stat(s.file(ScopeGame, system, file)); err == nil && ValidFileName(stem) && file != "" {
		write(stem, s.merged(system, file, true))
	}
	return any
}
