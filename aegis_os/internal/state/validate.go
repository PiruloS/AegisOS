package state

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// The Is* helpers say whether a value is one the interface really offers. Load() quietly turns anything else
// into a default; imports use these to refuse a bad value and tell the user, instead of changing it silently.

// IsValidTheme reports whether t is one of the themes the launcher draws.
func IsValidTheme(t string) bool {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "aegis", "emerald", "amber", "mono":
		return true
	}
	return false
}

// IsValidOSKMode reports whether m is a known on-screen keyboard mode.
func IsValidOSKMode(m string) bool {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "auto", "always", "off":
		return true
	}
	return false
}

// IsValidCursorMode reports whether m is a known virtual cursor mode.
func IsValidCursorMode(m string) bool {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "auto", "always", "hidden":
		return true
	}
	return false
}

// IsValidScalePct reports whether p is an interface size: 80 to 130 percent, in steps of 5.
func IsValidScalePct(p int) bool {
	return p >= MinScalePct && p <= MaxScalePct && p%StepScalePct == 0
}

// IsValidCursorSpeed reports whether s is inside the 1..5 range of the cursor speed setting.
func IsValidCursorSpeed(s int) bool {
	return s >= 1 && s <= 5
}

// ThemeColors is a palette a user can import (Batocera-like). Every color is "#RRGGBB" or "#RRGGBBAA".
// A color left empty uses the Aegis default on the TV, so a theme may change only one or two colors.
type ThemeColors struct {
	Name     string `json:"name,omitempty"`
	BgTop    string `json:"bg_top,omitempty"`
	BgBottom string `json:"bg_bottom,omitempty"`
	Primary  string `json:"primary,omitempty"`
	Arcade   string `json:"arcade,omitempty"`
	CardBg   string `json:"card_bg,omitempty"`
	PanelBg  string `json:"panel_bg,omitempty"`
	PillBg   string `json:"pill_bg,omitempty"`
	Border   string `json:"border,omitempty"`
}

var themeHexRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}([0-9a-fA-F]{2})?$`)

// ValidateThemeColors checks a custom theme and returns a clean copy (colors in lower case). A bad color
// refuses the whole theme: it is never "fixed" into another one.
func ValidateThemeColors(t *ThemeColors) (ThemeColors, error) {
	var out ThemeColors
	if t == nil {
		return out, errors.New("tema vacio")
	}
	name := strings.TrimSpace(t.Name)
	if len(name) > 32 {
		return out, errors.New("el nombre del tema tiene mas de 32 letras")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return out, errors.New("el nombre del tema tiene signos raros")
		}
	}
	out.Name = name
	fields := []struct {
		label string
		in    string
		out   *string
	}{
		{"bg_top", t.BgTop, &out.BgTop}, {"bg_bottom", t.BgBottom, &out.BgBottom},
		{"primary", t.Primary, &out.Primary}, {"arcade", t.Arcade, &out.Arcade},
		{"card_bg", t.CardBg, &out.CardBg}, {"panel_bg", t.PanelBg, &out.PanelBg},
		{"pill_bg", t.PillBg, &out.PillBg}, {"border", t.Border, &out.Border},
	}
	n := 0
	for _, f := range fields {
		v := strings.TrimSpace(f.in)
		if v == "" {
			continue
		}
		if !themeHexRe.MatchString(v) {
			return ThemeColors{}, fmt.Errorf("el color %s (%q) no es valido: usa #RRGGBB", f.label, f.in)
		}
		*f.out = strings.ToLower(v)
		n++
	}
	if n == 0 {
		return ThemeColors{}, errors.New("el tema no trae ningun color")
	}
	return out, nil
}

// PadMapActions lists the TV actions whose button the user may choose (see the pad wizard on the TV).
var PadMapActions = []string{"accept", "back", "mode", "menu"}

const maxPadButton = 31

// IsPadMapAction reports whether a is an action the pad wizard can assign.
func IsPadMapAction(a string) bool {
	for _, k := range PadMapActions {
		if k == a {
			return true
		}
	}
	return false
}

// SetPadMapButton assigns one SDL button number to an action. A button already used by another action is
// taken away from it, so one button never does two jobs. It refuses unknown actions and numbers out of range.
func SetPadMapButton(path, action string, button int) (State, error) {
	action = strings.ToLower(strings.TrimSpace(action))
	if !IsPadMapAction(action) {
		return Load(path), fmt.Errorf("accion %q desconocida", action)
	}
	if button < 0 || button > maxPadButton {
		return Load(path), fmt.Errorf("boton %d fuera de rango (0 a %d)", button, maxPadButton)
	}
	st := Load(path)
	full := EffectivePadMap(st)
	old := full[action]
	for k, v := range full {
		if v == button && k != action {
			full[k] = old // swap: the other action gets the button this one used
		}
	}
	full[action] = button
	st.PadMap = full
	_ = SaveAtomic(st, path)
	return st, nil
}

// DefaultPadMap is what the TV uses until the user picks other buttons.
func DefaultPadMap() map[string]int {
	return map[string]int{"accept": 0, "back": 1, "mode": 3, "menu": 6}
}

// EffectivePadMap returns the four actions with the saved choice or the default.
func EffectivePadMap(st State) map[string]int {
	out := DefaultPadMap()
	for k, v := range st.PadMap {
		if IsPadMapAction(k) && v >= 0 && v <= maxPadButton {
			out[k] = v
		}
	}
	return out
}

// ResetPadMap puts the default buttons back.
func ResetPadMap(path string) State {
	st := Load(path)
	st.PadMap = nil
	_ = SaveAtomic(st, path)
	return st
}
