package arcade

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// M-1: a file from a restored backup goes through the same whitelist when it is read again.
func TestPrefsAndRemapReadValidated(t *testing.T) {
	dir := t.TempDir()
	pf := filepath.Join(dir, "retro_prefs.json")
	bad := `{"v":1,"global":{"integer_scale":"x\"\nlibretro_directory = \"/tmp/y","rewind":"true","evil":"1"},"system":{"nope":{"rewind":"true"}},"game":{"snes/a\nb":{"rewind":"true"}}}`
	if err := os.WriteFile(pf, []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	p := (&PrefStore{Path: pf}).Load()
	if len(p.Global) != 1 || p.Global["rewind"] != "true" || len(p.System) != 0 || len(p.Game) != 0 {
		t.Fatalf("not cleaned: %+v", p)
	}
	rd := filepath.Join(dir, "remaps")
	if err := os.MkdirAll(rd, 0o755); err != nil {
		t.Fatal(err)
	}
	rm := `{"scope":"global","players":{"1":{"a":"b","zz":"b"},"9":{"a":"b"},"2\nx":{"a":"b"}}}`
	if err := os.WriteFile(filepath.Join(rd, "global.json"), []byte(rm), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := (&RemapStore{Dir: rd}).Get("global", "", "")
	if err != nil || len(r.Players) != 1 || len(r.Players["1"]) != 1 {
		t.Fatalf("remap not cleaned: %+v %v", r, err)
	}
	if strings.Contains(rmpText(r.Players), "\nx") {
		t.Fatal("bad player in rmp")
	}
}
