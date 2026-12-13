package arcade

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClassifyIntoCopiesCueAndTracks(t *testing.T) {
	tmp := t.TempDir()
	repo := NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	src := filepath.Join(tmp, "usb")
	_ = os.MkdirAll(src, 0o755)
	cue := filepath.Join(src, "g.cue")
	_ = os.WriteFile(cue, []byte("FILE \"g.bin\" BINARY\n  TRACK 01 MODE2/2352\n    INDEX 01 00:00:00\n"), 0o644)
	_ = os.WriteFile(filepath.Join(src, "g.bin"), []byte("x"), 0o644)

	for _, c := range []struct{ path, sys, want string }{
		{"", "ps1", "path_required"},
		{cue, "nope", "invalid_system"},
		{filepath.Join(src, "missing.cue"), "ps1", "source_missing"},
	} {
		if _, err := ClassifyInto(repo, "", c.path, c.sys, ""); err == nil || err.Error() != c.want {
			t.Fatalf("%q/%q: got %v want %s", c.path, c.sys, err, c.want)
		}
	}
	rep, err := ClassifyInto(repo, "", cue, "ps1", "")
	if err != nil || rep.ImportedRoms != 1 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	for _, n := range []string{"g.cue", "g.bin"} {
		if _, e := os.Stat(filepath.Join(repo.RomsDir(), "ps1", n)); e != nil {
			t.Fatalf("%s not copied: %v", n, e)
		}
	}
}
