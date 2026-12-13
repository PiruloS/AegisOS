package webui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoMojibakeInSources fails when a Go source under internal/ holds a double-encoded or broken character
// (0.8.7 review M-1: "Â¿" in the /hw page).
func TestNoMojibakeInSources(t *testing.T) {
	bad := []string{"\u00c2", "\u00c3", "\ufffd"}
	err := filepath.Walk("..", func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || filepath.Base(p) == "keymap.go" { // keymap.go maps accented letters on purpose
			return err
		}
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		for i, line := range strings.Split(string(b), "\n") {
			for _, s := range bad {
				if strings.Contains(line, s) {
					t.Errorf("%s:%d has broken text %+q", p, i+1, s)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestRootTouchTargets keeps the 48 px rule away from the theme preview and covers checkbox, range and links.
func TestRootTouchTargets(t *testing.T) {
	for _, want := range []string{"#tv .pill{min-height:0}", "input[type=range]{min-height:48px}", "input[type=checkbox]{", "a:not(.btn){"} {
		if !strings.Contains(Root, want) {
			t.Errorf("Root lacks %q", want)
		}
	}
}
