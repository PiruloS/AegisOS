package remote

import (
	"sort"
	"strings"
)

// retroActions are the RetroArch network commands (UDP 55355) the phone may send. All of them come from the
// "Network Control Interface" page of docs.libretro.com. Left out on purpose: the *_HOLD variants (one UDP packet
// cannot hold a key), recording and streaming (disk and network use), netplay, and the commands that take
// arguments or read and write memory (LOAD_CORE, SET_SHADER, SHOW_MSG, WRITE_CORE_MEMORY...).
var retroActions = map[string]bool{
	// Menu
	"MENU_TOGGLE": true, "MENU_UP": true, "MENU_DOWN": true, "MENU_LEFT": true, "MENU_RIGHT": true, "MENU_A": true, "MENU_B": true,
	// Game
	"QUIT": true, "CLOSE_CONTENT": true, "RESET": true, "PAUSE_TOGGLE": true, "FRAMEADVANCE": true,
	// Speed
	"FAST_FORWARD": true, "SLOWMOTION": true, "REWIND": true,
	// Audio
	"MUTE": true, "VOLUME_UP": true, "VOLUME_DOWN": true,
	// Save states and files
	"SAVE_STATE": true, "LOAD_STATE": true, "STATE_SLOT_PLUS": true, "STATE_SLOT_MINUS": true, "SAVE_FILES": true,
	// Multi-disk games
	"DISK_EJECT_TOGGLE": true, "DISK_NEXT": true, "DISK_PREV": true,
	// Shaders, overlays and cheats
	"SHADER_TOGGLE": true, "SHADER_NEXT": true, "SHADER_PREV": true, "OVERLAY_NEXT": true,
	"CHEAT_TOGGLE": true, "CHEAT_INDEX_PLUS": true, "CHEAT_INDEX_MINUS": true,
	// Capture and display helpers
	"SCREENSHOT": true, "TURBO_FIRE_TOGGLE": true, "GAME_FOCUS_TOGGLE": true, "FPS_TOGGLE": true,
}

// RetroActions lists every allowed RetroArch command, sorted.
func RetroActions() []string {
	out := make([]string, 0, len(retroActions))
	for a := range retroActions {
		out = append(out, a)
	}
	sort.Strings(out)
	return out
}

type keyCombo struct {
	mods []uint16
	code uint16
}

// Linux key codes used by the browser shortcuts.
const (
	kCtrl  = 29
	kShift = 42
	kAlt   = 56
)

// browserActions maps the phone's "Controles web" buttons to the keys Chromium and Brave expect.
// The video_* keys follow the YouTube player shortcuts (j / k / l, c, m, f, Shift+N...); other players may ignore them.
var browserActions = map[string]keyCombo{
	"back":       {[]uint16{kAlt}, 105}, // Alt+Left: history back (Esc does not go back)
	"forward":    {[]uint16{kAlt}, 106}, // Alt+Right
	"reload":     {nil, 63},             // F5
	"address":    {[]uint16{kCtrl}, 38}, // Ctrl+L
	"find":       {[]uint16{kCtrl}, 33}, // Ctrl+F
	"new_tab":    {[]uint16{kCtrl}, 20}, // Ctrl+T
	"close_tab":  {[]uint16{kCtrl}, 17}, // Ctrl+W
	"next_tab":   {[]uint16{kCtrl}, 15}, // Ctrl+Tab
	"prev_tab":   {[]uint16{kCtrl, kShift}, 15},
	"page_up":    {nil, 104},
	"page_down":  {nil, 109},
	"top":        {nil, 102},            // Home
	"bottom":     {nil, 107},            // End
	"zoom_in":    {[]uint16{kCtrl}, 13}, // Ctrl+=
	"zoom_out":   {[]uint16{kCtrl}, 12}, // Ctrl+-
	"zoom_reset": {[]uint16{kCtrl}, 11}, // Ctrl+0
	"fullscreen": {nil, 87},             // F11

	"video_play":       {nil, 37},              // k
	"video_back":       {nil, 36},              // j: back 10 s
	"video_fwd":        {nil, 38},              // l: forward 10 s
	"video_captions":   {nil, 46},              // c
	"video_mute":       {nil, 50},              // m
	"video_fullscreen": {nil, 33},              // f
	"video_faster":     {[]uint16{kShift}, 52}, // Shift+.
	"video_slower":     {[]uint16{kShift}, 51}, // Shift+,
	"video_next":       {[]uint16{kShift}, 49}, // Shift+N
	"video_prev":       {[]uint16{kShift}, 25}, // Shift+P
}

// BrowserAction returns the modifier keys and key to press for a named browser or video action.
func BrowserAction(action string) (mods []uint16, code uint16, ok bool) {
	c, found := browserActions[strings.ToLower(strings.TrimSpace(action))]
	if !found {
		return nil, 0, false
	}
	return c.mods, c.code, true
}

// BrowserActions lists every browser action name, sorted.
func BrowserActions() []string {
	out := make([]string, 0, len(browserActions))
	for a := range browserActions {
		out = append(out, a)
	}
	sort.Strings(out)
	return out
}
