package arcade

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestCoverIndexLooseAndContained(t *testing.T) {
	ix := newCoverIndex([]string{
		"The Adventures of Kid Kleets (USA)", "Batman Robin (Europe)", "Austin Powers - Welcome to My Underground Lair (USA)",
		"720 Degrees (USA)", "A Boy and His Blob - Trouble on Blobolonia (USA)", "David Crane's A Boy and His Blob - Trouble on Blobolonia (Europe)",
		"Art of Fighting (USA)",
	})
	cases := []struct{ stem, want string }{
		{"Adventures of Kid Kleets", "The Adventures of Kid Kleets (USA)"},
		{"Batman & Robin", "Batman Robin (Europe)"},
		{"Austin Powers -Underground Lair!", "Austin Powers - Welcome to My Underground Lair (USA)"},
		{"720", "720 Degrees (USA)"},
		{"A Boy and His Blob", "A Boy and His Blob - Trouble on Blobolonia (USA)"},
		{"Art of Fighting II", ""},
	}
	for _, c := range cases {
		if got, _ := ix.match(c.stem, nil); got != c.want {
			t.Errorf("%q -> %q, want %q", c.stem, got, c.want)
		}
	}
	if titles := arcadeTitles("kof97pls"); len(titles) == 0 {
		t.Error("kof97pls: no title from its base game")
	}
	if titles := arcadeTitles("280zzzap"); len(titles) == 0 {
		t.Error("280zzzap (MAME 2003-Plus name) missing")
	}
}

// With no boxart on the server the cover falls back to the title screen, then to a gameplay snap.
func TestScrapeFallsBackToTitleThenSnap(t *testing.T) {
	f := newFake("Game 01 (USA)")
	f.titles = []string{"Lonely Title (USA)"}
	f.snaps = []string{"Only Snap (USA)"}
	srv := httptest.NewServer(f.handler("Sega - Mega Drive - Genesis"))
	defer srv.Close()
	repo := fakeRepo(t, "game 01.md", "lonely title.md", "only snap.md", "nothing here.md")
	dl := RunScraperContext(context.Background(), repo, srv.URL, srv.Client(), nil)
	if dl != 3 {
		t.Fatalf("downloaded %d, want 3", dl)
	}
	for _, rom := range []string{"game 01.md", "lonely title.md", "only snap.md"} {
		if !fileExists(filepath.Join(repo.CoversDir(), "genesis", stemOf(rom)+".png")) {
			t.Errorf("no cover for %s", rom)
		}
	}
	if fileExists(filepath.Join(repo.CoversDir(), "genesis", "nothing here.png")) {
		t.Error("cover invented for a game the server does not have")
	}
}
