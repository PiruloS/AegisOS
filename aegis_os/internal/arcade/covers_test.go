package arcade

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTitleKey(t *testing.T) {
	same := [][2]string{
		{"Street Fighter II: The World Warrior", "Street Fighter II_ The World Warrior (USA)"},
		{"Legend of Zelda, The (USA)", "The Legend of Zelda [!]"},
		{"Sonic & Knuckles", "Sonic and Knuckles (World)"},
		{"Pokémon Rojo", "Pokemon Rojo"},
		{"Kirby's Adventure", "Kirbys Adventure (USA)"},
		{"Final Fantasy III", "Final Fantasy 3"},
	}
	for _, p := range same {
		if titleKey(p[0]) != titleKey(p[1]) {
			t.Errorf("%q (%q) != %q (%q)", p[0], titleKey(p[0]), p[1], titleKey(p[1]))
		}
	}
	if titleKey("Super Mario Bros.") == titleKey("Super Mario Bros. 3") {
		t.Error("sequels must differ")
	}
}

func TestCoverIndexMatch(t *testing.T) {
	ix := newCoverIndex([]string{
		"Sonic The Hedgehog (USA, Europe)", "Sonic The Hedgehog (Japan)", "Sonic The Hedgehog (Beta)",
		"Street Racer - Speedway II (USA)", "Super Bomberman (Japan)", "Super Bomberman 2 (USA)",
		"Street Fighter II_ The World Warrior (World 910522)", "Final Fantasy VII (Europe) (Disc 1)",
	})
	cases := []struct{ stem, want string }{
		{"Sonic The Hedgehog (USA, Europe)", "Sonic The Hedgehog (USA, Europe)"}, // exact
		{"sonic the hedgehog [!]", "Sonic The Hedgehog (USA, Europe)"},           // no region: USA first, no Beta
		{"Sonic The Hedgehog (Japan)", "Sonic The Hedgehog (Japan)"},             // region kept
		{"Street Racer", "Street Racer - Speedway II (USA)"},                     // subtitle
		{"Super Bomberman", "Super Bomberman (Japan)"},                           // not the sequel
		{"Final Fantasy 7", "Final Fantasy VII (Europe) (Disc 1)"},               // number style
		{"Totally Unknown Game", ""},
	}
	for _, c := range cases {
		if got, _ := ix.match(c.stem, nil); got != c.want {
			t.Errorf("%q -> %q, want %q", c.stem, got, c.want)
		}
	}
	// arcade: MAME short name -> full title -> thumbnail name
	if titles := arcadeTitles("sf2"); len(titles) == 0 {
		t.Fatal("embedded arcade names missing")
	}
	if got, how := ix.match("sf2", arcadeTitles("sf2")); !strings.HasPrefix(got, "Street Fighter II") {
		t.Errorf("sf2 -> %q (%s)", got, how)
	}
}

type fakeThumbs struct {
	mu        sync.Mutex
	hits      map[string]int
	inflight  atomic.Int32
	maxFlight atomic.Int32
	limited   atomic.Int32 // answer 429 this many times first
	cut       map[string]bool
	slow      time.Duration
	names     []string
	snaps     []string
	titles    []string
}

var fakePNG = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{7}, 400)...)

func (f *fakeThumbs) handler(folder string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case strings.HasPrefix(p, "/_index/"):
			_ = json.NewEncoder(w).Encode(folderNames{Complete: true, V: 2, Box: f.names, Snap: f.snaps, Title: f.titles})
			return
		case r.Method == http.MethodHead || p == "/":
			return
		}
		n := f.inflight.Add(1)
		defer f.inflight.Add(-1)
		for {
			m := f.maxFlight.Load()
			if n <= m || f.maxFlight.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(f.slow)
		name := strings.TrimSuffix(p[strings.LastIndex(p, "/")+1:], ".png")
		f.mu.Lock()
		f.hits[name]++
		f.mu.Unlock()
		if f.limited.Add(-1) >= 0 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if f.cut[name] {
			if hj, ok := w.(http.Hijacker); ok {
				c, _, _ := hj.Hijack()
				c.Close()
				return
			}
		}
		_, _ = w.Write(fakePNG)
	})
}

func newFake(names ...string) *fakeThumbs {
	return &fakeThumbs{hits: map[string]int{}, cut: map[string]bool{}, names: names}
}

func fakeRepo(t *testing.T, roms ...string) *Repository {
	t.Helper()
	repo := NewRepository(t.TempDir(), "")
	for _, r := range roms {
		p := filepath.Join(repo.RomsDir(), "genesis", r)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return repo
}

func summaryRow(c *CoversProgress, sys string) CoversSystemStat {
	for _, s := range c.Systems {
		if s.System == sys {
			return s
		}
	}
	return CoversSystemStat{}
}

func TestScrapeParallelFakeServer(t *testing.T) {
	old := scrapeRetryWaits
	scrapeRetryWaits = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { scrapeRetryWaits = old }()
	SetScrapeWorkers(8)
	defer SetScrapeWorkers(0)

	var names, roms []string
	for i := 0; i < 30; i++ {
		names = append(names, fmt.Sprintf("Game %02d (USA)", i))
		roms = append(roms, fmt.Sprintf("game %02d.md", i)) // lower case, no region
	}
	roms = append(roms, "Game 00 [!].md", "Game 00 (Rev A).md") // same cover as game 00: one download
	for i := 0; i < 10; i++ {
		roms = append(roms, fmt.Sprintf("Missing Title %d.md", i)) // not on the server
	}
	f := newFake(names...)
	f.slow = 30 * time.Millisecond
	f.limited.Store(3) // first three requests: 429
	srv := httptest.NewServer(f.handler("Sega - Mega Drive - Genesis"))
	defer srv.Close()
	repo := fakeRepo(t, roms...)

	var last ScrapeProgress
	var calls int
	start := time.Now()
	dl := RunScraperContext(context.Background(), repo, srv.URL, srv.Client(), func(p ScrapeProgress) { last = p; calls++ })
	if dl != 32 || last.Done != 42 || last.Total != 42 || last.NotFound != 10 || last.NetFailed != 0 {
		t.Fatalf("dl=%d last=%+v", dl, last)
	}
	if f.maxFlight.Load() < 2 || f.maxFlight.Load() > 8 {
		t.Fatalf("requests at once: %d (want 2..8)", f.maxFlight.Load())
	}
	f.mu.Lock()
	for name, n := range f.hits {
		if n > 1 && !(strings.HasPrefix(name, "Game ") && n <= 4) { // a 429 may repeat a request, nothing else
			t.Errorf("%s asked %d times", name, n)
		}
	}
	f.mu.Unlock()
	for _, rom := range []string{"game 05.md", "Game 00 [!].md", "Game 00 (Rev A).md"} {
		if !fileExists(filepath.Join(repo.CoversDir(), "genesis", stemOf(rom)+".png")) {
			t.Errorf("no cover for %s", rom)
		}
	}
	sum := LastCoversSummary()
	if sum == nil || sum.Found != 32 || sum.NotFound != 10 || sum.NetFailed != 0 || sum.Throttled == 0 {
		t.Fatalf("summary %+v", sum)
	}
	if row := summaryRow(sum, "genesis"); row.Total != 42 || row.Have != 32 || row.NotFound != 10 {
		t.Fatalf("row %+v", row)
	}
	if p := ImportProgressNow(); p.Kind != "caratulas" || p.Active || p.Phase != "listo" || p.FilesDone != 42 || p.Covers == nil {
		t.Fatalf("import_progress %+v", p)
	}
	t.Logf("%d ROMs, %s, %d progress calls, max parallel %d", 42, time.Since(start), calls, f.maxFlight.Load())

	// second run: everything is there, no new request
	f.mu.Lock()
	f.hits = map[string]int{}
	f.mu.Unlock()
	RunScraperContext(context.Background(), repo, srv.URL, srv.Client(), nil)
	f.mu.Lock()
	n := len(f.hits)
	f.mu.Unlock()
	if n != 0 {
		t.Fatalf("second run made requests: %v", f.hits)
	}
}

func TestScrapeNetworkFailureIsNotMissing(t *testing.T) {
	old := scrapeRetryWaits
	scrapeRetryWaits = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { scrapeRetryWaits = old }()
	f := newFake("Good One (USA)", "Cut Me (USA)")
	f.cut["Cut Me (USA)"] = true
	srv := httptest.NewServer(f.handler("x"))
	defer srv.Close()
	repo := fakeRepo(t, "Good One.md", "Cut Me.md", "Nothing Here.md")
	RunScraperContext(context.Background(), repo, srv.URL, srv.Client(), nil)
	sum := LastCoversSummary()
	if sum == nil || sum.Found != 1 || sum.NetFailed != 1 || sum.NotFound != 1 {
		t.Fatalf("summary %+v", sum)
	}
	// the failed one is not remembered as "missing": a later run asks again
	if m := loadScrapeMisses(filepath.Join(repo.CoversDir(), scrapeMissFile)); len(m.m) != 0 {
		t.Fatalf("misses saved: %v", m.m)
	}
	f.cut["Cut Me (USA)"] = false
	RunScraperContext(context.Background(), repo, srv.URL, srv.Client(), nil)
	if s := LastCoversSummary(); s.Found != 1 || s.NetFailed != 0 {
		t.Fatalf("retry summary %+v", s)
	}
}

func TestScrapeCancel(t *testing.T) {
	var names, roms []string
	for i := 0; i < 200; i++ {
		names = append(names, fmt.Sprintf("G%03d (USA)", i))
		roms = append(roms, fmt.Sprintf("G%03d.md", i))
	}
	f := newFake(names...)
	f.slow = 40 * time.Millisecond
	srv := httptest.NewServer(f.handler("x"))
	defer srv.Close()
	repo := fakeRepo(t, roms...)
	SetScrapeWorkers(4)
	defer SetScrapeWorkers(0)
	go func() {
		for i := 0; i < 100; i++ {
			time.Sleep(20 * time.Millisecond)
			if p := ImportProgressNow(); p.Active && p.Kind == "caratulas" && p.FilesDone >= 4 {
				CancelImport()
				return
			}
		}
	}()
	var last ScrapeProgress
	start := time.Now()
	RunScraperContext(context.Background(), repo, srv.URL, srv.Client(), func(p ScrapeProgress) { last = p })
	if last.Current != "Cancelado" || last.Done >= 200 || time.Since(start) > 5*time.Second {
		t.Fatalf("last=%+v after %s", last, time.Since(start))
	}
	if p := ImportProgressNow(); !p.Canceled || p.Active {
		t.Fatalf("progress %+v", p)
	}
}

func TestGateSlowsDownAndRecovers(t *testing.T) {
	g := newGate(8)
	g.slow(10 * time.Millisecond)
	if g.held != 4 {
		t.Fatalf("held %d, want 4", g.held)
	}
	for i := 0; i < 10; i++ {
		g.slow(time.Millisecond)
	}
	if 8-g.held < scrapeMinParallel {
		t.Fatalf("below minimum: held %d", g.held)
	}
	for i := 0; i < 1000; i++ {
		g.good()
	}
	if g.held != 0 {
		t.Fatalf("not recovered: held %d", g.held)
	}
}
