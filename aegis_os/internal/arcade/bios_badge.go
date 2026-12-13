package arcade

import (
	"path/filepath"
	"strings"
)

// AnnotateMissingBios returns a copy of games where each entry whose console cannot start for lack of firmware
// carries MissingBios (file names, same rule as the launch check). The TV paints a "falta BIOS" badge when the list
// is not empty. The input slice is not changed (ScanGames may hand out a shared cache).
// The answer depends only on console and disc/not disc, so it is computed once per pair, not once per game.
func (r *Repository) AnnotateMissingBios(games []GameEntry) []GameEntry {
	out := make([]GameEntry, len(games))
	copy(out, games)
	type key struct {
		sys  string
		disc bool
	}
	memo := map[key][]string{}
	for i := range out {
		g := &out[i]
		k := key{g.SystemKey, isDiscExt(strings.ToLower(filepath.Ext(g.RomPath)))}
		m, ok := memo[k]
		if !ok {
			m = r.MissingRequiredBios(g.SystemKey, g.RomPath)
			memo[k] = m
		}
		g.MissingBios = m
	}
	return out
}
