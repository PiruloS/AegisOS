// Package uinput provides Linux virtual mouse, keyboard, and gamepad input injection.
package uinput

// PadSlots matches the 4 virtual gamepads supported by Aegis OS.
const PadSlots = 4

// Linux evdev event types and codes.
const (
	EvSyn = 0x00
	EvKey = 0x01
	EvRel = 0x02
	EvAbs = 0x03

	SynReport = 0

	RelX     = 0x00
	RelY     = 0x01
	RelWheel = 0x08

	AbsX     = 0x00
	AbsY     = 0x01
	AbsRX    = 0x03
	AbsRY    = 0x04
	AbsHat0X = 0x10
	AbsHat0Y = 0x11

	BtnLeft  = 0x110
	BtnRight = 0x111

	KeyLeftShift = 42
	KeyLeftCtrl  = 29
	KeyLeftAlt   = 56
)

// PadKeys lists the Linux gamepad button codes enabled on every Aegis Virtual Pad.
var PadKeys = []uint16{
	304, 305, 306, 307, 308, 309,
	310, 311, 312, 313, 314, 315, 316,
	317, 318, // BTN_THUMBL / BTN_THUMBR: pressing the left / right stick (L3 / R3)
	544, 545, 546, 547,
}

// KeyboardKeys lists Linux KEY_* codes enabled on the virtual Aegis Keyboard.
var KeyboardKeys = []uint16{
	1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15,
	16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28,
	30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40, 41, 42, 43,
	44, 45, 46, 47, 48, 49, 50, 51, 52, 53, 54, 57,
	87, 88, 102, 103, 104, 105, 106, 108, 109, 113, 114, 115, 116,
	128, 139, 163, 164, 165, 168, 172, 208, 402, 403,
	// Modifiers and keys the browser shortcuts use: Ctrl, Alt, F5, End.
	29, 56, 63, 107,
}

// Sink abstracts HID input injection so remote server logic can be unit-tested off Linux.
type Sink interface {
	MoveMouse(dx, dy int32)
	MouseWheel(dy int32)
	MouseBtn(btn int, down bool)
	MouseClick(btn int)
	PadBtn(slot int, code uint16, down bool)
	PadHat(slot int, hx, hy int32)
	PadAxis(slot int, ax, ay int32)
	// PadAxis2 moves the right stick (ABS_RX / ABS_RY).
	PadAxis2(slot int, rx, ry int32)
	PadReleaseAll(slot int)
	KeyTap(code uint16)
	KeyChord(shift bool, code uint16)
	// KeyCombo holds the modifier keys, taps code, then releases everything (for example Alt+Left).
	KeyCombo(mods []uint16, code uint16)
	Close()
}
