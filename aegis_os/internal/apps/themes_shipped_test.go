package apps

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"aegis/internal/arcade"
	"aegis/internal/state"
)

func hexRGB(t *testing.T, h string) [3]float64 {
	t.Helper()
	var v [3]float64
	for i := 0; i < 3; i++ {
		n := 0
		for _, c := range h[1+i*2 : 3+i*2] {
			n *= 16
			switch {
			case c >= '0' && c <= '9':
				n += int(c - '0')
			default:
				n += int(c-'a') + 10
			}
		}
		v[i] = float64(n)
	}
	return v
}

func lum(c [3]float64) float64 {
	f := func(x float64) float64 {
		x /= 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*f(c[0]) + 0.7152*f(c[1]) + 0.0722*f(c[2])
}

func ratio(a, b [3]float64) float64 {
	la, lb := lum(a), lum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// Every theme shipped in /themes must import cleanly and stay readable on a TV (WCAG-style contrast).
func TestShippedThemesImportAndAreReadable(t *testing.T) {
	dirs, _ := filepath.Glob(filepath.Join("..", "..", "themes", "*"))
	if len(dirs) == 0 {
		t.Fatal("no shipped themes found")
	}
	text := [3]float64{241, 245, 249}  // TEXT in status.hpp
	muted := [3]float64{148, 163, 184} // MUTED in status.hpp
	for _, dir := range dirs {
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			continue
		}
		tmp := t.TempDir()
		repo := arcade.NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
		sp := filepath.Join(tmp, "state.json")
		if _, err := ImportBundle(dir, sp, repo, false); err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		cur := state.Load(sp)
		th := cur.CustomTheme
		if cur.UITheme != "custom" || th == nil {
			t.Fatalf("%s: theme not applied: %+v", dir, cur)
		}
		bg, card := hexRGB(t, th.BgTop), hexRGB(t, th.CardBg)
		if r := ratio(text, bg); r < 7 {
			t.Errorf("%s: text on background %.1f < 7", dir, r)
		}
		if r := ratio(text, card); r < 7 {
			t.Errorf("%s: text on cards %.1f < 7", dir, r)
		}
		if r := ratio(muted, card); r < 4.5 {
			t.Errorf("%s: secondary text on cards %.1f < 4.5", dir, r)
		}
		for name, c := range map[string]string{"primary": th.Primary, "arcade": th.Arcade} {
			if r := ratio(hexRGB(t, c), bg); r < 4.5 {
				t.Errorf("%s: %s accent on background %.1f < 4.5", dir, name, r)
			}
		}
	}
}
