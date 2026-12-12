package uinput

import "testing"

func TestPadButtonIndexFollowsAscendingKeyCodes(t *testing.T) {
	want := map[uint16]int{
		304: 0, 305: 1, 307: 3, 308: 4, // B, A, X, Y
		310: 6, 311: 7, 312: 8, 313: 9, // L, R, L2, R2
		314: 10, 315: 11, 316: 12, // select, start, mode
		317: 13, 318: 14, // L3, R3
	}
	for code, idx := range want {
		got, ok := PadButtonIndex(code)
		if !ok || got != idx {
			t.Errorf("PadButtonIndex(%d) = %d,%v want %d", code, got, ok, idx)
		}
	}
	if _, ok := PadButtonIndex(999); ok {
		t.Errorf("a code the pad does not declare has no index")
	}
}

func TestPadHasStickClicksAndRightStick(t *testing.T) {
	has := map[uint16]bool{}
	for _, k := range PadKeys {
		has[k] = true
	}
	if !has[317] || !has[318] {
		t.Errorf("BTN_THUMBL and BTN_THUMBR must be declared on the virtual pad")
	}
	for abs, idx := range map[uint16]int{AbsX: 0, AbsY: 1, AbsRX: 2, AbsRY: 3} {
		if got, ok := PadAxisIndex(abs); !ok || got != idx {
			t.Errorf("PadAxisIndex(%d) = %d,%v want %d", abs, got, ok, idx)
		}
	}
	if _, ok := PadAxisIndex(AbsHat0X); ok {
		t.Errorf("the hat is not a numbered axis")
	}
}
