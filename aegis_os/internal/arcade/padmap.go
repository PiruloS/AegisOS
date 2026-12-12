package arcade

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"aegis/internal/uinput"
)

// Per-pad settings the user keeps: a mapping for a pad SDL does not know, "swap A/B" (global and per pad), and
// the order of players 1 to 4. They live in one JSON file (Launcher.PadStorePath, default
// ConfigRoot/aegis_pads.json) and are used at every launch by padSetup.

var (
	reGUID    = regexp.MustCompile(`^[0-9a-f]{32}$`)
	reMapVal  = regexp.MustCompile(`^[+-]?(b\d{1,2}|a\d|h\d\.\d{1,2})~?$`)
	mapFields = map[string]bool{
		"a": true, "b": true, "x": true, "y": true, "back": true, "guide": true, "start": true,
		"leftstick": true, "rightstick": true, "leftshoulder": true, "rightshoulder": true,
		"dpup": true, "dpdown": true, "dpleft": true, "dpright": true,
		"leftx": true, "lefty": true, "rightx": true, "righty": true, "lefttrigger": true, "righttrigger": true,
		"misc1": true, "paddle1": true, "paddle2": true, "paddle3": true, "paddle4": true, "touchpad": true,
	}
)

// PadSettings is the saved file. Keys of Pads are SDL GUIDs in lowercase.
type PadSettings struct {
	SwapAB bool                `json:"swap_ab"`         // global: swap A and B for every pad
	Pads   map[string]PadEntry `json:"pads,omitempty"`  // by GUID
	Order  []string            `json:"order,omitempty"` // GUID of player 1..4; "" = automatic
}

// PadEntry is what is saved for one model of pad.
type PadEntry struct {
	Name    string `json:"name,omitempty"`
	Mapping string `json:"mapping,omitempty"` // SDL mapping without GUID and name: "a:b0,b:b1,..."
	SwapAB  *bool  `json:"swap_ab,omitempty"` // nil = follow the global switch
}

// NormalizeGUID lowercases a GUID and checks it is 32 hex digits.
func NormalizeGUID(g string) (string, error) {
	g = strings.ToLower(strings.TrimSpace(g))
	if !reGUID.MatchString(g) {
		return "", errors.New("invalid_guid")
	}
	return g, nil
}

// ValidateMapping checks an SDL mapping body ("a:b0,b:b1,dpup:h0.1,platform:Linux"). It returns the cleaned text.
func ValidateMapping(m string) (string, error) {
	var out []string
	n := 0
	for _, part := range strings.Split(m, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, ":")
		if !ok {
			return "", errors.New("invalid_mapping")
		}
		if k == "platform" {
			continue // always written as Linux
		}
		if !mapFields[k] || !reMapVal.MatchString(v) {
			return "", fmt.Errorf("invalid_mapping: %s", part)
		}
		out = append(out, k+":"+v)
		n++
	}
	if n < 4 || len(out) > 40 {
		return "", errors.New("invalid_mapping")
	}
	return strings.Join(out, ","), nil
}

// PadStore reads and writes the pad settings file. It is safe for concurrent use.
type PadStore struct {
	Path string
}

// padFileMu guards every read-modify-write of a pads file. It is one lock for all stores (and for ReplacePadsFile,
// which the bundle import uses), so two writers never share the .tmp name.
var padFileMu sync.Mutex

// Load returns the saved settings; a missing or broken file gives empty settings.
func (s *PadStore) Load() PadSettings {
	padFileMu.Lock()
	defer padFileMu.Unlock()
	return s.loadLocked()
}

func (s *PadStore) loadLocked() PadSettings {
	var ps PadSettings
	if raw, err := os.ReadFile(s.Path); err == nil && len(raw) < 1<<20 {
		_ = json.Unmarshal(raw, &ps)
	}
	if ps.Pads == nil {
		ps.Pads = map[string]PadEntry{}
	}
	return ps
}

// Update loads, changes and saves the settings in one locked step (temp file + rename).
func (s *PadStore) Update(fn func(*PadSettings) error) error {
	padFileMu.Lock()
	defer padFileMu.Unlock()
	ps := s.loadLocked()
	if err := fn(&ps); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(ps, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return err
	}
	return writePadsLocked(s.Path, raw)
}

func writePadsLocked(path string, raw []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	if err := renameRetry(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// renameRetry is os.Rename with a few short retries on Windows, where a scanner or an open handle can hold a file for
// a moment. shortcut: on Linux (the real target) one try is enough.
func renameRetry(oldp, newp string) error {
	err := os.Rename(oldp, newp)
	for i := 0; i < 8 && err != nil && runtime.GOOS == "windows"; i++ {
		time.Sleep(25 * time.Millisecond)
		err = os.Rename(oldp, newp)
	}
	return err
}

// ReplacePadsFile writes raw as the pads file at path under the same lock as PadStore.Update.
func ReplacePadsFile(path string, raw []byte) error {
	padFileMu.Lock()
	defer padFileMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writePadsLocked(path, raw)
}

// WithPadsLock runs fn while no PadStore write can happen (copy or restore the pads file).
func WithPadsLock(fn func()) {
	padFileMu.Lock()
	defer padFileMu.Unlock()
	fn()
}

// SetCustomMapping saves a mapping for the pad with this GUID (an unknown pad). name is only a label.
func (s *PadStore) SetCustomMapping(guid, name, mapping string) error {
	g, err := NormalizeGUID(guid)
	if err != nil {
		return err
	}
	m, err := ValidateMapping(mapping)
	if err != nil {
		return err
	}
	name = strings.NewReplacer(",", " ", "\n", " ", "\r", " ").Replace(strings.TrimSpace(name))
	if name == "" {
		name = "Aegis custom pad"
	}
	if r := []rune(name); len(r) > 60 { // by runes: never cut a UTF-8 character in half
		name = string(r[:60])
	}
	return s.Update(func(ps *PadSettings) error {
		e := ps.Pads[g]
		e.Name, e.Mapping = name, m
		ps.Pads[g] = e
		return nil
	})
}

// ClearCustomMapping removes the saved mapping of a pad (its swap setting stays).
func (s *PadStore) ClearCustomMapping(guid string) error {
	g, err := NormalizeGUID(guid)
	if err != nil {
		return err
	}
	return s.Update(func(ps *PadSettings) error {
		e := ps.Pads[g]
		e.Mapping = ""
		if e.SwapAB == nil {
			delete(ps.Pads, g)
		} else {
			ps.Pads[g] = e
		}
		return nil
	})
}

// SetSwapAB sets the global switch.
func (s *PadStore) SetSwapAB(on bool) error {
	return s.Update(func(ps *PadSettings) error { ps.SwapAB = on; return nil })
}

// SetPadSwapAB sets the switch of one pad. nil goes back to "follow the global switch".
func (s *PadStore) SetPadSwapAB(guid string, on *bool) error {
	g, err := NormalizeGUID(guid)
	if err != nil {
		return err
	}
	return s.Update(func(ps *PadSettings) error {
		e := ps.Pads[g]
		e.SwapAB = on
		if e.SwapAB == nil && e.Mapping == "" {
			delete(ps.Pads, g)
		} else {
			ps.Pads[g] = e
		}
		return nil
	})
}

// SetOrder saves the GUID of players 1 to 4 ("" = automatic). Fewer than 4 entries are padded with "".
func (s *PadStore) SetOrder(order []string) error {
	if len(order) > uinput.PadSlots {
		return errors.New("too_many_players")
	}
	clean := make([]string, uinput.PadSlots)
	for i, g := range order {
		if strings.TrimSpace(g) == "" {
			continue
		}
		n, err := NormalizeGUID(g)
		if err != nil {
			return err
		}
		clean[i] = n
	}
	return s.Update(func(ps *PadSettings) error {
		ps.Order = clean
		for _, g := range clean {
			if g != "" {
				return nil
			}
		}
		ps.Order = nil // all automatic
		return nil
	})
}

// SwapFor says whether the pad with this GUID plays with A and B swapped.
func (ps PadSettings) SwapFor(guid string) bool {
	if e, ok := ps.Pads[strings.ToLower(guid)]; ok && e.SwapAB != nil {
		return *e.SwapAB
	}
	return ps.SwapAB
}

// MappingLines returns one SDL database line per saved mapping, sorted, ready to append to the merged file.
func (ps PadSettings) MappingLines() string {
	var keys []string
	for g, e := range ps.Pads {
		if e.Mapping != "" && reGUID.MatchString(g) {
			keys = append(keys, g)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, g := range keys {
		e := ps.Pads[g]
		name := e.Name
		if name == "" {
			name = "Aegis custom pad"
		}
		fmt.Fprintf(&b, "%s,%s,%s,platform:Linux,\n", g, name, e.Mapping)
	}
	return b.String()
}

// SwapABConfig returns the retroarch.cfg lines that swap RetroPad B and A for the players whose pad swaps.
// players[p] is the pad of player p+1; swapped[p] says that player swaps.
func SwapABConfig(swapped []bool) string {
	var b strings.Builder
	for p, sw := range swapped {
		if !sw {
			continue
		}
		pre := "input_player" + strconv.Itoa(p+1) + "_"
		// Default: RetroPad b = SDL A, RetroPad a = SDL B. Swapped: the other way round.
		fmt.Fprintf(&b, "%sb_btn = \"%d\"\n", pre, uinput.SDLButtonB)
		fmt.Fprintf(&b, "%sa_btn = \"%d\"\n", pre, uinput.SDLButtonA)
	}
	return b.String()
}

// GUIDFromInput builds the SDL2 Linux GUID of a pad from its USB / Bluetooth ids (as /proc/bus/input/devices lists them).
func GUIDFromInput(bus, vendor, product, version uint16) string {
	le := func(v uint16) string { return fmt.Sprintf("%02x%02x", v&0xff, v>>8) }
	return le(bus) + "0000" + le(vendor) + "0000" + le(product) + "0000" + le(version) + "0000"
}

var (
	reProcI = regexp.MustCompile(`^I: Bus=([0-9a-fA-F]{4}) Vendor=([0-9a-fA-F]{4}) Product=([0-9a-fA-F]{4}) Version=([0-9a-fA-F]{4})`)
	reProcN = regexp.MustCompile(`^N: Name="(.*)"`)
)

// ParseProcInputGUIDs reads /proc/bus/input/devices and returns pad name -> SDL GUID for every device that has a
// joystick handler (jsN). It is the way to get a GUID when "aegis-ui --list-pads" prints no third column.
func ParseProcInputGUIDs(text string) map[string]string {
	out := map[string]string{}
	var guid, name string
	flush := func(handlers string) {
		if guid != "" && name != "" && strings.Contains(handlers, " js") {
			if _, dup := out[name]; !dup {
				out[name] = guid
			}
		}
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "":
			guid, name = "", ""
		case strings.HasPrefix(line, "I:"):
			if m := reProcI.FindStringSubmatch(line); m != nil {
				p := func(s string) uint16 { v, _ := strconv.ParseUint(s, 16, 16); return uint16(v) }
				guid = GUIDFromInput(p(m[1]), p(m[2]), p(m[3]), p(m[4]))
			}
		case strings.HasPrefix(line, "N:"):
			if m := reProcN.FindStringSubmatch(line); m != nil {
				name = m[1]
			}
		case strings.HasPrefix(line, "H:"):
			flush(strings.TrimPrefix(line, "H:"))
		}
	}
	return out
}

// OrderPlayers applies the saved order on top of the automatic assignment base (from AssignPlayers).
//
//   - A slot a phone holds stays as it is, before anything else is placed (the phone screen says "Jugador N").
//   - The saved GUIDs that are connected keep their relative order, packed into the lowest free slots: a saved
//     pad that is not connected does not leave its slot empty (order [A,B] with only B -> B is player 1).
//     An empty entry ("") is "automatic" and keeps its place in the order.
//   - The other slots get the remaining pads of base, in the automatic order.
func OrderPlayers(base []int, pads []PadInfo, phoneSlots []int, order []string) []int {
	if base == nil || len(order) == 0 {
		return base
	}
	virtual := map[int]bool{}
	for _, pad := range pads {
		if virtualPadSlot(pad.Name) > 0 {
			virtual[pad.Index] = true
		}
	}
	out := make([]int, len(base))
	set := make([]bool, len(base)) // slot decided
	used := map[int]bool{}
	for _, s := range phoneSlots {
		if s >= 1 && s <= len(base) && virtual[base[s-1]] {
			out[s-1], set[s-1] = base[s-1], true
			used[base[s-1]] = true
		}
	}
	shift, placed := 0, 0
	for p := 0; p < len(order) && p < len(base); p++ {
		g := strings.ToLower(order[p])
		if g == "" || set[p] {
			continue
		}
		pick := -1
		for _, pad := range pads {
			if virtualPadSlot(pad.Name) == 0 && strings.EqualFold(pad.GUID, g) && !used[pad.Index] {
				pick = pad.Index
				break
			}
		}
		if pick < 0 {
			shift++ // saved pad not connected: the ones after it move up
			continue
		}
		t := p - shift
		if t < 0 {
			t = 0
		}
		for t < len(base) && set[t] {
			t++
		}
		if t >= len(base) {
			continue
		}
		out[t], set[t] = pick, true
		used[pick] = true
		placed++
	}
	if placed == 0 {
		return base
	}
	// Free slots get the automatic pads nobody took, in the automatic order.
	var pool []int
	for _, idx := range base {
		if !used[idx] {
			pool = append(pool, idx)
			used[idx] = true // a pad appears once even if base repeats it
		}
	}
	for p := range base {
		if set[p] {
			continue
		}
		if len(pool) > 0 {
			out[p], pool = pool[0], pool[1:]
		} else {
			out[p] = p // no pad left: RetroArch default index
		}
	}
	return out
}
