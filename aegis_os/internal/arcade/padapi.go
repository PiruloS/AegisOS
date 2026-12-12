package arcade

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// PadStore returns the store of the user's pad settings for this launcher.
func (l *Launcher) PadStore() *PadStore {
	p := l.PadStorePath
	if p == "" {
		p = filepath.Join(l.ConfigRoot, "aegis_pads.json")
	}
	storeMu.Lock()
	defer storeMu.Unlock()
	if s, ok := storeByPath[p]; ok {
		return s
	}
	s := &PadStore{Path: p}
	storeByPath[p] = s
	return s
}

// One PadStore per path, so two callers never write the same file at once.
var (
	storeMu     sync.Mutex
	storeByPath = map[string]*PadStore{}
)

// padsWithGUID fills the GUID of pads that the list did not give one, from /proc/bus/input/devices.
func (l *Launcher) padsWithGUID(pads []PadInfo) []PadInfo {
	need := false
	for _, p := range pads {
		if p.GUID == "" && virtualPadSlot(p.Name) == 0 {
			need = true
		}
	}
	if !need {
		return pads
	}
	read := l.ReadInputDevices
	if read == nil {
		read = func() string { b, _ := os.ReadFile("/proc/bus/input/devices"); return string(b) }
	}
	names := ParseProcInputGUIDs(read())
	out := make([]PadInfo, len(pads))
	copy(out, pads)
	for i := range out {
		if out[i].GUID == "" {
			out[i].GUID = names[out[i].Name]
		}
	}
	return out
}

// PadStatus is one connected pad for the "Players" screen.
type PadStatus struct {
	Index   int    `json:"index"` // SDL index
	Name    string `json:"name"`
	GUID    string `json:"guid,omitempty"`     // "" when unknown (then it cannot be saved by GUID)
	Virtual bool   `json:"virtual"`            // a phone pad (Aegis Virtual Pad N)
	Player  int    `json:"player"`             // 1..4 as of the next launch, 0 = none
	Known   bool   `json:"known"`              // SDL has a mapping in a database file or a saved one
	Custom  bool   `json:"custom"`             // the user saved a mapping for it
	SwapAB  bool   `json:"swap_ab"`            // A and B are swapped for it (own switch or global)
	OwnSwap *bool  `json:"own_swap,omitempty"` // its own switch; nil = follows the global one
}

// PadsReport is everything the TV needs to draw the pad screens.
type PadsReport struct {
	Pads   []PadStatus `json:"pads"`
	Order  []string    `json:"order"`   // saved GUID of players 1..4 ("" = automatic), always 4 entries
	SwapAB bool        `json:"swap_ab"` // global switch
}

// PadsReport lists the connected pads (SDL order) with their player, mapping and swap state.
func (l *Launcher) PadsReport() PadsReport {
	var slots []int
	if l.PhoneSlots != nil {
		slots = l.PhoneSlots()
	}
	pads := l.currentPads()
	ps := l.PadStore().Load()
	idx := OrderPlayers(AssignPlayers(pads, slots), pads, slots, ps.Order)
	db := l.dbText()
	rep := PadsReport{Pads: []PadStatus{}, Order: make([]string, 4), SwapAB: ps.SwapAB}
	copy(rep.Order, ps.Order)
	for _, p := range pads {
		st := PadStatus{Index: p.Index, Name: p.Name, GUID: p.GUID, Virtual: virtualPadSlot(p.Name) > 0}
		for pl, i := range idx {
			if i == p.Index && st.Player == 0 {
				st.Player = pl + 1
			}
		}
		if st.Virtual {
			st.Known = true
		} else if p.GUID != "" {
			e := ps.Pads[p.GUID]
			st.Custom = e.Mapping != ""
			st.OwnSwap = e.SwapAB
			st.SwapAB = ps.SwapFor(p.GUID)
			st.Known = st.Custom || dbHasGUID(db, p.GUID)
		} else {
			st.SwapAB = ps.SwapAB
		}
		rep.Pads = append(rep.Pads, st)
	}
	return rep
}

// dbText is the lowercase text of every mapping database file.
func (l *Launcher) dbText() string {
	var b strings.Builder
	for _, f := range l.PadDBFiles {
		if raw, err := os.ReadFile(f); err == nil && len(raw) < 4<<20 {
			b.Write(raw)
			b.WriteByte('\n')
		}
	}
	return strings.ToLower(b.String())
}

// currentPads is the connected list with GUIDs. The list is cached for PadListTTL (2 s), so one burst of pad
// commands (a command plus the report it answers with) starts "aegis-ui --list-pads" once, not once per call.
func (l *Launcher) currentPads() []PadInfo {
	ttl := l.PadListTTL
	if ttl == 0 {
		ttl = 2 * time.Second
	}
	now := time.Now
	if l.padNow != nil {
		now = l.padNow
	}
	l.padCacheMu.Lock()
	defer l.padCacheMu.Unlock()
	if ttl > 0 && l.padCacheList != nil && now().Sub(l.padCacheAt) < ttl {
		return append([]PadInfo(nil), l.padCacheList...)
	}
	list := l.ListPads
	if list == nil {
		list = listPadsWithUI
	}
	pads := l.padsWithGUID(list())
	if pads == nil {
		pads = []PadInfo{}
	}
	l.padCacheList, l.padCacheAt = pads, now()
	return append([]PadInfo(nil), pads...)
}

// guidKey is a lowercase GUID without the two parts SDL ignores when it matches a pad with a database line:
// the CRC (bytes 2-3) and the version (bytes 12-13). Anything that is not 32 characters comes back as is.
func guidKey(g string) string {
	g = strings.ToLower(strings.TrimSpace(g))
	if len(g) != 32 {
		return g
	}
	return g[:4] + "0000" + g[8:24] + "0000" + g[28:]
}

// dbHasGUID says whether a lowercase mapping database text has a line for this GUID, SDL's way (see guidKey).
func dbHasGUID(db, guid string) bool {
	want := guidKey(guid)
	if want == "" {
		return false
	}
	for _, line := range strings.Split(db, "\n") {
		first, _, ok := strings.Cut(line, ",")
		if ok && guidKey(first) == want {
			return true
		}
	}
	return false
}

// SetPlayerOrder saves the GUID of players 1..4 ("" = automatic). It is used from the next launch on.
func (l *Launcher) SetPlayerOrder(guids []string) error { return l.PadStore().SetOrder(guids) }

// ClearPlayerOrder goes back to the automatic order.
func (l *Launcher) ClearPlayerOrder() error { return l.PadStore().SetOrder(nil) }

// SetPlayerOrderByIndex saves the order from SDL indexes of the connected pads (-1 = automatic). The pad must
// have a known GUID, because only the GUID survives a restart.
func (l *Launcher) SetPlayerOrderByIndex(idx []int) error {
	pads := l.currentPads()
	guids := make([]string, len(idx))
	for p, i := range idx {
		if i < 0 {
			continue
		}
		found := false
		for _, pad := range pads {
			if pad.Index == i && virtualPadSlot(pad.Name) == 0 {
				if pad.GUID == "" {
					return errors.New("pad_guid_unknown")
				}
				guids[p], found = pad.GUID, true
			}
		}
		if !found {
			return errors.New("pad_not_connected")
		}
	}
	return l.PadStore().SetOrder(guids)
}

// SwapPlayersOrder swaps two players (1..4) in the saved order, using what the player screen shows now.
func (l *Launcher) SwapPlayersOrder(a, b int) error {
	if a < 1 || a > 4 || b < 1 || b > 4 || a == b {
		return errors.New("invalid_player")
	}
	rep := l.PadsReport()
	cur := make([]string, 4)
	for _, p := range rep.Pads {
		if p.Player > 0 && !p.Virtual && p.GUID != "" {
			cur[p.Player-1] = p.GUID
		}
	}
	cur[a-1], cur[b-1] = cur[b-1], cur[a-1]
	return l.PadStore().SetOrder(cur)
}

// SetGlobalSwapAB turns "swap A/B" on or off for every physical pad.
func (l *Launcher) SetGlobalSwapAB(on bool) error { return l.PadStore().SetSwapAB(on) }

// SetPadSwapAB sets "swap A/B" for one pad by GUID; on = nil goes back to following the global switch.
func (l *Launcher) SetPadSwapAB(guid string, on *bool) error {
	return l.PadStore().SetPadSwapAB(guid, on)
}

// SaveCustomMapping saves the mapping of an unknown pad (from the TV's mapping wizard) and uses it from the next launch.
func (l *Launcher) SaveCustomMapping(guid, name, mapping string) error {
	return l.PadStore().SetCustomMapping(guid, name, mapping)
}

// ClearCustomMapping forgets the saved mapping of a pad.
func (l *Launcher) ClearCustomMapping(guid string) error {
	return l.PadStore().ClearCustomMapping(guid)
}
