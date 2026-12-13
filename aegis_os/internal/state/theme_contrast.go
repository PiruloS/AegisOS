package state

import (
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
)

// DefaultThemeColors is the 0.8.7 palette of the TV (ui/src/status.hpp, docs/bigupdate/paleta_087.md). An imported theme may leave a
// color empty; the TV then uses this one, so contrast checks must use it too.
var DefaultThemeColors = ThemeColors{
	Name:     "Aegis Classic",
	BgTop:    "#12141a",
	BgBottom: "#0e1015",
	Primary:  "#d96c6c",
	Arcade:   "#e07a5f",
	CardBg:   "#1a1e26e6",
	PanelBg:  "#1a1e26d7",
	PillBg:   "#1a1e26ec",
	Border:   "#2a303bff",
}

// Text colors the TV draws on top of a theme (fixed, not part of a theme).
const (
	ThemeTextColor  = "#f2f0eb"
	ThemeMutedColor = "#a8adb8"
	// ThemeDarkTextColor is DARK_TEXT of the TV, used on light buttons.
	ThemeDarkTextColor = "#12141a"
)

// Minimum contrast for a theme to be saved. A TV is read from 3 m away, so the main text needs 7:1 (WCAG AAA)
// and the grey secondary text 4.5:1 (WCAG AA). Accents (buttons, focus) need 3:1, the WCAG level for large text
// and interface parts.
const (
	MinTextContrast   = 7.0
	MinMutedContrast  = 4.5
	MinAccentContrast = 3.0
)

// EffectiveThemeColors fills the empty colors of t with the default palette.
func EffectiveThemeColors(t ThemeColors) ThemeColors {
	d := DefaultThemeColors
	pick := func(v, def string) string {
		if v == "" {
			return def
		}
		return v
	}
	return ThemeColors{
		Name:     t.Name,
		BgTop:    pick(t.BgTop, d.BgTop),
		BgBottom: pick(t.BgBottom, d.BgBottom),
		Primary:  pick(t.Primary, d.Primary),
		Arcade:   pick(t.Arcade, d.Arcade),
		CardBg:   pick(t.CardBg, d.CardBg),
		PanelBg:  pick(t.PanelBg, d.PanelBg),
		PillBg:   pick(t.PillBg, d.PillBg),
		Border:   pick(t.Border, d.Border),
	}
}

type rgba struct{ r, g, b, a float64 }

func parseHexRGBA(h string) (rgba, error) {
	if !themeHexRe.MatchString(h) {
		return rgba{}, fmt.Errorf("color %q no valido", h)
	}
	n := func(i int) float64 {
		v, _ := strconv.ParseUint(h[1+2*i:3+2*i], 16, 8)
		return float64(v)
	}
	c := rgba{n(0), n(1), n(2), 255}
	if len(h) == 9 {
		c.a = n(3)
	}
	return c, nil
}

// over paints a (maybe see-through) color on top of an opaque background, like the TV does.
func over(fg, bg rgba) rgba {
	a := fg.a / 255
	return rgba{fg.r*a + bg.r*(1-a), fg.g*a + bg.g*(1-a), fg.b*a + bg.b*(1-a), 255}
}

func luminance(c rgba) float64 {
	f := func(x float64) float64 {
		x /= 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*f(c.r) + 0.7152*f(c.g) + 0.0722*f(c.b)
}

func contrast(a, b rgba) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// ThemeCheck is one contrast measure, in the words shown on the web editor.
type ThemeCheck struct {
	Label string  `json:"label"`
	Ratio float64 `json:"ratio"`
	Min   float64 `json:"min"`
	OK    bool    `json:"ok"`
}

// CheckThemeContrast measures how readable a theme is on the TV. Cards are measured as the TV draws them: the
// see-through card color on top of the background.
func CheckThemeContrast(t ThemeColors) ([]ThemeCheck, error) {
	e := EffectiveThemeColors(t)
	get := func(h string) (rgba, error) { return parseHexRGBA(h) }
	bg, err := get(e.BgTop)
	if err != nil {
		return nil, err
	}
	bgBot, err := get(e.BgBottom)
	if err != nil {
		return nil, err
	}
	card, err := get(e.CardBg)
	if err != nil {
		return nil, err
	}
	prim, err := get(e.Primary)
	if err != nil {
		return nil, err
	}
	arc, err := get(e.Arcade)
	if err != nil {
		return nil, err
	}
	text, _ := get(ThemeTextColor)
	muted, _ := get(ThemeMutedColor)
	dark, _ := get(ThemeDarkTextColor)
	// The TV writes white or near-black on a filled button, whichever reads better (aegis::text_on).
	onFill := func(fill rgba) float64 { return math.Max(contrast(text, fill), contrast(dark, fill)) }
	cardOnBg := over(card, bg)
	// The page fades from bg_top to bg_bottom: the worse of the two counts.
	worst := func(fg rgba) float64 { return math.Min(contrast(fg, bg), contrast(fg, bgBot)) }
	round := func(v float64) float64 { return math.Round(v*10) / 10 }
	checks := []ThemeCheck{
		{Label: "Texto sobre el fondo", Ratio: worst(text), Min: MinTextContrast},
		{Label: "Texto sobre las tarjetas", Ratio: contrast(text, cardOnBg), Min: MinTextContrast},
		{Label: "Texto gris sobre las tarjetas", Ratio: contrast(muted, cardOnBg), Min: MinMutedContrast},
		{Label: "Color principal sobre el fondo", Ratio: worst(prim), Min: MinAccentContrast},
		{Label: "Color arcade sobre el fondo", Ratio: worst(arc), Min: MinAccentContrast},
		{Label: "Texto en botones principales", Ratio: onFill(prim), Min: MinMutedContrast},
		{Label: "Texto en botones arcade", Ratio: onFill(arc), Min: MinMutedContrast},
	}
	for i := range checks {
		checks[i].Ratio = round(checks[i].Ratio)
		checks[i].OK = checks[i].Ratio >= checks[i].Min
	}
	return checks, nil
}

// ThemeBackupPath keeps the theme that SaveCustomTheme replaced, for "undo".
func ThemeBackupPath(statePath string) string { return statePath + ".before_theme" }

// SaveCustomTheme validates t, refuses it when the text would be hard to read on a TV, keeps the old theme for
// undo, and makes t the active theme. The returned checks say why a theme was refused.
func SaveCustomTheme(statePath string, t ThemeColors) (State, []ThemeCheck, error) {
	clean, err := ValidateThemeColors(&t)
	if err != nil {
		return Load(statePath), nil, err
	}
	checks, err := CheckThemeContrast(clean)
	if err != nil {
		return Load(statePath), nil, err
	}
	for _, c := range checks {
		if !c.OK {
			return Load(statePath), checks, fmt.Errorf("se lee mal en la TV: %s (%.1f, minimo %.1f)", c.Label, c.Ratio, c.Min)
		}
	}
	st := Load(statePath)
	if err := SaveAtomic(st, ThemeBackupPath(statePath)); err != nil {
		return st, checks, err
	}
	st.CustomTheme = &clean
	st.UITheme = "custom"
	if err := SaveAtomic(st, statePath); err != nil {
		return st, checks, err
	}
	return st, checks, nil
}

// UndoCustomTheme brings back the theme that was active before the last SaveCustomTheme.
func UndoCustomTheme(statePath string) (State, error) {
	bp := ThemeBackupPath(statePath)
	if _, err := os.Stat(bp); err != nil {
		return Load(statePath), errors.New("no_backup")
	}
	old := Load(bp)
	cur := Load(statePath)
	cur.UITheme = old.UITheme
	cur.CustomTheme = old.CustomTheme
	if err := SaveAtomic(cur, statePath); err != nil {
		return cur, err
	}
	_ = os.Remove(bp)
	return cur, nil
}
