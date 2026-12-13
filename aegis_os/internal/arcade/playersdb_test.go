package arcade

import "testing"

func TestPlayersDBRoundTrip(t *testing.T) {
	raw := EncodePlayersDB(map[string][]uint32{
		"nes":    {PlayersDBEntry(PlayersKey("Contra, The (USA)"), 2), PlayersDBEntry(PlayersKey("Solo Game"), 1)},
		"arcade": {PlayersDBEntry("sf2", 2), PlayersDBEntry("gauntlet", 4)},
	})
	db := decodePlayersDB(raw)
	if db["nes"].find(PlayersKey("Contra (Japan)")) != 2 { // article and tags ignored
		t.Error("nes Contra not found")
	}
	if db["arcade"].find("gauntlet") != 4 || db["arcade"].find("nope") != 0 {
		t.Error("arcade lookup wrong")
	}
	if len(decodePlayersDB(raw[:len(raw)/2])) > 2 || len(decodePlayersDB(nil)) != 0 { // truncated data must not panic
		t.Error("bad decode")
	}
}

func TestLookupPlayersEmbedded(t *testing.T) {
	cases := []struct {
		sys, file string
		want      int
	}{
		{"mame", "sf2.zip", 2},
		{"nes", "Super Mario Bros. (World).zip", 2},
		{"gbc", "Tetris (World).zip", 2}, // also reachable through the gb list
		{"psx", "Crash Bandicoot.cue", 0},
		{"nes", "zzz not a game.zip", 0},
	}
	for _, c := range cases {
		if got := LookupPlayers(c.sys, c.file); got != c.want {
			t.Errorf("%s %s: got %d want %d", c.sys, c.file, got, c.want)
		}
	}
}

func TestFilterAndSortPlayers(t *testing.T) {
	g := []GameEntry{
		{Title: "B", Players: 1, PlayersKnown: true}, {Title: "C", Players: 1},
		{Title: "A", Players: 4, PlayersKnown: true}, {Title: "D", Players: 2, PlayersKnown: true},
	}
	m := FilterMultiplayer(g)
	if len(m) != 2 {
		t.Fatalf("multi: %d", len(m))
	}
	SortByPlayers(g)
	if g[0].Title != "A" || g[1].Title != "D" || g[2].Title != "B" || g[3].Title != "C" {
		t.Errorf("order: %v", g)
	}
}
