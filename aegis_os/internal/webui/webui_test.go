package webui

import (
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func lum(hex string) float64 {
	var c [3]float64
	for i := 0; i < 3; i++ {
		v, _ := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		f := float64(v) / 255
		if f <= 0.03928 {
			c[i] = f / 12.92
		} else {
			c[i] = math.Pow((f+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
}

// ratio is the WCAG 2.x contrast ratio of two #RRGGBB colours.
func ratio(a, b string) float64 {
	la, lb := lum(a), lum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func TestContrastDarkAndLight(t *testing.T) {
	for _, pre := range []string{"", "light-"} {
		p := func(k string) string { return Palette[pre+k] }
		pairs := [][2]string{
			{"text", "bg"}, {"text", "surface"}, {"muted", "bg"}, {"muted", "surface"},
			{"accent", "bg"}, {"accent", "surface"}, {"on-accent", "accent"},
			{"ok", "surface"}, {"warn", "surface"}, {"err", "surface"}, {"info", "surface"},
			{"ok", "bg"}, {"warn", "bg"}, {"err", "bg"}, {"on-accent", "ok"},
		}
		for _, pr := range pairs {
			if r := ratio(p(pr[0]), p(pr[1])); r < 4.5 {
				t.Errorf("%s%s on %s: contrast %.2f < 4.5", pre, pr[0], pr[1], r)
			}
		}
	}
}

func TestRootMatchesPalette(t *testing.T) {
	re := regexp.MustCompile(`#[0-9A-Fa-f]{6}\b`)
	found := map[string]bool{}
	for _, h := range re.FindAllString(Root, -1) {
		found[strings.ToUpper(h)] = true
	}
	for k, v := range Palette {
		if !found[strings.ToUpper(v)] {
			t.Errorf("palette %s=%s is not in Root", k, v)
		}
	}
	vals := map[string]bool{}
	for _, v := range Palette {
		vals[strings.ToUpper(v)] = true
	}
	if len(found) != len(vals) {
		t.Errorf("Root has %d colours, palette %d", len(found), len(vals))
	}
	if strings.Contains(Root, "%") {
		t.Errorf("Root must not contain a percent sign (used inside fmt.Sprintf pages)")
	}
}

// TestNoLooseHexInPages fails when a web page source holds a hex colour outside the palette.
func TestNoLooseHexInPages(t *testing.T) {
	allowed := map[string]bool{}
	for _, v := range Palette {
		allowed[strings.ToUpper(v)] = true
	}
	// file -> text marker after which the pages start (Go data above it, such as theme presets, is not a page)
	files := map[string]string{
		"../apps/web.go":               "const appsStudioHTML",
		"../apps/theme_editor_html.go": "",
		"../arcade/web.go":             "",
		"../hardware/web.go":           "",
		"../installer/web.go":          "",
		"../remote/httpauth.go":        "",
		"../remote/server.go":          "",
	}
	re := regexp.MustCompile(`#[0-9A-Fa-f]{6,8}\b`)
	for f, marker := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		if marker != "" {
			i := strings.Index(s, marker)
			if i < 0 {
				t.Fatalf("%s: marker %q missing", f, marker)
			}
			s = s[i:]
		}
		for _, h := range re.FindAllString(s, -1) {
			if !allowed[strings.ToUpper(h)] {
				t.Errorf("%s: colour %s is outside the palette", f, h)
			}
		}
	}
}
