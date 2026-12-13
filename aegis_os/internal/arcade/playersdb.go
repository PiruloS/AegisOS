package arcade

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"hash/crc32"
	"io"
	"sort"
	"strings"
	"sync"
)

// Players index (0.9.1). Maximum players per game, built offline by cmd/mkplayersdb from libretro-database
// metadat/maxusers (CC BY-SA 4.0) and the MAME 2003-Plus listing. See THIRD_PARTY.md.
//
// Format (after gunzip): u8 sections; each: u8 len, name, u32 BE count, count x 4 bytes (3 bytes of CRC32 of the key,
// big endian, then players), sorted by hash. A 24-bit hash gives about 0.01% false hits per section.

//go:embed players_db.bin.gz
var playersDBGz []byte

type playersSection []uint32 // hash24<<8 | players, sorted

var (
	playersDBOnce sync.Once
	playersDB     map[string]playersSection
)

// playersArcadeSection holds MAME short names; every arcade-like system looks there.
const playersArcadeSection = "arcade"

var playersArcadeSystems = map[string]bool{
	"mame": true, "verticalarcade": true, "neogeo": true, "cps1": true, "cps2": true, "cps3": true, "arcade": true,
	"kofhacks": true, "streetfighterhacks": true, "mortalkombat": true, "naomi": true, "atomiswave": true,
}

// playersSectionAlias: systems that share a list (the other one is tried second).
var playersSectionAlias = map[string]string{"gbc": "gb", "gb": "gbc", "msx": "msx2", "msx2": "msx"}

// PlayersKey is the comparable form of a game name used by the index (titleKey without a leading article).
func PlayersKey(name string) string {
	k := titleKey(name)
	for _, a := range [...]string{"the ", "a ", "an "} {
		if strings.HasPrefix(k, a) {
			return k[len(a):]
		}
	}
	return k
}

func playersHash(key string) uint32 { return crc32.ChecksumIEEE([]byte(key)) >> 8 }

// PlayersDBEntry packs one index row for the generator.
func PlayersDBEntry(key string, players int) uint32 {
	if players > 15 {
		players = 15
	}
	return playersHash(key)<<8 | uint32(players)
}

// EncodePlayersDB writes sections in the index format (not gzipped). Used by cmd/mkplayersdb and tests.
func EncodePlayersDB(sections map[string][]uint32) []byte {
	names := make([]string, 0, len(sections))
	for n := range sections {
		names = append(names, n)
	}
	sort.Strings(names)
	var b bytes.Buffer
	b.WriteByte(byte(len(names)))
	for _, n := range names {
		rows := append([]uint32(nil), sections[n]...)
		sort.Slice(rows, func(i, j int) bool { return rows[i] < rows[j] })
		b.WriteByte(byte(len(n)))
		b.WriteString(n)
		var c [4]byte
		binary.BigEndian.PutUint32(c[:], uint32(len(rows)))
		b.Write(c[:])
		for _, r := range rows {
			binary.BigEndian.PutUint32(c[:], r)
			b.Write(c[:])
		}
	}
	return b.Bytes()
}

func decodePlayersDB(raw []byte) map[string]playersSection {
	out := map[string]playersSection{}
	if len(raw) < 1 {
		return out
	}
	n, p := int(raw[0]), 1
	for i := 0; i < n; i++ {
		if p >= len(raw) {
			return out
		}
		l := int(raw[p])
		p++
		if p+l+4 > len(raw) {
			return out
		}
		name := string(raw[p : p+l])
		p += l
		cnt := int(binary.BigEndian.Uint32(raw[p:]))
		p += 4
		if cnt < 0 || p+cnt*4 > len(raw) {
			return out
		}
		sec := make(playersSection, cnt)
		for j := range sec {
			sec[j] = binary.BigEndian.Uint32(raw[p:])
			p += 4
		}
		out[name] = sec
	}
	return out
}

func loadPlayersDB() map[string]playersSection {
	playersDBOnce.Do(func() {
		playersDB = map[string]playersSection{}
		zr, err := gzip.NewReader(bytes.NewReader(playersDBGz))
		if err != nil {
			return
		}
		raw, err := io.ReadAll(zr)
		if err != nil {
			return
		}
		playersDB = decodePlayersDB(raw)
	})
	return playersDB
}

func (s playersSection) find(key string) int {
	h := playersHash(key)
	i := sort.Search(len(s), func(i int) bool { return s[i]>>8 >= h })
	best := 0
	for ; i < len(s) && s[i]>>8 == h; i++ {
		if v := int(s[i] & 0xff); v > best {
			best = v
		}
	}
	return best
}

// LookupPlayers returns the maximum players the index knows for a ROM file of a system, or 0 when it does not know
// the game. The result is capped at maxPlayers.
func LookupPlayers(systemKey, fileName string) int {
	db := loadPlayersDB()
	stem := stemOf(fileName)
	if playersArcadeSystems[systemKey] {
		return clampPlayers(db[playersArcadeSection].find(strings.ToLower(stem)))
	}
	key := PlayersKey(stem)
	if key == "" {
		return 0
	}
	if n := db[systemKey].find(key); n > 0 {
		return clampPlayers(n)
	}
	if alt, ok := playersSectionAlias[systemKey]; ok {
		return clampPlayers(db[alt].find(key))
	}
	return 0
}

// FilterMultiplayer keeps the games known to take 2 or more players. The input is not changed.
func FilterMultiplayer(games []GameEntry) []GameEntry {
	out := make([]GameEntry, 0, len(games)/3)
	for _, g := range games {
		if g.PlayersKnown && g.Players >= 2 {
			out = append(out, g)
		}
	}
	return out
}

// SortByPlayers orders games by most players first, then by title. Unknown games go last. It sorts in place.
func SortByPlayers(games []GameEntry) {
	sort.SliceStable(games, func(i, j int) bool {
		a, b := games[i], games[j]
		if a.PlayersKnown != b.PlayersKnown {
			return a.PlayersKnown
		}
		if a.Players != b.Players {
			return a.Players > b.Players
		}
		return strings.ToLower(a.Title) < strings.ToLower(b.Title)
	})
}
