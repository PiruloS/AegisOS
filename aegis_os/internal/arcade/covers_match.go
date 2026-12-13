package arcade

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// Cover matching (0.8.8). Libretro thumbnails are named like "Sonic The Hedgehog (USA, Europe).png", the ROM may be
// "sonic the hedgehog [!].md" or, in arcade, a MAME short name ("sf2.zip"). Instead of guessing names against the
// server (one 404 per guess), the daemon reads the list of names of each thumbnail repo once and matches locally.

//go:embed arcade_names.tsv.gz
var arcadeNamesGz []byte

type arcadeName struct{ desc, parent string }

var (
	arcadeNamesOnce sync.Once
	arcadeNamesMap  map[string]arcadeName
)

// arcadeNames maps a FinalBurn Neo short name (sf2, kof97...) to its full title and parent set.
// Source: FinalBurn Neo arcade + Neo Geo DAT files (names only), embedded as arcade_names.tsv.gz.
func arcadeNames() map[string]arcadeName {
	arcadeNamesOnce.Do(func() {
		arcadeNamesMap = map[string]arcadeName{}
		zr, err := gzip.NewReader(bytes.NewReader(arcadeNamesGz))
		if err != nil {
			return
		}
		sc := bufio.NewScanner(zr)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			f := strings.Split(sc.Text(), "\t")
			if len(f) < 2 {
				continue
			}
			n := arcadeName{desc: f[1]}
			if len(f) > 2 {
				n.parent = f[2]
			}
			arcadeNamesMap[f[0]] = n
		}
	})
	return arcadeNamesMap
}

var (
	reAnyTag   = regexp.MustCompile(`\s*[\(\[][^\)\]]*[\)\]]`)
	reTagGroup = regexp.MustCompile(`[\(\[]([^\)\]]*)[\)\]]`)
	reSpaces   = regexp.MustCompile(`\s+`)
)

var foldMap = map[rune]string{
	'à': "a", 'á': "a", 'â': "a", 'ã': "a", 'ä': "a", 'å': "a", 'ā': "a", 'è': "e", 'é': "e", 'ê': "e", 'ë': "e",
	'ì': "i", 'í': "i", 'î': "i", 'ï': "i", 'ò': "o", 'ó': "o", 'ô': "o", 'õ': "o", 'ö': "o", 'ø': "o", 'ō': "o",
	'ù': "u", 'ú': "u", 'û': "u", 'ü': "u", 'ñ': "n", 'ç': "c", 'ß': "ss", 'æ': "ae", 'œ': "oe", 'ý': "y", 'ÿ': "y",
}

// titleKey is the comparable form of a game name: no tags, no accents, no punctuation, "Name, The" -> "the name",
// "&" -> "and". "Street Fighter II: The World" and "Street Fighter II_ The World" give the same key.
func titleKey(name string) string {
	s := strings.ToLower(reAnyTag.ReplaceAllString(name, ""))
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, ", the"); i > 0 && (i+5 == len(s) || s[i+5] == ' ' || s[i+5] == '-') {
		s = "the " + s[:i] + s[i+5:]
	}
	s = strings.ReplaceAll(s, "&", " and ")
	s = strings.NewReplacer("'", "", "’", "").Replace(s)
	var b strings.Builder
	for _, r := range s {
		if rep, ok := foldMap[r]; ok {
			b.WriteString(rep)
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	toks := strings.Fields(b.String())
	for i, t := range toks {
		if d, ok := romanDigits[t]; ok && i > 0 {
			toks[i] = d
		}
	}
	if n := len(toks); n > 2 && toks[n-1] == "i" {
		toks = toks[:n-1]
	}
	return strings.Join(toks, " ")
}

var romanDigits = map[string]string{"ii": "2", "iii": "3", "iv": "4", "v": "5", "vi": "6", "vii": "7", "viii": "8", "ix": "9"}

func squash(key string) string { return strings.ReplaceAll(key, " ", "") }

// nameTags returns the lower-case words found inside ( ) and [ ] of a name.
func nameTags(name string) []string {
	var out []string
	for _, m := range reTagGroup.FindAllStringSubmatch(name, -1) {
		for _, p := range strings.FieldsFunc(strings.ToLower(m[1]), func(r rune) bool { return r == ',' || r == ' ' || r == '-' }) {
			out = append(out, p)
		}
	}
	return out
}

var regionRank = map[string]int{"usa": 40, "world": 36, "europe": 30, "japan": 20, "en": 10}
var badTags = map[string]bool{"beta": true, "proto": true, "prototype": true, "demo": true, "sample": true, "unl": true,
	"pirate": true, "hack": true, "bootleg": true, "alt": true, "kiosk": true, "promo": true}

// scoreCandidate ranks an index name for a ROM; higher is better.
func scoreCandidate(romTags map[string]bool, cand string) int {
	score := 0
	ct := nameTags(cand)
	best := 0
	for _, t := range ct {
		if romTags[t] {
			score += 100
		}
		if r := regionRank[t]; r > best {
			best = r
		}
		if badTags[t] && !romTags[t] {
			score -= 60
		}
		if t == "disc" && !romTags[t] {
			score -= 5
		}
	}
	if best > 0 && len(romTags) == 0 {
		score += best
	} else {
		score += best / 4
	}
	score -= len(cand) / 20 // among equals prefer the shorter, plainer name
	return score
}

// coverIndex is the list of names available for one folder of the thumbnail server (Named_Boxarts or Named_Snaps).
type coverIndex struct {
	names   []string
	exact   map[string]string   // lower-case name -> name
	byKey   map[string][]string // titleKey -> names
	bySq    map[string][]string // squashed key -> names
	byLoose map[string][]string // key without small words (the, and, of...) -> names
	byToken map[string][]string // token -> keys (for fuzzy matching)
	sorted  []string            // all keys, sorted (prefix search)
}

func newCoverIndex(names []string) *coverIndex {
	ix := &coverIndex{names: names, exact: map[string]string{}, byKey: map[string][]string{}, bySq: map[string][]string{}, byLoose: map[string][]string{}, byToken: map[string][]string{}}
	for _, n := range names {
		ix.exact[strings.ToLower(n)] = n
		k := titleKey(n)
		if k == "" {
			continue
		}
		if _, seen := ix.byKey[k]; !seen {
			for _, tok := range strings.Fields(k) {
				ix.byToken[tok] = append(ix.byToken[tok], k)
			}
		}
		ix.byKey[k] = append(ix.byKey[k], n)
		ix.bySq[squash(k)] = append(ix.bySq[squash(k)], n)
		if lk := looseKey(k); lk != "" {
			ix.byLoose[lk] = append(ix.byLoose[lk], n)
		}
	}
	for k := range ix.byKey {
		ix.sorted = append(ix.sorted, k)
	}
	sort.Strings(ix.sorted)
	return ix
}

// prefix finds the one index title that starts with key + a subtitle (not a sequel number).
// Two or more different titles: no answer.
func (ix *coverIndex) prefix(key string, romTags map[string]bool) string {
	if len(strings.Fields(key)) < 2 && len(key) < 3 {
		return ""
	}
	p := key + " "
	i := sort.SearchStrings(ix.sorted, p)
	var hits []string
	for ; i < len(ix.sorted) && strings.HasPrefix(ix.sorted[i], p); i++ {
		rest := strings.Fields(ix.sorted[i][len(p):])
		if len(rest) > 0 && !isNumberToken(rest[0]) {
			hits = append(hits, ix.sorted[i])
		}
	}
	if len(hits) == 1 {
		return pickBest(romTags, ix.byKey[hits[0]])
	}
	return ""
}

func pickBest(romTags map[string]bool, cands []string) string {
	best, bestScore := "", -1<<30
	for _, c := range cands {
		if s := scoreCandidate(romTags, c); s > bestScore || (s == bestScore && c < best) {
			best, bestScore = c, s
		}
	}
	return best
}

// match finds the index name for a ROM. title/stem come from the scanner; extra are other names to try (arcade
// full titles). how says which rule matched (for tests and the report).
func (ix *coverIndex) match(stem string, extra []string) (name, how string) {
	if ix == nil || len(ix.names) == 0 {
		return "", ""
	}
	romTags := map[string]bool{}
	for _, t := range nameTags(stem) {
		romTags[t] = true
	}
	// 1. the exact file name, then the same after Libretro's character replacement.
	for _, c := range append([]string{stem}, extra...) {
		if n, ok := ix.exact[strings.ToLower(sanitizeLibretroName(c))]; ok {
			return n, "exact"
		}
	}
	// 2. same title without tags/punctuation/accents; the region tags pick the version.
	for i, c := range append([]string{stem}, extra...) {
		k := titleKey(c)
		if k == "" {
			continue
		}
		tags := romTags
		if i > 0 {
			tags = map[string]bool{}
			for _, t := range nameTags(c) {
				tags[t] = true
			}
		}
		if cs := ix.byKey[k]; len(cs) > 0 {
			return pickBest(tags, cs), "title"
		}
		if cs := ix.bySq[squash(k)]; len(cs) > 0 {
			return pickBest(tags, cs), "spacing"
		}
	}
	// 2b. same words once small words are dropped: "Adventures of Kid Kleets" = "The Adventures of Kid Kleets",
	// "Batman & Robin" = "Batman Robin".
	for i, c := range append([]string{stem}, extra...) {
		if lk := looseKey(titleKey(c)); lk != "" {
			if cs := ix.byLoose[lk]; len(cs) > 0 {
				tags := romTags
				if i > 0 {
					tags = map[string]bool{}
					for _, t := range nameTags(c) {
						tags[t] = true
					}
				}
				return pickBest(tags, cs), "loose"
			}
		}
	}
	// 3. subtitle: "Street Racer" is the start of "Street Racer - Speedway II" (only when one title starts so).
	for _, c := range append([]string{stem}, extra...) {
		if n := ix.prefix(titleKey(c), romTags); n != "" {
			return n, "subtitle"
		}
	}
	// 4. close names: same numbers, 85% of the words in common.
	for _, c := range append([]string{stem}, extra...) {
		if n := ix.fuzzy(titleKey(c), romTags); n != "" {
			return n, "fuzzy"
		}
	}
	return "", ""
}

func isNumberToken(t string) bool {
	if t == "" {
		return false
	}
	if unicode.IsDigit(rune(t[0])) {
		return true
	}
	switch t {
	case "i", "ii", "iii", "iv", "v", "vi", "vii", "viii", "ix", "x", "xi", "xii", "xiii":
		return true
	}
	return false
}

func (ix *coverIndex) fuzzy(key string, romTags map[string]bool) string {
	toks := strings.Fields(key)
	if len(toks) < 2 {
		return ""
	}
	want := map[string]bool{}
	var nums []string
	for _, t := range toks {
		want[t] = true
		if isNumberToken(t) {
			nums = append(nums, t)
		}
	}
	// candidate keys: those that share the two rarest tokens (shortest posting lists)
	sorted := append([]string(nil), toks...)
	sort.Slice(sorted, func(i, j int) bool { return len(ix.byToken[sorted[i]]) < len(ix.byToken[sorted[j]]) })
	seen := map[string]bool{}
	bestKey, bestSim := "", 0.0
	for i := 0; i < len(sorted) && i < 2; i++ {
		for _, k := range ix.byToken[sorted[i]] {
			if seen[k] {
				continue
			}
			seen[k] = true
			ct := strings.Fields(k)
			common := 0
			cnums := 0
			okNums := true
			for _, t := range ct {
				if want[t] {
					common++
				}
				if isNumberToken(t) {
					cnums++
					if !want[t] {
						okNums = false
					}
				}
			}
			if !okNums || cnums != len(nums) {
				continue
			}
			sim := float64(common) / float64(len(ct)+len(toks)-common)
			if sim > bestSim || (sim == bestSim && k < bestKey) {
				bestKey, bestSim = k, sim
			}
		}
	}
	if bestSim >= 0.85 {
		return pickBest(romTags, ix.byKey[bestKey])
	}
	return ix.contained(toks, nums, romTags)
}

// contained finds a name whose words all appear in the ROM's name (or the other way round) when the shorter one has
// at least 3 words, the same numbers, and the longer has at most 4 extra words: "Austin Powers Underground Lair" and
// "Austin Powers Welcome to My Underground Lair". Two different answers: no answer.
func (ix *coverIndex) contained(toks, nums []string, romTags map[string]bool) string {
	if len(toks) < 3 {
		return ""
	}
	want := map[string]bool{}
	for _, t := range toks {
		want[t] = true
	}
	seen := map[string]bool{}
	var hits []string
	for _, t := range toks {
		if len(ix.byToken[t]) > 400 { // very common word: skip it as an entry point
			continue
		}
		for _, k := range ix.byToken[t] {
			if seen[k] {
				continue
			}
			seen[k] = true
			ct := strings.Fields(k)
			short, long := toks, ct
			if len(ct) < len(toks) {
				short, long = ct, toks
			}
			if len(short) < 3 || len(long)-len(short) > 4 {
				continue
			}
			inLong := map[string]bool{}
			for _, x := range long {
				inLong[x] = true
			}
			ok := true
			for _, x := range short {
				if !inLong[x] {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			cn := 0
			for _, x := range ct {
				if isNumberToken(x) {
					cn++
					if !want[x] {
						ok = false
					}
				}
			}
			if ok && cn == len(nums) {
				hits = append(hits, k)
			}
		}
	}
	if len(hits) > 1 {
		// several candidates: the one with the fewest extra words wins when it is alone in that
		best, n := "", 0
		bestExtra := 1 << 30
		for _, h := range hits {
			extra := len(strings.Fields(h)) - len(toks)
			if extra < 0 {
				extra = -extra
			}
			switch {
			case extra < bestExtra:
				best, bestExtra, n = h, extra, 1
			case extra == bestExtra:
				n++
			}
		}
		if n == 1 {
			hits = []string{best}
		}
	}
	if len(hits) == 1 {
		return pickBest(romTags, ix.byKey[hits[0]])
	}
	return ""
}

var looseWords = map[string]bool{"the": true, "a": true, "an": true, "and": true, "of": true, "in": true, "for": true,
	"to": true, "vs": true, "on": true, "at": true, "de": true, "la": true, "le": true}

// looseKey drops small words from a titleKey. A key made only of small words gives "".
func looseKey(key string) string {
	toks := strings.Fields(key)
	out := toks[:0:0]
	for _, t := range toks {
		if !looseWords[t] {
			out = append(out, t)
		}
	}
	return strings.Join(out, " ")
}

// arcadeTitles returns the full titles (own, then parent's) of a MAME/FBNeo short name.
func arcadeTitles(stem string) []string {
	m := arcadeNames()
	var out []string
	cur := strings.ToLower(stem)
	if _, ok := m[cur]; !ok {
		// Hacks and bootlegs ("kof97pls", "sf2m7") are named after the game plus a suffix: use the longest known
		// short name that starts the file name (at least 4 letters, suffix of at most 6 characters).
		for n := len(cur) - 1; n >= 4 && len(cur)-n <= 6; n-- {
			if _, ok := m[cur[:n]]; ok {
				cur = cur[:n]
				break
			}
		}
	}
	for i := 0; i < 3; i++ {
		n, ok := m[cur]
		if !ok {
			break
		}
		out = append(out, n.desc)
		if n.parent == "" {
			break
		}
		cur = n.parent
	}
	return out
}
