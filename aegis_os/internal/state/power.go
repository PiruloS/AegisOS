package state

import (
	"errors"
	"os"
	"strings"
)

// ScreenOffChoices are the minutes of no input after which the TV turns the screen off (0 = never).
var ScreenOffChoices = []int{0, 5, 10, 15, 30, 60}

// DefaultScreenOffMin is used until the user chooses. A screen left on all night is the biggest waste on a TV box.
const DefaultScreenOffMin = 15

// IsValidScreenOffMin reports whether m is one of ScreenOffChoices.
func IsValidScreenOffMin(m int) bool {
	for _, c := range ScreenOffChoices {
		if c == m {
			return true
		}
	}
	return false
}

// SetScreenOffMin saves the idle time before the screen turns off. An unknown value is refused.
func SetScreenOffMin(path string, minutes int) (State, bool) {
	st := Load(path)
	if !IsValidScreenOffMin(minutes) {
		return st, false
	}
	st.ScreenOffMin = &minutes
	_ = SaveAtomic(st, path)
	return st, true
}

// EffectiveScreenOffMin returns the saved value or the default.
func EffectiveScreenOffMin(st State) int {
	if st.ScreenOffMin == nil || !IsValidScreenOffMin(*st.ScreenOffMin) {
		return DefaultScreenOffMin
	}
	return *st.ScreenOffMin
}

// EffectiveBgPerSystem reports whether each console shows its own arcade background (on unless turned off).
func EffectiveBgPerSystem(st State) bool { return st.BgPerSystem == nil || *st.BgPerSystem }

// SetBgPerSystem turns the per-console arcade backgrounds on or off.
func SetBgPerSystem(path string, on bool) State {
	st := Load(path)
	st.BgPerSystem = &on
	_ = SaveAtomic(st, path)
	return st
}

// Languages the interface is translated to.
var Languages = []string{"es", "en"}

// EffectiveLang returns the saved language, or "es" when it is empty or unknown.
func EffectiveLang(st State) string {
	if st.Lang == "en" {
		return "en"
	}
	return "es"
}

// SetLang saves the interface language. Anything but "es" or "en" is refused.
func SetLang(path, lang string) (State, bool) {
	st := Load(path)
	lang = strings.ToLower(strings.TrimSpace(lang))
	if lang != "es" && lang != "en" {
		return st, false
	}
	st.Lang = lang
	_ = SaveAtomic(st, path)
	return st, true
}

// SafeModeBackupPath is where ApplySafeMode keeps the settings it replaced.
func SafeModeBackupPath(statePath string) string { return statePath + ".before_safe" }

// ApplySafeMode puts the look back to the plain default (theme, imported theme, size, forced resolution).
// The interface calls this after it crashed several times in a row, because a bad imported theme or a
// resolution the screen cannot show are the usual causes. Everything else (apps, favorites, Wi-Fi) is kept,
// and the old settings are copied to SafeModeBackupPath.
func ApplySafeMode(statePath string) error {
	st := Load(statePath)
	if err := SaveAtomic(st, SafeModeBackupPath(statePath)); err != nil {
		return err
	}
	st.UITheme = "aegis"
	st.CustomTheme = nil
	st.UIScalePct = 100
	st.Resolution = ""
	return SaveAtomic(st, statePath)
}

// SafeModeUsed reports whether a safe-mode backup exists (shown to the user so they know why the look changed).
func SafeModeUsed(statePath string) bool {
	_, err := os.Stat(SafeModeBackupPath(statePath))
	return err == nil
}

// RestoreFromSafeMode brings back the look saved by ApplySafeMode and removes the backup.
func RestoreFromSafeMode(statePath string) error {
	old := Load(SafeModeBackupPath(statePath))
	cur := Load(statePath)
	cur.UITheme = old.UITheme
	cur.CustomTheme = old.CustomTheme
	cur.UIScalePct = old.UIScalePct
	cur.Resolution = old.Resolution
	if err := SaveAtomic(cur, statePath); err != nil {
		return err
	}
	return os.Remove(SafeModeBackupPath(statePath))
}

// Energy choices of wave 7 (state.json "power"). Missing = defaults, so an old state.json still loads.

// IdleOffChoices are the minutes without pad input after which the TV counts down and powers the box off (0 = never).
var IdleOffChoices = []int{0, 15, 30, 60, 120, 240} // 0.9.0: 15 min added (the TV offers it)

// Power profiles: they pick a CPU governor ("" = leave the CPU as the kernel has it).
var PowerProfiles = []string{"", "saver", "balanced", "performance"}

// PowerPrefs is the "power" block of state.json.
type PowerPrefs struct {
	IdleOffMin int    `json:"idle_off_min"`
	Profile    string `json:"profile,omitempty"`
	WOL        bool   `json:"wol"`
}

// EffectivePower returns the saved choices or the defaults.
func EffectivePower(st State) PowerPrefs {
	if st.Power == nil {
		return PowerPrefs{}
	}
	return *st.Power
}

// ErrPowerKey and ErrPowerValue are the errors of SetPower.
var (
	ErrPowerKey   = errors.New("invalid_key")
	ErrPowerValue = errors.New("invalid_value")
)

// SetPower saves one energy choice. key: idle_off_min (number, see IdleOffChoices), profile (see PowerProfiles),
// wol (bool). value is a decoded JSON value.
func SetPower(path, key string, value any) (State, error) {
	st := Load(path)
	p, err := ApplyPowerChoice(EffectivePower(st), key, value)
	if err != nil {
		return st, err
	}
	st.Power = &p
	if err := SaveAtomic(st, path); err != nil {
		return st, err
	}
	return st, nil
}

// ApplyPowerChoice returns p with one choice changed, or an error when the key or value is not allowed.
func ApplyPowerChoice(p PowerPrefs, key string, value any) (PowerPrefs, error) {
	switch key {
	case "idle_off_min":
		n, ok := toInt(value)
		if !ok {
			return p, ErrPowerValue
		}
		valid := false
		for _, c := range IdleOffChoices {
			valid = valid || c == n
		}
		if !valid {
			return p, ErrPowerValue
		}
		p.IdleOffMin = n
	case "profile":
		s, ok := value.(string)
		valid := false
		for _, c := range PowerProfiles {
			valid = valid || c == s
		}
		if !ok || !valid {
			return p, ErrPowerValue
		}
		p.Profile = s
	case "wol":
		b, ok := value.(bool)
		if !ok {
			return p, ErrPowerValue
		}
		p.WOL = b
	default:
		return p, ErrPowerKey
	}
	return p, nil
}

func toInt(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case float64:
		return int(x), x == float64(int(x))
	}
	return 0, false
}

// MaxOverscanPct is the largest safe margin the TV can keep on each side.
const MaxOverscanPct = 15

// SetUIOverscan saves the safe margin (0 to 15 percent). Another value is refused.
func SetUIOverscan(path string, pct int) (State, error) {
	st := Load(path)
	if pct < 0 || pct > MaxOverscanPct {
		return st, ErrPowerValue
	}
	st.UIOverscan = pct
	if err := SaveAtomic(st, path); err != nil {
		return st, err
	}
	return st, nil
}
