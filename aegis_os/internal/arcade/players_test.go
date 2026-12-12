package arcade

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParsePlayersText(t *testing.T) {
	cases := map[string]int{
		"1": 1, "2": 2, "1-2": 2, "2-4": 4, "1+": 1, "1-8": 4, "2 Players": 2, "4": 4,
		"": 0, "n/a": 0, "0": 0,
	}
	for in, want := range cases {
		if got := parsePlayersText(in); got != want {
			t.Errorf("parsePlayersText(%q) = %d want %d", in, got, want)
		}
	}
}

func TestPlayersFromName(t *testing.T) {
	cases := map[string]int{
		"Bomberman (2P).zip":          2,
		"Gauntlet [4P].zip":           4,
		"Super Game (1-4 Players).md": 4,
		"Juego (2 jugadores).nes":     2,
		"Metal Slug.zip":              0,
		"Street Fighter II (USA).sfc": 0,
		"Pang (World).zip":            0,
	}
	for in, want := range cases {
		if got := playersFromName(in); got != want {
			t.Errorf("playersFromName(%q) = %d want %d", in, got, want)
		}
	}
}

func TestScanGamesFindsPlayersFromMetaGamelistAndNames(t *testing.T) {
	tmp := t.TempDir()
	repo := NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	nes := filepath.Join(repo.RomsDir(), "nes")
	_ = os.MkdirAll(nes, 0o755)
	for _, f := range []string{"Bomberman.nes", "Contra.zip", "Gauntlet (4P).nes", "Solo.nes", "Meta.nes"} {
		_ = os.WriteFile(filepath.Join(nes, f), []byte("x"), 0o644)
	}
	// gamelist.xml names a zip that was unpacked on import: it must still match by name.
	_ = os.WriteFile(filepath.Join(nes, "gamelist.xml"), []byte(`<?xml version="1.0"?>
<gameList>
  <game><path>./Bomberman.zip</path><name>Bomberman</name><players>1-4</players></game>
  <game><path>./Contra.zip</path><players>2</players></game>
  <game><path>./Meta.nes</path><players>2</players></game>
</gameList>`), 0o644)
	_ = os.MkdirAll(repo.MetaDir(), 0o755)
	// The user's own meta file beats gamelist.xml.
	_ = os.WriteFile(filepath.Join(repo.MetaDir(), "nes.json"), []byte(`{"Meta.nes":{"title":"Meta Game","players":3}}`), 0o644)

	got := map[string]GameEntry{}
	for _, g := range repo.ScanGames() {
		got[g.FileName] = g
	}
	want := map[string]struct {
		players int
		known   bool
	}{
		"Bomberman.nes":     {4, true},  // gamelist.xml by name
		"Contra.zip":        {2, true},  // gamelist.xml by file
		"Gauntlet (4P).nes": {4, true},  // name tag
		"Solo.nes":          {1, false}, // nothing says: a guess of 1
		"Meta.nes":          {3, true},  // meta file wins over gamelist.xml
	}
	for name, w := range want {
		g, ok := got[name]
		if !ok {
			t.Errorf("%s not scanned", name)
			continue
		}
		if g.Players != w.players || g.PlayersKnown != w.known {
			t.Errorf("%s: players=%d known=%v want %d/%v", name, g.Players, g.PlayersKnown, w.players, w.known)
		}
	}
}

func TestSmartImportKeepsGamelistBesideTheRoms(t *testing.T) {
	tmp := t.TempDir()
	repo := NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	src := filepath.Join(tmp, "src", "SNES")
	_ = os.MkdirAll(src, 0o755)
	_ = os.WriteFile(filepath.Join(src, "Game.sfc"), []byte("ROM"), 0o644)
	_ = os.WriteFile(filepath.Join(src, "gamelist.xml"), []byte(`<gameList><game><path>./Game.sfc</path><players>2</players></game></gameList>`), 0o644)

	rep, err := SmartImport(repo, "", filepath.Join(tmp, "src"), "primary", false)
	if err != nil || rep.Failed != 0 || rep.GamelistsCopied != 1 {
		t.Fatalf("import: %v %+v", err, rep)
	}
	found := false
	for _, g := range repo.ScanGames() {
		if g.FileName == "Game.sfc" {
			found = true
			if g.Players != 2 || !g.PlayersKnown {
				t.Errorf("Game.sfc players=%d known=%v want 2/true", g.Players, g.PlayersKnown)
			}
		}
	}
	if !found {
		t.Fatalf("Game.sfc was not imported")
	}

	// A second import must not overwrite a list the user already has.
	_ = os.WriteFile(filepath.Join(repo.RomsDir(), "snes", "gamelist.xml"), []byte(`<gameList><game><path>./Game.sfc</path><players>4</players></game></gameList>`), 0o644)
	rep2, _ := SmartImport(repo, "", filepath.Join(tmp, "src"), "primary", false)
	if rep2.GamelistsCopied != 0 {
		t.Fatalf("an existing gamelist.xml must be kept: %+v", rep2)
	}
}
