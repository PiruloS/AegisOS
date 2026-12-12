package arcade

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var libretroSystemFolders = map[string]string{
	"arcade":    "FBNeo - Arcade Games",
	"neogeo":    "SNK - Neo Geo",
	"nes":       "Nintendo - Nintendo Entertainment System",
	"snes":      "Nintendo - Super Nintendo Entertainment System",
	"gb":        "Nintendo - Game Boy",
	"gbc":       "Nintendo - Game Boy Color",
	"gba":       "Nintendo - Game Boy Advance",
	"genesis":   "Sega - Mega Drive - Genesis",
	"sms":       "Sega - Master System - Mark III",
	"gg":        "Sega - Game Gear",
	"pce":       "NEC - PC Engine - TurboGrafx 16",
	"ps1":       "Sony - PlayStation",
	"atari2600": "Atari - 2600",
}

// ScrapeProgress reports live cover scraping status.
type ScrapeProgress struct {
	Done       int    `json:"scrapeDone"`
	Total      int    `json:"scrapeTotal"`
	Downloaded int    `json:"scrapeDownloaded"`
	Current    string `json:"scrapeCurrent"`
}

// BuildScraperCandidates builds prioritized Libretro thumbnail names for a ROM.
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
		">", "_", "?", "_", "\\", "_", "|", "_", `"`, "_",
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

// Scraper limits (CUELLOS_DE_BOTELLA A5).
const (
	scrapeWorkers     = 4
	scrapeMaxNetErrs  = 5
	scrapeMissTTL     = 30 * 24 * time.Hour
	scrapeProbeWait   = 3 * time.Second
	scrapeMissFile    = ".scrape_miss.json"
	scrapeMaxAttempts = 3
)

// scrapeRetryWaits are the pauses before the 2nd and 3rd try of a request (5xx or connection error only).
var scrapeRetryWaits = []time.Duration{1 * time.Second, 3 * time.Second}

type thumbResult int

const (
	thumbOK thumbResult = iota
	thumbMissing
	thumbNetErr
)

// RunScraper downloads missing boxarts and snaps from baseURL (or default GitHub/Libretro mirrors).
func RunScraper(repo *Repository, baseURL string, client *http.Client, onProgress func(ScrapeProgress)) int {
	return RunScraperContext(context.Background(), repo, baseURL, client, onProgress)
}

// RunScraperContext is RunScraper that stops when ctx is cancelled. It also stops by itself when the network
// is down (probe fails) or after 5 network errors in a row. Covers not found are remembered for 30 days in
// <covers dir>/.scrape_miss.json.
func RunScraperContext(ctx context.Context, repo *Repository, baseURL string, client *http.Client, onProgress func(ScrapeProgress)) int {
	customBase := strings.TrimRight(baseURL, "/")
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	games := repo.ScanGames()
	total := len(games)
	var progMu sync.Mutex
	report := func(p ScrapeProgress) {
		if onProgress != nil {
			progMu.Lock()
			onProgress(p)
			progMu.Unlock()
		}
	}

	if !scraperNetworkUp(ctx, client, customBase) {
		report(ScrapeProgress{Done: total, Total: total, Current: "Sin Internet"})
		return 0
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	misses := loadScrapeMisses(filepath.Join(repo.CoversDir(), scrapeMissFile))
	var downloaded, done, netErrRun int32
	var aborted int32

	note := func(r thumbResult) {
		if r == thumbNetErr {
			if int(atomic.AddInt32(&netErrRun, 1)) >= scrapeMaxNetErrs {
				atomic.StoreInt32(&aborted, 1)
				cancel()
			}
		} else {
			atomic.StoreInt32(&netErrRun, 0)
		}
	}
	// fetchAny tries each candidate name; true when one downloaded. found=false and no net error means "not there".
	fetchAny := func(folder, kind string, cands []string, dst string) (matched string, sawNetErr bool) {
		for _, cand := range cands {
			if ctx.Err() != nil {
				return "", true
			}
			r := downloadThumb(ctx, client, customBase, folder, kind, cand, dst)
			note(r)
			switch r {
			case thumbOK:
				return cand, false
			case thumbNetErr:
				sawNetErr = true
			}
		}
		return "", sawNetErr
	}

	process := func(g GameEntry) {
		folder, ok := libretroSystemFolders[g.SystemKey]
		if !ok {
			return
		}
		stem := stemOf(g.FileName)
		coverDst := filepath.Join(repo.CoversDir(), g.SystemKey, stem+".png")
		snapDst := filepath.Join(repo.BackdropsDir(), g.SystemKey, stem+".png")
		coverKey := "c:" + g.SystemKey + "/" + stem
		snapKey := "s:" + g.SystemKey + "/" + stem
		needCover := !fileExists(coverDst) && !misses.recent(coverKey)
		needSnap := !fileExists(snapDst) && !misses.recent(snapKey)
		if !needCover && !needSnap {
			return
		}
		cands := BuildScraperCandidates(g.Title, stem)
		matched := ""
		if needCover {
			m, netErr := fetchAny(folder, "Named_Boxarts", cands, coverDst)
			if m != "" {
				matched = m
				atomic.AddInt32(&downloaded, 1)
			} else if !netErr {
				misses.add(coverKey)
			}
		}
		if needSnap && ctx.Err() == nil {
			list := cands
			if matched != "" {
				list = []string{matched}
			}
			if m, netErr := fetchAny(folder, "Named_Snaps", list, snapDst); m == "" && !netErr {
				misses.add(snapKey)
			}
		}
	}

	jobs := make(chan GameEntry)
	var wg sync.WaitGroup
	for w := 0; w < scrapeWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for g := range jobs {
				process(g)
				report(ScrapeProgress{Done: int(atomic.AddInt32(&done, 1)), Total: total,
					Downloaded: int(atomic.LoadInt32(&downloaded)), Current: g.Title})
			}
		}()
	}
feed:
	for _, g := range games {
		select {
		case jobs <- g:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()

	misses.save()
	repo.InvalidateCache()
	last := "Completado"
	switch {
	case atomic.LoadInt32(&aborted) == 1:
		last = "Sin Internet"
	case ctx.Err() != nil:
		last = "Cancelado"
	}
	n := int(atomic.LoadInt32(&downloaded))
	report(ScrapeProgress{Done: int(atomic.LoadInt32(&done)), Total: total, Downloaded: n, Current: last})
	return n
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

// scrapeMisses remembers (30 days) which covers the server did not have.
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

// downloadThumb tries each URL. Connection errors and 5xx are retried (1 s, 3 s); 4xx counts as "missing".
func downloadThumb(ctx context.Context, client *http.Client, customBase, folder, kind, gameName, dst string) thumbResult {
	sawAnswer := false
	for _, u := range thumbCandidateURLs(customBase, folder, kind, gameName) {
		for attempt := 0; attempt < scrapeMaxAttempts; attempt++ {
			if attempt > 0 && !sleepCtx(ctx, scrapeRetryWaits[attempt-1]) {
				return thumbNetErr
			}
			res, retry := fetchThumbOnce(ctx, client, u, dst)
			if res == thumbOK {
				return thumbOK
			}
			if res == thumbMissing {
				sawAnswer = true
			}
			if !retry {
				break
			}
		}
	}
	if sawAnswer {
		return thumbMissing
	}
	return thumbNetErr
}

// fetchThumbOnce does one GET. retry is true for connection errors and 5xx.
func fetchThumbOnce(ctx context.Context, client *http.Client, u, dst string) (res thumbResult, retry bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return thumbMissing, false
	}
	req.Header.Set("User-Agent", "AegisOS-Launcher/2.0")
	resp, err := client.Do(req)
	if err != nil {
		return thumbNetErr, true
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return thumbNetErr, true
	}
	if resp.StatusCode != http.StatusOK {
		return thumbMissing, false
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return thumbMissing, false
	}
	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return thumbMissing, false
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, 8<<20))
	cerr := f.Close()
	if err != nil {
		_ = os.Remove(tmp)
		return thumbNetErr, true
	}
	if cerr != nil || n < 256 {
		_ = os.Remove(tmp)
		return thumbMissing, false
	}
	if err := renameRetry(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return thumbMissing, false
	}
	return thumbOK, false
}
