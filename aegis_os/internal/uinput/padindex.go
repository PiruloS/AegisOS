package uinput

import "sort"

// PadButtonIndex returns the number RetroArch's udev joypad driver gives a button code of the virtual pad.
// The driver numbers the buttons a device declares in ascending key-code order starting at BTN_MISC (0x100),
// so the index follows from PadKeys and can be written into retroarch.cfg without guessing.
func PadButtonIndex(code uint16) (int, bool) {
	var keys []int
	for _, k := range PadKeys {
		if k >= 0x100 {
			keys = append(keys, int(k))
		}
	}
	sort.Ints(keys)
	for i, k := range keys {
		if k == int(code) {
			return i, true
		}
	}
	return 0, false
}

// PadAxisIndex returns the axis number the udev driver gives an absolute axis of the virtual pad.
// Axes are numbered in ascending code order; the hat (ABS_HAT0X/Y) is handled apart as "h0".
func PadAxisIndex(abs uint16) (int, bool) {
	for i, a := range []uint16{AbsX, AbsY, AbsRX, AbsRY} {
		if a == abs {
			return i, true
		}
	}
	return 0, false
}

// PhoneToPadCode turns a button code sent by the phone remote into the code the virtual pad emits.
//
// The phone uses the Linux gamepad spec by POSITION: BTN_NORTH (307) is the top face button and BTN_WEST (308) the
// left one. SDL, which the TV and RetroArch read the pad through, names those codes by their old LABEL instead:
// 307 is BTN_X and 308 is BTN_Y, like the Linux Xbox driver, where X is the left button and Y the top one. Measured
// on the device with SDL 2.24: 307 arrived as SDL "X" (left) and 308 as SDL "Y" (top). Swapping the two here makes
// the phone's top button the top button everywhere, the same as a real Xbox, PlayStation or 8BitDo pad.
func PhoneToPadCode(code uint16) uint16 {
	switch code {
	case 307:
		return 308
	case 308:
		return 307
	}
	return code
}

// Linux d-pad button codes (BTN_DPAD_UP..BTN_DPAD_RIGHT), declared on every virtual pad.
const (
	BtnDpadUp    = 544
	BtnDpadDown  = 545
	BtnDpadLeft  = 546
	BtnDpadRight = 547
)

// SDL game controller numbers (SDL_GameControllerButton / SDL_GameControllerAxis). RetroArch's sdl2 joypad driver
// reports every pad SDL knows (from its own list, gamecontrollerdb.txt or the automatic Linux mapping) with these
// same numbers, so one set of binds fits every brand of pad, the phone pads included.
const (
	SDLButtonA             = 0 // bottom face button
	SDLButtonB             = 1 // right
	SDLButtonX             = 2 // left
	SDLButtonY             = 3 // top
	SDLButtonBack          = 4 // Select / Share / -
	SDLButtonGuide         = 5
	SDLButtonStart         = 6 // Start / Options / +
	SDLButtonLeftStick     = 7
	SDLButtonRightStick    = 8
	SDLButtonLeftShoulder  = 9
	SDLButtonRightShoulder = 10
	SDLButtonDpadUp        = 11
	SDLButtonDpadDown      = 12
	SDLButtonDpadLeft      = 13
	SDLButtonDpadRight     = 14

	SDLAxisLeftX        = 0
	SDLAxisLeftY        = 1
	SDLAxisRightX       = 2
	SDLAxisRightY       = 3
	SDLAxisTriggerLeft  = 4
	SDLAxisTriggerRight = 5
)
