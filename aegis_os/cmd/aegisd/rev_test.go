package main

import (
	"testing"

	"aegis/internal/arcade"
)

func TestGamesRevStartsFromPerBootBase(t *testing.T) {
	if gamesRevState.rev < 1_000_000_000_000 {
		t.Fatalf("rev base too small: %d", gamesRevState.rev)
	}
}

func TestGamesRevisionChangesWithList(t *testing.T) {
	a := []arcade.GameEntry{{Title: "A", RomPath: "/a"}}
	r1 := gamesRevision(a)
	if r2 := gamesRevision(a); r2 != r1 {
		t.Fatalf("same list changed rev: %d %d", r1, r2)
	}
	a[0].HasCover = true
	if r3 := gamesRevision(a); r3 == r1 {
		t.Fatal("rev did not change")
	}
	before := gamesRevision(a)
	invalidateGames(nil)
	if gamesRevision(a) == before {
		t.Fatal("invalidate did not bump rev")
	}
}
