// Package remote implements the Aegis OS WebSocket/TCP/HTTP remote control protocol.
package remote

import (
	"strings"
	"unicode"
)

var androidToLinuxKey = map[int]uint16{
	3:   172, // KEYCODE_HOME -> KEY_HOMEPAGE
	4:   1,   // KEYCODE_BACK -> KEY_ESC
	7:   11,  // 0
	8:   2,   // 1
	9:   3,   // 2
	10:  4,   // 3
	11:  5,   // 4
	12:  6,   // 5
	13:  7,   // 6
	14:  8,   // 7
	15:  9,   // 8
	16:  10,  // 9
	19:  103, // DPAD_UP -> KEY_UP
	20:  108, // DPAD_DOWN -> KEY_DOWN
	21:  105, // DPAD_LEFT -> KEY_LEFT
	22:  106, // DPAD_RIGHT -> KEY_RIGHT
	23:  28,  // DPAD_CENTER -> KEY_ENTER
	24:  115, // VOLUME_UP
	25:  114, // VOLUME_DOWN
	26:  116, // POWER
	29:  30,  // A
	30:  48,  // B
	31:  46,  // C
	32:  32,  // D
	33:  18,  // E
	34:  33,  // F
	35:  34,  // G
	36:  35,  // H
	37:  23,  // I
	38:  36,  // J
	39:  37,  // K
	40:  38,  // L
	41:  50,  // M
	42:  49,  // N
	43:  24,  // O
	44:  25,  // P
	45:  16,  // Q
	46:  19,  // R
	47:  31,  // S
	48:  20,  // T
	49:  22,  // U
	50:  47,  // V
	51:  17,  // W
	52:  45,  // X
	53:  21,  // Y
	54:  44,  // Z
	55:  51,  // COMMA
	56:  52,  // PERIOD
	61:  15,  // TAB
	62:  57,  // SPACE
	66:  28,  // ENTER
	67:  14,  // DEL -> KEY_BACKSPACE
	69:  12,  // MINUS
	70:  13,  // EQUALS
	76:  53,  // SLASH
	82:  139, // MENU -> KEY_MENU
	85:  164, // MEDIA_PLAY_PAUSE
	86:  128, // MEDIA_STOP
	87:  163, // MEDIA_NEXT
	88:  165, // MEDIA_PREVIOUS
	89:  168, // MEDIA_REWIND
	90:  208, // MEDIA_FAST_FORWARD
	111: 1,   // ESCAPE
	164: 113, // VOLUME_MUTE
	166: 402, // CHANNEL_UP
	167: 403, // CHANNEL_DOWN
}

// AndroidKeyToLinux converts an Android KeyEvent.KEYCODE_* to Linux KEY_*.
func AndroidKeyToLinux(code int) (uint16, bool) {
	v, ok := androidToLinuxKey[code]
	return v, ok
}

// ResolveMediaAction maps remote media action strings to Linux KEY_* codes.
func ResolveMediaAction(action string) uint16 {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "next":
		return 163
	case "prev":
		return 165
	case "stop":
		return 128
	case "rew":
		return 168
	case "ff":
		return 208
	default:
		return 164 // KEY_PLAYPAUSE
	}
}

// ValidateRetroAction checks allowed RetroArch network commands.
func ValidateRetroAction(action string) bool {
	return retroActions[action]
}

// MapLaunchPackage converts the "pkg" of a launch command to an Aegis target. An app id (from the "apps" command)
// passes through. The two com.* names are only for phones with the APK 1.2.3 or older.
func MapLaunchPackage(pkg string) string {
	switch strings.TrimSpace(pkg) {
	case "com.retroarch":
		return "retroarch"
	case "com.phlox.tvwebbrowser":
		return "browser"
	case "settings":
		return "settings"
	default:
		return strings.TrimSpace(pkg)
	}
}

var latinFold = map[rune]rune{
	'á': 'a', 'à': 'a', 'ä': 'a', 'â': 'a',
	'Á': 'A', 'À': 'A', 'Ä': 'A', 'Â': 'A',
	'é': 'e', 'è': 'e', 'ë': 'e', 'ê': 'e',
	'É': 'E', 'È': 'E', 'Ë': 'E', 'Ê': 'E',
	'í': 'i', 'ì': 'i', 'ï': 'i', 'î': 'i',
	'Í': 'I', 'Ì': 'I', 'Ï': 'I', 'Î': 'I',
	'ó': 'o', 'ò': 'o', 'ö': 'o', 'ô': 'o',
	'Ó': 'O', 'Ò': 'O', 'Ö': 'O', 'Ô': 'O',
	'ú': 'u', 'ù': 'u', 'ü': 'u', 'û': 'u',
	'Ú': 'U', 'Ù': 'U', 'Ü': 'U', 'Û': 'U',
	'ñ': 'n', 'Ñ': 'N', 'ç': 'c', 'Ç': 'C',
}

var usCharKey = map[rune]struct {
	shift bool
	code  uint16
}{
	'a': {false, 30}, 'b': {false, 48}, 'c': {false, 46}, 'd': {false, 32},
	'e': {false, 18}, 'f': {false, 33}, 'g': {false, 34}, 'h': {false, 35},
	'i': {false, 23}, 'j': {false, 36}, 'k': {false, 37}, 'l': {false, 38},
	'm': {false, 50}, 'n': {false, 49}, 'o': {false, 24}, 'p': {false, 25},
	'q': {false, 16}, 'r': {false, 19}, 's': {false, 31}, 't': {false, 20},
	'u': {false, 22}, 'v': {false, 47}, 'w': {false, 17}, 'x': {false, 45},
	'y': {false, 21}, 'z': {false, 44},
	'1': {false, 2}, '2': {false, 3}, '3': {false, 4}, '4': {false, 5},
	'5': {false, 6}, '6': {false, 7}, '7': {false, 8}, '8': {false, 9},
	'9': {false, 10}, '0': {false, 11},
	'!': {true, 2}, '@': {true, 3}, '#': {true, 4}, '$': {true, 5},
	'%': {true, 6}, '^': {true, 7}, '&': {true, 8}, '*': {true, 9},
	'(': {true, 10}, ')': {true, 11},
	' ': {false, 57}, '-': {false, 12}, '_': {true, 12},
	'=': {false, 13}, '+': {true, 13},
	'[': {false, 26}, '{': {true, 26}, ']': {false, 27}, '}': {true, 27},
	'\\': {false, 43}, '|': {true, 43},
	';': {false, 39}, ':': {true, 39}, '\'': {false, 40}, '"': {true, 40},
	',': {false, 51}, '<': {true, 51}, '.': {false, 52}, '>': {true, 52},
	'/': {false, 53}, '?': {true, 53},
}

// CharToLinuxKey folds Latin accents and returns (shift, Linux KEY_*).
func CharToLinuxKey(r rune) (bool, uint16, bool) {
	if mapped, ok := latinFold[r]; ok {
		r = mapped
	}
	if unicode.IsUpper(r) {
		low := unicode.ToLower(r)
		if e, ok := usCharKey[low]; ok {
			return true, e.code, true
		}
		return false, 0, false
	}
	if e, ok := usCharKey[r]; ok {
		return e.shift, e.code, true
	}
	return false, 0, false
}
