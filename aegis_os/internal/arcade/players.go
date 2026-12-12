package arcade

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// maxPlayers is the most players any supported system or Aegis itself handles (four virtual pads).
const maxPlayers = 4

var (
	// "(2P)", "[4P]", "(2 Players)", "(1-4 Players)", "(2 jugadores)".
	reNamePlayers = regexp.MustCompile(`(?i)[\(\[]\s*(?:\d\s*-\s*)?(\d)\s*(?:p|players?|jugadores?|jug)\s*[\)\]]`)
	reNumber      = regexp.MustCompile(`\d+`)
)

// parsePlayersText turns the text of a <players> field ("1", "1-2", "2-4", "1+", "2 Players") into the most players
// the game supports. It returns 0 when the text holds no number.
func parsePlayersText(s string) int {
	best := 0
	for _, n := range reNumber.FindAllString(s, -1) {
		v, err := strconv.Atoi(n)
		if err == nil && v > best && v <= 99 {
			best = v
		}
	}
	return clampPlayers(best)
}

func clampPlayers(n int) int {
	switch {
	case n <= 0:
		return 0
	case n > maxPlayers:
		return maxPlayers
	}
	return n
}

// playersFromName reads a player count from a tag in the file name such as "(2P)" or "(1-4 Players)". It returns 0
// when the name says nothing.
func playersFromName(fileName string) int {
	m := reNamePlayers.FindStringSubmatch(fileName)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return clampPlayers(n)
}

type gamelistFile struct {
	Games []struct {
		Path    string `xml:"path"`
		Players string `xml:"players"`
	} `xml:"game"`
}

// loadGamelistPlayers reads dir/gamelist.xml (the EmulationStation / Batocera / RetroPie format) and returns the
// player count of every game that has one, keyed by lowercase file name. A missing or broken file gives an empty map.
func loadGamelistPlayers(dir string) map[string]int {
	out := map[string]int{}
	raw, err := os.ReadFile(filepath.Join(dir, "gamelist.xml"))
	if err != nil || len(raw) > 32<<20 {
		return out
	}
	var gl gamelistFile
	if err := xml.Unmarshal(raw, &gl); err != nil {
		return out
	}
	for _, g := range gl.Games {
		n := parsePlayersText(g.Players)
		if n == 0 {
			continue
		}
		p := strings.ReplaceAll(strings.TrimSpace(g.Path), "\\", "/")
		if i := strings.LastIndex(p, "/"); i >= 0 {
			p = p[i+1:]
		}
		if p != "" {
			out[strings.ToLower(p)] = n
			// A zip listed in gamelist.xml may have been unpacked on import (Game.zip became Game.nes): also match by name.
			if stem := strings.ToLower(stemOf(p)); stem != "" {
				if _, taken := out[stem]; !taken {
					out[stem] = n
				}
			}
		}
	}
	return out
}

// resolvePlayers picks the player count of a game and says whether it is known: the user's own meta file wins, then
// gamelist.xml, then a tag in the file name. Unknown games count as 1.
func resolvePlayers(metaPlayers int, gamelist map[string]int, fileName string) (players int, known bool) {
	if metaPlayers > 0 {
		return clampPlayers(metaPlayers), true
	}
	if n, ok := gamelist[strings.ToLower(fileName)]; ok {
		return n, true
	}
	if n, ok := gamelist[strings.ToLower(stemOf(fileName))]; ok {
		return n, true
	}
	if n := playersFromName(fileName); n > 0 {
		return n, true
	}
	return 1, false
}
