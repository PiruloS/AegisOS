package state

import (
	"path/filepath"
	"testing"
)

func TestDefaultPaletteIsReadable(t *testing.T) {
	checks, err := CheckThemeContrast(ThemeColors{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range checks {
		if !c.OK {
			t.Errorf("default palette fails %q: %.1f < %.1f", c.Label, c.Ratio, c.Min)
		}
	}
}

func TestSeeThroughCardsAreMeasuredOnTheBackground(t *testing.T) {
	// A fully see-through white card on a black page looks black on the TV: text stays readable.
	clear := ThemeColors{BgTop: "#000000", BgBottom: "#000000", CardBg: "#ffffff00"}
	checks, _ := CheckThemeContrast(clear)
	if !checks[1].OK {
		t.Fatalf("transparent card must count as the background: %+v", checks[1])
	}
	// The same card fully opaque is white: white text on it is unreadable.
	solid := ThemeColors{BgTop: "#000000", BgBottom: "#000000", CardBg: "#ffffffff"}
	checks, _ = CheckThemeContrast(solid)
	if checks[1].OK {
		t.Fatalf("white card with white text must fail: %+v", checks[1])
	}
}

func TestSaveCustomThemeRefusesLowContrastAndKeepsOld(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "state.json")
	SetUIPrefs(sp, "amber", nil, nil, nil, 0, "")
	if _, checks, err := SaveCustomTheme(sp, ThemeColors{Primary: "#0a0a0a"}); err == nil || len(checks) == 0 {
		t.Fatal("a dark accent on a dark page must be refused with the checks")
	}
	if Load(sp).UITheme != "amber" {
		t.Fatal("refused theme changed the active one")
	}
}
