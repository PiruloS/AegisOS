package arcade

import (
	"bufio"
	"fmt"
	"strconv"
	"strings"

	"aegis/internal/uinput"
)

// Any controller, any emulator.
//
// RetroArch reads the pads through SDL2 (input_joypad_driver = "sdl2"). SDL gives every pad it knows the same
// button numbers (A, B, X, Y, Start...), whatever the brand: it knows pads from its own list, from the 754 Linux
// entries of assets/gamecontrollerdb.txt, from ~/.aegis/gamecontrollerdb.txt and, on Linux, makes a mapping by
// itself for any pad that follows the kernel gamepad layout (the phone pads included). RetroArch then turns those
// numbers into its "RetroPad", and every emulator core turns the RetroPad into its own console. So a single set of
// binds lets one Xbox, PlayStation, Switch or 8BitDo pad play NES, Mega Drive, PlayStation or arcade games alike.
//
// RetroPad names are by position, like a SNES pad: b = bottom, a = right, y = left, x = top. SDL names are by
// position like an Xbox pad: A = bottom, B = right, X = left, Y = top.

// retroPadBinds returns the retroarch.cfg lines for players 1 to 4 plus the hotkeys shared by every pad.
func retroPadBinds() string {
	buttons := []struct {
		name string
		idx  int
	}{
		{"b", uinput.SDLButtonA}, {"a", uinput.SDLButtonB}, {"y", uinput.SDLButtonX}, {"x", uinput.SDLButtonY},
		{"select", uinput.SDLButtonBack}, {"start", uinput.SDLButtonStart},
		{"l", uinput.SDLButtonLeftShoulder}, {"r", uinput.SDLButtonRightShoulder},
		{"l3", uinput.SDLButtonLeftStick}, {"r3", uinput.SDLButtonRightStick},
		{"up", uinput.SDLButtonDpadUp}, {"down", uinput.SDLButtonDpadDown},
		{"left", uinput.SDLButtonDpadLeft}, {"right", uinput.SDLButtonDpadRight},
	}
	var b strings.Builder
	b.WriteString("input_joypad_driver = \"sdl2\"\n")
	b.WriteString("input_autodetect_enable = \"true\"\n")
	b.WriteString("input_max_users = \"4\"\n")
	for p := 1; p <= uinput.PadSlots; p++ {
		pre := fmt.Sprintf("input_player%d_", p)
		fmt.Fprintf(&b, "%sjoypad_index = \"%d\"\n", pre, p-1)
		for _, m := range buttons {
			fmt.Fprintf(&b, "%s%s_btn = \"%d\"\n", pre, m.name, m.idx)
		}
		// L2 / R2 are analog triggers in SDL: they are axes 4 and 5, pressed = positive.
		fmt.Fprintf(&b, "%sl2_axis = \"+%d\"\n", pre, uinput.SDLAxisTriggerLeft)
		fmt.Fprintf(&b, "%sr2_axis = \"+%d\"\n", pre, uinput.SDLAxisTriggerRight)
		for _, a := range []struct {
			stick, pair string
			axis        int
		}{
			{"l", "x", uinput.SDLAxisLeftX}, {"l", "y", uinput.SDLAxisLeftY},
			{"r", "x", uinput.SDLAxisRightX}, {"r", "y", uinput.SDLAxisRightY},
		} {
			fmt.Fprintf(&b, "%s%s_%s_plus_axis = \"+%d\"\n", pre, a.stick, a.pair, a.axis)
			fmt.Fprintf(&b, "%s%s_%s_minus_axis = \"-%d\"\n", pre, a.stick, a.pair, a.axis)
		}
	}
	// The same shortcuts on every pad, hold Select and press:
	//   see hotkeyDefs (Start leave, R save, L load, Y menu, left/right slot, X fast forward, A pause, R3 reset).
	fmt.Fprintf(&b, "input_enable_hotkey_btn = \"%d\"\n", uinput.SDLButtonBack)
	for _, h := range hotkeyDefs {
		fmt.Fprintf(&b, "%s_btn = \"%d\"\n", h.CfgKey, h.sdl)
	}
	// 7 = hold Start (RetroArch fixes the hold at 2 s): leave a game with one button and no Select. Select+Start still works.
	b.WriteString("input_quit_gamepad_combo = \"7\"\n")
	// Select+Start is already two buttons held on purpose. Measured in the VM: with "press twice" on, the second
	// Select+Start did not close the game; with it off the first one did.
	b.WriteString("quit_press_twice = \"false\"\n")
	return b.String()
}

// Hotkey is one Select+button shortcut, as the TV shows it (P2-07).
type Hotkey struct {
	Action string `json:"action"` // stable id
	Button string `json:"button"` // what to press together with Select, by Xbox position
	ES     string `json:"es"`     // text for the TV
	EN     string `json:"en"`
	CfgKey string `json:"cfg_key"` // retroarch.cfg key without the "_btn" suffix
	sdl    int
}

// hotkeyDefs is the single list: retroPadBinds writes it and HotkeyList shows it, so they cannot drift apart.
// Key names checked against RetroArch's own retroarch.cfg sample (input_state_slot_increase/decrease,
// input_toggle_fast_forward, input_pause_toggle, input_reset, input_save_state, input_load_state, input_exit_emulator).
// Reset sits on R3 (a stick click) so it is hard to hit by accident.
var hotkeyDefs = []Hotkey{
	{"exit", "Start", "Salir del juego", "Leave the game", "input_exit_emulator", uinput.SDLButtonStart},
	{"save", "R", "Guardar estado", "Save state", "input_save_state", uinput.SDLButtonRightShoulder},
	{"load", "L", "Cargar estado", "Load state", "input_load_state", uinput.SDLButtonLeftShoulder},
	{"menu", "Y", "Menu de RetroArch", "RetroArch menu", "input_menu_toggle", uinput.SDLButtonY},
	{"slot_next", "Derecha", "Ranura de estado +", "State slot +", "input_state_slot_increase", uinput.SDLButtonDpadRight},
	{"slot_prev", "Izquierda", "Ranura de estado -", "State slot -", "input_state_slot_decrease", uinput.SDLButtonDpadLeft},
	{"fast_forward", "X", "Avance rapido (activar/desactivar)", "Fast forward (on/off)", "input_toggle_fast_forward", uinput.SDLButtonX},
	{"pause", "A", "Pausa", "Pause", "input_pause_toggle", uinput.SDLButtonA},
	{"reset", "R3 (clic del stick derecho)", "Reiniciar el juego", "Reset the game", "input_reset", uinput.SDLButtonRightStick},
}

// HotkeyList returns the shortcuts with their texts. Hold Select and press the button.
func HotkeyList() []Hotkey { return append([]Hotkey(nil), hotkeyDefs...) }

// PadInfo is one pad as SDL numbers it (the same order RetroArch's sdl2 driver uses).
type PadInfo struct {
	Index int
	Name  string
	GUID  string // SDL GUID, lowercase; "" when unknown
}

// virtualPadSlot returns 1..4 for "Aegis Virtual Pad N" (a phone slot), or 0 for a physical controller.
func virtualPadSlot(name string) int {
	const pre = "Aegis Virtual Pad "
	if !strings.HasPrefix(name, pre) {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(name, pre)))
	if err != nil || n < 1 || n > uinput.PadSlots {
		return 0
	}
	return n
}

// ParsePadList reads the output of "aegis-ui --list-pads": one "index<TAB>name" line per pad, with an optional
// third column "<TAB>guid" (32 hex digits) when the TV prints it.
func ParsePadList(out string) []PadInfo {
	var pads []PadInfo
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		parts := strings.SplitN(sc.Text(), "\t", 3)
		guid := ""
		if len(parts) == 3 {
			if g, err := NormalizeGUID(parts[2]); err == nil {
				guid = g
			}
			parts = parts[:2]
		}
		if len(parts) != 2 {
			continue
		}
		idx, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil || idx < 0 || idx > 31 {
			continue
		}
		pads = append(pads, PadInfo{Index: idx, Name: strings.TrimSpace(parts[1]), GUID: guid})
	}
	return pads
}

// AssignPlayers picks the pad (SDL index) of players 1 to 4.
//
//   - A player whose number a phone is using keeps that phone (the phone screen says "Jugador N").
//   - The other player numbers go to the physical controllers, in SDL order: with no phone connected the first
//     physical pad is player 1.
//   - Players still free get the idle phone pads, so every player points at a real device.
//
// It returns nil when the list says nothing useful (then the default index = player - 1 stays).
func AssignPlayers(pads []PadInfo, phoneSlots []int) []int {
	if len(pads) == 0 {
		return nil
	}
	virtualIdx := map[int]int{}
	var physical []int
	for _, p := range pads {
		if s := virtualPadSlot(p.Name); s > 0 {
			virtualIdx[s] = p.Index
		} else {
			physical = append(physical, p.Index)
		}
	}
	phone := map[int]bool{}
	for _, s := range phoneSlots {
		if _, ok := virtualIdx[s]; ok {
			phone[s] = true
		}
	}
	out := make([]int, uinput.PadSlots)
	used := map[int]bool{}
	for p := 1; p <= uinput.PadSlots; p++ {
		out[p-1] = -1
		if phone[p] {
			out[p-1] = virtualIdx[p]
			used[virtualIdx[p]] = true
		}
	}
	next := 0
	for p := 1; p <= uinput.PadSlots; p++ {
		if out[p-1] >= 0 {
			continue
		}
		for next < len(physical) && used[physical[next]] {
			next++
		}
		if next < len(physical) {
			out[p-1] = physical[next]
			used[physical[next]] = true
			next++
		}
	}
	for p := 1; p <= uinput.PadSlots; p++ {
		if out[p-1] >= 0 {
			continue
		}
		if idx, ok := virtualIdx[p]; ok && !used[idx] {
			out[p-1] = idx
			used[idx] = true
			continue
		}
		for _, pad := range pads {
			if !used[pad.Index] {
				out[p-1] = pad.Index
				used[pad.Index] = true
				break
			}
		}
		if out[p-1] < 0 {
			out[p-1] = p - 1
		}
	}
	return out
}

// PlayerIndexConfig is the small config RetroArch adds on top of retroarch.cfg for one launch (--appendconfig).
func PlayerIndexConfig(idx []int) string {
	var b strings.Builder
	for p, i := range idx {
		fmt.Fprintf(&b, "input_player%d_joypad_index = \"%d\"\n", p+1, i)
	}
	return b.String()
}
