package arcade

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ScrapeProgress reports live cover scraping status.
type ScrapeProgress struct {
	Done       int    `json:"scrapeDone"`
	Total      int    `json:"scrapeTotal"`
	Downloaded int    `json:"scrapeDownloaded"`
	Current    string `json:"scrapeCurrent"`
	NotFound   int    `json:"scrapeNotFound"`
	NetFailed  int    `json:"scrapeNetFailed"`
	Skipped    int    `json:"scrapeSkipped"`
}

// BuildScraperCandidates builds prioritized Libretro thumbnail names for a ROM (guess mode, used only when no
// list of names could be read for the system).
func BuildScraperCandidates(title, stem string) []string {
	var out []string
	seen := make(map[string]bool)
	add := func(raw string) {
		clean := sanitizeLibretroName(raw)
		if clean == "" {
			return
		}
		low := strings.ToLower(clean)
		if seen[low] {
			return
		}
		seen[low] = true
		out = append(out, clean)
	}
	add(title)
	add(stem)
	cleanStem := strings.TrimSpace(reTagParens.ReplaceAllString(stem, ""))
	add(cleanStem)
	if cleanStem != "" && !strings.Contains(cleanStem, "(") {
		add(cleanStem + " (USA)")
		add(cleanStem + " (World)")
		add(cleanStem + " (Europe)")
	}
	if title != "" && !strings.Contains(title, "(") {
		add(title + " (USA)")
		add(title + " (World)")
	}
	return out
}

func sanitizeLibretroName(raw string) string {
	replacer := strings.NewReplacer(
		"&", "_", "*", "_", "/", "_", ":", "_", "<", "_",
		">", "_", "?", "_", "\\", "_", "|", "_", `"`, "_", "`", "_",
	)
	return strings.TrimSpace(replacer.Replace(raw))
}

func escapePathSegment(s string) string {
	return strings.ReplaceAll(url.PathEscape(s), "+", "%20")
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func thumbCandidateURLs(customBase, folder, kind, gameName string) []string {
	fileSeg := escapePathSegment(gameName + ".png")
	if customBase != "" {
		return []string{fmt.Sprintf("%s/%s/%s/%s", customBase, escapePathSegment(folder), kind, fileSeg)}
	}
	ghRepo := strings.ReplaceAll(folder, " ", "_")
	return []string{
		fmt.Sprintf("https://raw.githubusercontent.com/libretro-thumbnails/%s/master/%s/%s", ghRepo, kind, fileSeg),
		fmt.Sprintf("https://thumbnails.libretro.com/%s/%s/%s", escapePathSegment(folder), kind, fileSeg),
	}
}

// Scraper limits.
const (
	scrapeDefaultWorkers = 12
	scrapeMaxWorkers     = 24
	scrapeMinParallel    = 2 // never throttle below this many requests at once
	scrapeMaxNetErrs     = 25
	scrapeMissTTL        = 30 * 24 * time.Hour
	scrapeProbeWait      = 3 * time.Second
	scrapeMissFile       = ".scrape_miss.json"
	scrapeMaxAttempts    = 3
	scrapeMaxRetryAfter  = 60 * time.Second
)

// scrapeRetryWaits are the pauses before the 2nd and 3rd try of a request (5xx or connection error only).
// scrapeProbeBackoff is the pause before the second "is the network up?" check, before giving up.
var scrapeProbeBackoff = 5 * time.Second

var scrapeRetryWaits = []time.Duration{1 * time.Second, 3 * time.Second}

var scrapeWorkersOverride atomic.Int32

// SetScrapeWorkers sets how many downloads run at once (1..24). 0 goes back to the default (12, or the
// AEGIS_COVER_WORKERS environment variable).
func SetScrapeWorkers(n int) { scrapeWorkersOverride.Store(int32(n)) }

// ScrapeWorkers is the number of parallel downloads the next search will use.
func ScrapeWorkers() int {
	n := int(scrapeWorkersOverride.Load())
	if n == 0 {
		if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("AEGIS_COVER_WORKERS"))); err == nil {
			n = v
		}
	}
	if n <= 0 {
		n = scrapeDefaultWorkers
	}
	if n > scrapeMaxWorkers {
		n = scrapeMaxWorkers
	}
	return n
}

type thumbResult int

const (
	thumbOK thumbResult = iota
	thumbMissing
	thumbNetErr
	thumbLocalErr // could not write here (disk full, folder not writable): not the server's fault
)

const (
	thumbMinBytes = 256
	thumbMaxBytes = 8 << 20
	partMaxAge    = time.Hour
)

var pngSig = []byte("\x89PNG\r\n\x1a\n")

// validPNGFile: the file exists, has at least thumbMinBytes and starts with the PNG signature. A shorter file or one
// without the signature (0 bytes, an HTML page saved by mistake) counts as absent, so the search replaces it.
func validPNGFile(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() || fi.Size() < thumbMinBytes {
		return false
	}
	var h [8]byte
	if _, err := io.ReadFull(f, h[:]); err != nil {
		return false
	}
	return string(h[:]) == string(pngSig)
}

// cleanStaleParts removes *.part files older than an hour (left by a power cut) under dir.
func cleanStaleParts(dir string) {
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".part") {
			return nil
		}
		if fi, e := d.Info(); e == nil && time.Since(fi.ModTime()) > partMaxAge {
			_ = os.Remove(p)
		}
		return nil
	})
}

// gate is shared by all workers: a server answer "429 slow down" pauses everybody and lowers the number of
// requests in flight; a long run of good answers raises it again.
type gate struct {
	mu     sync.Mutex
	until  time.Time
	slots  chan struct{}
	held   int // slots taken out of use because of 429
	max    int
	okRun  int
	last   time.Time    // last 429
	Limits atomic.Int32 // times the server asked us to slow down
}

func newGate(n int) *gate {
	g := &gate{slots: make(chan struct{}, n), max: n}
	for i := 0; i < n; i++ {
		g.slots <- struct{}{}
	}
	return g
}

func (g *gate) acquire(ctx context.Context) bool {
	if g == nil {
		return true
	}
	for {
		g.mu.Lock()
		wait := time.Until(g.until)
		g.mu.Unlock()
		if wait > 0 && !sleepCtx(ctx, wait) {
			return false
		}
		select {
		case <-g.slots:
			return true
		case <-ctx.Done():
			return false
		}
	}
}

func (g *gate) release() {
	if g != nil {
		g.slots <- struct{}{}
	}
}

func (g *gate) good() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.okRun++
	if g.okRun >= 100 && g.held > 0 {
		g.okRun = 0
		g.held--
		g.slots <- struct{}{}
	}
}

// recentlySlowed: the server said "slow down" in the last d. Those errors do not mean the network is dead.
func (g *gate) recentlySlowed(d time.Duration) bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return !g.last.IsZero() && time.Since(g.last) < d
}

// slow is called on 429: pause everyone for d and take half of the free slots out of use.
func (g *gate) slow(d time.Duration) {
	if g == nil {
		return
	}
	g.Limits.Add(1)
	if d <= 0 {
		d = 5 * time.Second
	}
	if d > scrapeMaxRetryAfter {
		d = scrapeMaxRetryAfter
	}
	g.mu.Lock()
	if t := time.Now().Add(d); t.After(g.until) {
		g.until = t
	}
	g.okRun = 0
	g.last = time.Now()
	take := (g.max - g.held) / 2
	if g.max-g.held-take < scrapeMinParallel {
		take = g.max - g.held - scrapeMinParallel
	}
	for ; take > 0; take-- {
		select {
		case <-g.slots:
			g.held++
		default:
			take = 0
		}
	}
	g.mu.Unlock()
}

// flights makes sure one remote file is downloaded once per run: other ROMs that match the same cover copy it.
type flights struct {
	mu   sync.Mutex
	done map[string]string        // key -> local file already downloaded
	busy map[string]chan struct{} // key -> closed when the download ends
	bad  map[string]thumbResult   // key -> how it failed in this run (C-B4: the waiters do not ask again)
}

func newFlights() *flights {
	return &flights{done: map[string]string{}, busy: map[string]chan struct{}{}, bad: map[string]thumbResult{}}
}

func copyLocal(src, dst string) bool {
	in, err := os.Open(src)
	if err != nil {
		return false
	}
	defer in.Close()
	if os.MkdirAll(filepath.Dir(dst), 0o755) != nil {
		return false
	}
	tmp := dst + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return false
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err != nil || cerr != nil {
		_ = os.Remove(tmp)
		return false
	}
	if renameRetry(tmp, dst) != nil {
		_ = os.Remove(tmp)
		return false
	}
	return true
}

// get returns thumbOK when dst now has the file key. fn does the real download.
func (f *flights) get(ctx context.Context, key, dst string, fn func() thumbResult) (res thumbResult, reused bool) {
	for {
		f.mu.Lock()
		if p, ok := f.done[key]; ok {
			f.mu.Unlock()
			if p == dst || copyLocal(p, dst) {
				return thumbOK, true
			}
			return thumbNetErr, true
		}
		if r, ok := f.bad[key]; ok {
			f.mu.Unlock()
			return r, true
		}
		ch, busy := f.busy[key]
		if !busy {
			ch = make(chan struct{})
			f.busy[key] = ch
			f.mu.Unlock()
			res = fn()
			f.mu.Lock()
			if res == thumbOK {
				f.done[key] = dst
			} else {
				f.bad[key] = res
			}
			delete(f.busy, key)
			close(ch)
			f.mu.Unlock()
			return res, false
		}
		f.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return thumbNetErr, false
		}
	}
}

// CoversProgress is the cover part of arcade.import_progress (0.8.8).
type CoversProgress struct {
	Workers   int                `json:"workers"`
	Found     int                `json:"found"`      // downloaded in this search
	Have      int                `json:"have"`       // already on the TV before
	NotFound  int                `json:"not_found"`  // the server has no cover with that name
	NetFailed int                `json:"net_failed"` // the network or the server failed; try again later
	Skipped   int                `json:"unsupported"`
	Throttled int                `json:"throttled"` // times the server said "slow down"
	Source    string             `json:"source"`    // where the lists of names came from
	Systems   []CoversSystemStat `json:"systems,omitempty"`
	Warnings  []string           `json:"warnings,omitempty"`
}

// CoversSystemStat is one row of the final summary.
type CoversSystemStat struct {
	System    string `json:"system"`
	Total     int    `json:"total"`
	Have      int    `json:"have"`       // with cover at the end (already there + downloaded)
	NotFound  int    `json:"not_found"`  // no cover exists on the server
	NetFailed int    `json:"net_failed"` // failed by network
}

type coversStats struct {
	mu        sync.Mutex
	c         CoversProgress
	perSystem map[string]*CoversSystemStat
}

func (s *coversStats) snapshot() *CoversProgress {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.c
	c.Systems = nil
	keys := make([]string, 0, len(s.perSystem))
	for k := range s.perSystem {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		c.Systems = append(c.Systems, *s.perSystem[k])
	}
	c.Warnings = append([]string(nil), s.c.Warnings...)
	return &c
}

// LastCoversSummary returns the cover counters of the current or last search, or nil.
func LastCoversSummary() *CoversProgress {
	r := curRun.Load()
	if r == nil {
		return nil
	}
	return r.covers.Load().snapshot()
}

func defaultScrapeClient(workers int) *http.Client {
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 6 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:          workers * 2,
		MaxIdleConnsPerHost:   workers,
		MaxConnsPerHost:       workers + 2,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 12 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	return &http.Client{Timeout: 25 * time.Second, Transport: tr}
}

// RunScraper downloads missing boxarts and snaps from baseURL (or default GitHub/Libretro mirrors).
func RunScraper(repo *Repository, baseURL string, client *http.Client, onProgress func(ScrapeProgress)) int {
	return RunScraperContext(context.Background(), repo, baseURL, client, onProgress)
}

// RunScraperContext is RunScraper that stops when ctx is cancelled (or when the import is cancelled with
// CancelImport). Many downloads run at once (ScrapeWorkers). Names are matched locally against the list of names of
// each thumbnail repo, so no request is wasted on a guess. It stops by itself when the network is down.
// Progress goes to onProgress and to arcade.import_progress (kind "caratulas", phase "caratulas").
func RunScraperContext(ctx context.Context, repo *Repository, baseURL string, client *http.Client, onProgress func(ScrapeProgress)) int {
	customBase := strings.TrimRight(baseURL, "/")
	workers := ScrapeWorkers()
	if client == nil {
		client = defaultScrapeClient(workers)
	}
	all := repo.ScanGames()
	var games []GameEntry
	for _, g := range all {
		if _, ok := libretroSources[g.SystemKey]; ok {
			games = append(games, g)
		}
	}
	total := len(games)
	var progMu sync.Mutex
	report := func(p ScrapeProgress) {
		if onProgress != nil {
			progMu.Lock()
			onProgress(p)
			progMu.Unlock()
		}
	}

	run := activeRun()
	owned := false
	if run == nil {
		if r, err := beginImport("caratulas"); err == nil {
			run, owned = r, true
		}
	}
	stats := &coversStats{perSystem: map[string]*CoversSystemStat{}}
	stats.c.Workers = workers
	stats.c.Skipped = len(all) - total
	if run != nil {
		run.covers.Store(stats)
		run.partial.Store(false)
		run.addTotal(int64(total), 0)
		run.setPhase("caratulas", "")
	}
	defer func() {
		if owned {
			run.end()
		}
	}()

	cleanStaleParts(repo.CoversDir())
	cleanStaleParts(repo.BackdropsDir())
	if !scraperNetworkUp(ctx, client, customBase) {
		report(ScrapeProgress{Done: total, Total: total, Current: "Sin Internet"})
		return 0
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if run != nil {
		stop := make(chan struct{})
		defer close(stop)
		go func() {
			t := time.NewTicker(200 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-stop:
					return
				case <-t.C:
					if run.canceled.Load() {
						cancel()
						return
					}
				}
			}
		}()
	}

	// 1. lists of names, one per thumbnail repo needed
	store := newIndexStore(repo.CoversDir(), customBase, client)
	need := map[string]bool{}
	var folders []string
	for _, g := range games {
		for _, f := range libretroSources[g.SystemKey] {
			if !need[f] {
				need[f] = true
				folders = append(folders, f)
			}
		}
	}
	sort.Strings(folders)
	srcSeen := map[string]bool{}
	for _, f := range folders {
		if ctx.Err() != nil {
			break
		}
		if run != nil {
			run.setPhase("caratulas", "Leyendo lista: "+f)
		}
		report(ScrapeProgress{Total: total, Current: "Leyendo lista: " + f})
		if fi := store.get(ctx, f); fi != nil {
			srcSeen[fi.source] = true
		}
	}
	var srcs []string
	for k := range srcSeen {
		srcs = append(srcs, k)
	}
	sort.Strings(srcs)
	stats.mu.Lock() // the progress poller reads stats while we write (found by -race)
	stats.c.Source = strings.Join(srcs, "+")
	stats.c.Warnings = append(stats.c.Warnings, store.Warnings...)
	stats.mu.Unlock()

	g := newGate(workers)
	fl := newFlights()
	misses := loadScrapeMisses(filepath.Join(repo.CoversDir(), scrapeMissFile))
	var downloaded, done, notFound, netFailed, haveBefore int32
	var netErrRun, aborted, localFull, probing int32

	// note counts a run of network errors. Before giving up it asks again whether the network is really down
	// (a Wi-Fi blip or a 429 run is not "no Internet"). A local write error (disk full) stops the run at once.
	note := func(r thumbResult) {
		switch r {
		case thumbLocalErr:
			atomic.StoreInt32(&localFull, 1)
			atomic.StoreInt32(&aborted, 1)
			cancel()
		case thumbNetErr:
			if g.recentlySlowed(30 * time.Second) {
				return // 429 answers are not a dead network; the gate already slows everybody down
			}
			if int(atomic.AddInt32(&netErrRun, 1)) < scrapeMaxNetErrs || !atomic.CompareAndSwapInt32(&probing, 0, 1) {
				return
			}
			up := scraperNetworkUp(ctx, client, customBase)
			if !up && sleepCtx(ctx, scrapeProbeBackoff) {
				up = scraperNetworkUp(ctx, client, customBase)
			}
			atomic.StoreInt32(&probing, 0)
			if up {
				atomic.StoreInt32(&netErrRun, 0)
			} else if ctx.Err() == nil {
				atomic.StoreInt32(&aborted, 1)
				cancel()
			}
		default:
			atomic.StoreInt32(&netErrRun, 0)
		}
	}
	// fetchNamed downloads one known file name.
	fetchNamed := func(folder, kind, name, dst string) thumbResult {
		res, reused := fl.get(ctx, folder+"|"+kind+"|"+name, dst, func() thumbResult {
			return downloadThumbG(ctx, client, g, customBase, folder, kind, name, dst)
		})
		if !reused {
			note(res)
		}
		return res
	}
	// probe is the old way: try guessed names on the server. Used only when the list of names is missing.
	probe := func(folder, kind string, cands []string, dst string) (matched string, netErr bool) {
		for _, cand := range cands {
			if ctx.Err() != nil {
				return "", true
			}
			switch fetchNamed(folder, kind, cand, dst) {
			case thumbOK:
				return cand, false
			case thumbNetErr, thumbLocalErr:
				netErr = true
			}
		}
		return "", netErr
	}

	// resolveKind finds and downloads one kind (cover or snap). have: file existed. found: now there.
	// verdict: "", "notfound" (the server has none) or "net" (failed).
	resolveKind := func(gm GameEntry, stem, kind, dst string, prefer map[string]string) (found bool, verdict string, usedFolder, usedName string) {
		extra := []string{}
		if gm.SystemKey == "arcade" || gm.SystemKey == "neogeo" || gm.SystemKey == "naomi" || gm.SystemKey == "atomiswave" {
			extra = append(extra, arcadeTitles(stem)...)
		}
		if gm.Title != "" && gm.Title != stem {
			extra = append(extra, gm.Title)
		}
		sawNet, noIndex := false, false
		for _, folder := range libretroSources[gm.SystemKey] {
			if ctx.Err() != nil {
				return false, "net", "", ""
			}
			fi := store.get(ctx, folder)
			if fi == nil {
				noIndex = true
				continue
			}
			ix := fi.box
			if kind == "Named_Titles" {
				ix = fi.title
			}
			if kind == "Named_Snaps" {
				ix = fi.snap
				if n, ok := prefer[folder]; ok && ix.exact[strings.ToLower(n)] != "" {
					// same name as the cover: the snap of the same game
					switch fetchNamed(folder, kind, ix.exact[strings.ToLower(n)], dst) {
					case thumbOK:
						return true, "", folder, n
					case thumbNetErr, thumbLocalErr:
						sawNet = true
					}
					continue
				}
			}
			name, _ := ix.match(stem, extra)
			if name == "" {
				continue
			}
			switch fetchNamed(folder, kind, name, dst) {
			case thumbOK:
				return true, "", folder, name
			case thumbNetErr, thumbLocalErr:
				sawNet = true
			}
		}
		if sawNet {
			return false, "net", "", ""
		}
		if noIndex && kind != "Named_Titles" {
			// no list for some folder: guess names there (and remember the misses as before)
			key := "c:"
			if kind == "Named_Snaps" {
				key = "s:"
			}
			key += gm.SystemKey + "/" + stem
			if misses.recent(key) {
				return false, "notfound", "", ""
			}
			cands := BuildScraperCandidates(gm.Title, stem)
			for _, folder := range libretroSources[gm.SystemKey] {
				if store.get(ctx, folder) != nil {
					continue
				}
				m, ne := probe(folder, kind, cands, dst)
				if m != "" {
					return true, "", folder, m
				}
				if ne {
					return false, "net", "", ""
				}
			}
			misses.add(key)
		}
		return false, "notfound", "", ""
	}

	process := func(gm GameEntry) {
		stem := stemOf(gm.FileName)
		coverDst := filepath.Join(repo.CoversDir(), gm.SystemKey, stem+".png")
		snapDst := filepath.Join(repo.BackdropsDir(), gm.SystemKey, stem+".png")
		st := stats
		row := func(f func(r *CoversSystemStat)) {
			st.mu.Lock()
			r := st.perSystem[gm.SystemKey]
			if r == nil {
				r = &CoversSystemStat{System: gm.SystemKey}
				st.perSystem[gm.SystemKey] = r
			}
			f(r)
			st.mu.Unlock()
		}
		row(func(r *CoversSystemStat) { r.Total++ })
		if validPNGFile(coverDst) {
			atomic.AddInt32(&haveBefore, 1)
			row(func(r *CoversSystemStat) { r.Have++ })
		} else {
			ok, verdict, folder, name := resolveKind(gm, stem, "Named_Boxarts", coverDst, nil)
			switch {
			case ok:
				atomic.AddInt32(&downloaded, 1)
				row(func(r *CoversSystemStat) { r.Have++ })
			case verdict == "net":
				if ctx.Err() == nil || atomic.LoadInt32(&aborted) == 1 {
					atomic.AddInt32(&netFailed, 1)
					row(func(r *CoversSystemStat) { r.NetFailed++ })
				}
			default:
				// No boxart on the server: a title screen, then a gameplay snap, is better than an empty tile.
				// shortcut: the fallback image is stored as the cover; a real boxart added later to the
				// server is not picked up until the cover file is deleted. Revisit when covers get a "kind" flag.
				got := false
				for _, k := range []string{"Named_Titles", "Named_Snaps"} {
					if ctx.Err() != nil {
						break
					}
					if ok2, _, _, _ := resolveKind(gm, stem, k, coverDst, nil); ok2 {
						got = true
						break
					}
				}
				if got {
					atomic.AddInt32(&downloaded, 1)
					row(func(r *CoversSystemStat) { r.Have++ })
				} else {
					atomic.AddInt32(&notFound, 1)
					row(func(r *CoversSystemStat) { r.NotFound++ })
				}
			}
			if ok && !validPNGFile(snapDst) && ctx.Err() == nil {
				resolveKind(gm, stem, "Named_Snaps", snapDst, map[string]string{folder: name})
			}
			return
		}
		if !validPNGFile(snapDst) && ctx.Err() == nil {
			resolveKind(gm, stem, "Named_Snaps", snapDst, nil)
		}
	}

	jobs := make(chan GameEntry)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for gm := range jobs {
				if run != nil {
					run.setPhase("caratulas", gm.Title)
				}
				process(gm)
				if ctx.Err() != nil && atomic.LoadInt32(&aborted) == 0 {
					continue // cancelled in the middle: this one is not finished
				}
				d := int(atomic.AddInt32(&done, 1))
				if run != nil {
					run.fileDone(0)
				}
				report(ScrapeProgress{Done: d, Total: total,
					Downloaded: int(atomic.LoadInt32(&downloaded)), Current: gm.Title,
					NotFound: int(atomic.LoadInt32(&notFound)), NetFailed: int(atomic.LoadInt32(&netFailed)),
					Skipped: int(atomic.LoadInt32(&haveBefore))})
				stats.mu.Lock()
				stats.c.Found = int(atomic.LoadInt32(&downloaded))
				stats.c.Have = int(atomic.LoadInt32(&haveBefore))
				stats.c.NotFound = int(atomic.LoadInt32(&notFound))
				stats.c.NetFailed = int(atomic.LoadInt32(&netFailed))
				stats.c.Throttled = int(g.Limits.Load())
				stats.mu.Unlock()
			}
		}()
	}
feed:
	for _, gm := range games {
		select {
		case jobs <- gm:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()

	misses.save()
	repo.InvalidateCache()
	stats.mu.Lock()
	if atomic.LoadInt32(&localFull) == 1 {
		stats.c.Warnings = append(stats.c.Warnings, "sin espacio: no se pudo guardar en el disco; libera espacio y vuelve a buscar")
	}
	stats.c.Found = int(atomic.LoadInt32(&downloaded))
	stats.c.Have = int(atomic.LoadInt32(&haveBefore))
	stats.c.NotFound = int(atomic.LoadInt32(&notFound))
	stats.c.NetFailed = int(atomic.LoadInt32(&netFailed))
	stats.c.Throttled = int(g.Limits.Load())
	stats.mu.Unlock()
	if run != nil && owned {
		writeCoversSummary(repo.CoversDir(), stats.snapshot())
	}
	last := "Completado"
	switch {
	case atomic.LoadInt32(&localFull) == 1:
		last = "Sin espacio"
	case atomic.LoadInt32(&aborted) == 1:
		last = "Sin Internet"
	case ctx.Err() != nil:
		last = "Cancelado"
	}
	n := int(atomic.LoadInt32(&downloaded))
	report(ScrapeProgress{Done: int(atomic.LoadInt32(&done)), Total: total, Downloaded: n, Current: last,
		NotFound: int(atomic.LoadInt32(&notFound)), NetFailed: int(atomic.LoadInt32(&netFailed)),
		Skipped: int(atomic.LoadInt32(&haveBefore))})
	return n
}

// writeCoversSummary leaves the last result in <covers dir>/.scrape_last.json (best effort).
func writeCoversSummary(dir string, c *CoversProgress) {
	raw, err := json.MarshalIndent(c, "", " ")
	if err != nil || os.MkdirAll(dir, 0o755) != nil {
		return
	}
	p := filepath.Join(dir, ".scrape_last.json")
	tmp := p + ".tmp"
	if os.WriteFile(tmp, raw, 0o644) == nil && renameRetry(tmp, p) != nil {
		_ = os.Remove(tmp)
	}
}

// scraperNetworkUp does one HEAD request (3 s). Any HTTP answer, even 404, means the network works.
func scraperNetworkUp(ctx context.Context, client *http.Client, customBase string) bool {
	target := customBase
	if target == "" {
		target = "https://thumbnails.libretro.com/"
	}
	pctx, cancel := context.WithTimeout(ctx, scrapeProbeWait)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodHead, target, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", "AegisOS-Launcher/2.0")
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true
}

// scrapeMisses remembers (30 days) which covers the server did not have (guess mode only).
type scrapeMisses struct {
	mu   sync.Mutex
	path string
	m    map[string]int64
}

func loadScrapeMisses(path string) *scrapeMisses {
	s := &scrapeMisses{path: path, m: map[string]int64{}}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &s.m)
	}
	if s.m == nil {
		s.m = map[string]int64{}
	}
	return s
}

func (s *scrapeMisses) recent(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.m[key]
	return ok && time.Since(time.Unix(t, 0)) < scrapeMissTTL
}

func (s *scrapeMisses) add(key string) {
	s.mu.Lock()
	s.m[key] = time.Now().Unix()
	s.mu.Unlock()
}

func (s *scrapeMisses) save() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, t := range s.m {
		if time.Since(time.Unix(t, 0)) >= scrapeMissTTL {
			delete(s.m, k)
		}
	}
	raw, err := json.Marshal(s.m)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return
	}
	tmp := s.path + ".tmp"
	if os.WriteFile(tmp, raw, 0o644) != nil {
		_ = os.Remove(tmp)
		return
	}
	if renameRetry(tmp, s.path) != nil {
		_ = os.Remove(tmp)
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// downloadThumb tries each URL. See downloadThumbG.
func downloadThumb(ctx context.Context, client *http.Client, customBase, folder, kind, gameName, dst string) thumbResult {
	return downloadThumbG(ctx, client, nil, customBase, folder, kind, gameName, dst)
}

// downloadThumbG tries each URL. Connection errors, 5xx, 408 and 429 are retried (1 s, 3 s, or the server's
// Retry-After) and never count as "missing"; 404 and other 4xx do.
func downloadThumbG(ctx context.Context, client *http.Client, g *gate, customBase, folder, kind, gameName, dst string) thumbResult {
	sawAnswer, sawFail := false, false
	for _, u := range thumbCandidateURLs(customBase, folder, kind, gameName) {
		answered := false
		for attempt := 0; attempt < scrapeMaxAttempts; attempt++ {
			if attempt > 0 && !sleepCtx(ctx, scrapeRetryWaits[attempt-1]) {
				return thumbNetErr
			}
			if !g.acquire(ctx) {
				return thumbNetErr
			}
			res, retry, wait := fetchThumbOnce(ctx, client, u, dst)
			g.release()
			if res == thumbOK {
				g.good()
				return thumbOK
			}
			if wait > 0 {
				g.slow(wait)
			}
			if res == thumbLocalErr {
				return thumbLocalErr
			}
			answered = res == thumbMissing
			if !retry {
				break
			}
		}
		if answered {
			sawAnswer = true
		} else {
			sawFail = true // this mirror never answered: do not call the cover "missing" because the other said 404
		}
	}
	if sawAnswer && !sawFail {
		return thumbMissing
	}
	return thumbNetErr
}

func parseRetryAfter(h string) time.Duration {
	if n, err := strconv.Atoi(strings.TrimSpace(h)); err == nil && n >= 0 {
		return time.Duration(n) * time.Second
	}
	return 0
}

// fetchThumbOnce does one GET. retry is true for connection errors, 5xx, 408 and 429; wait is the pause the
// server asked for (429) or a default when it did not say.
func fetchThumbOnce(ctx context.Context, client *http.Client, u, dst string) (res thumbResult, retry bool, wait time.Duration) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return thumbMissing, false, 0
	}
	req.Header.Set("User-Agent", "AegisOS-Launcher/2.0")
	resp, err := client.Do(req)
	if err != nil {
		return thumbNetErr, true, 0
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		w := parseRetryAfter(resp.Header.Get("Retry-After"))
		if w == 0 {
			w = 5 * time.Second
		}
		return thumbNetErr, true, w
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusRequestTimeout:
		return thumbNetErr, true, 0
	case resp.StatusCode != http.StatusOK:
		return thumbMissing, false, 0
	}
	// Read at most 8 MB + 1 byte: a bigger file is dropped, never saved cut. Covers are small, so memory is fine.
	body, err := io.ReadAll(io.LimitReader(resp.Body, thumbMaxBytes+1))
	if err != nil {
		return thumbNetErr, true, 0
	}
	if resp.ContentLength > 0 && int64(len(body)) != resp.ContentLength {
		return thumbNetErr, true, 0 // cut in the middle
	}
	switch {
	case len(body) > thumbMaxBytes || len(body) < thumbMinBytes:
		return thumbMissing, false, 0
	case !bytes.HasPrefix(body, pngSig):
		// 200 with something that is not a PNG (Wi-Fi login page, proxy error): not saved, not "missing", not retried now
		return thumbNetErr, false, 0
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return thumbLocalErr, false, 0
	}
	tmp := dst + "." + strconv.FormatInt(time.Now().UnixNano(), 36) + ".part"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		_ = os.Remove(tmp)
		return thumbLocalErr, false, 0
	}
	if err := renameRetry(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return thumbLocalErr, false, 0
	}
	return thumbOK, false, 0
}
