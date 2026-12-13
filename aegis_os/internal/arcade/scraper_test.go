package arcade

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

func TestDownloadThumbResults(t *testing.T) {
	old := scrapeRetryWaits
	scrapeRetryWaits = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { scrapeRetryWaits = old }()
	dst := filepath.Join(t.TempDir(), "x.png")

	var hits int32
	status := http.StatusNotFound
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(status)
	}))
	ctx := context.Background()
	if r := downloadThumb(ctx, srv.Client(), srv.URL, "F", "Named_Boxarts", "g", dst); r != thumbMissing || hits != 1 {
		t.Fatalf("404: got %v hits %d", r, hits)
	}
	status = http.StatusInternalServerError
	hits = 0
	if r := downloadThumb(ctx, srv.Client(), srv.URL, "F", "Named_Boxarts", "g", dst); r != thumbNetErr || hits != 3 {
		t.Fatalf("500: got %v hits %d (want 3 tries)", r, hits)
	}
	if !scraperNetworkUp(ctx, srv.Client(), srv.URL) {
		t.Fatal("probe should accept any HTTP answer")
	}
	srv.Close()
	if r := downloadThumb(ctx, srv.Client(), srv.URL, "F", "Named_Boxarts", "g", dst); r != thumbNetErr {
		t.Fatalf("closed: got %v", r)
	}
	if scraperNetworkUp(ctx, srv.Client(), srv.URL) {
		t.Fatal("probe should fail on a closed server")
	}
}

func TestScrapeMissesRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), scrapeMissFile)
	m := loadScrapeMisses(p)
	m.add("c:nes/a")
	m.m["c:nes/old"] = time.Now().Add(-31 * 24 * time.Hour).Unix()
	m.save()
	m2 := loadScrapeMisses(p)
	if !m2.recent("c:nes/a") || m2.recent("c:nes/old") || m2.recent("c:nes/none") {
		t.Fatalf("unexpected misses: %v", m2.m)
	}
}

func pngBody(n int) []byte {
	return append(append([]byte{}, pngSig...), bytes.Repeat([]byte{9}, n-len(pngSig))...)
}

func TestFetchThumbOnceValidatesBody(t *testing.T) {
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) }))
	defer srv.Close()
	ctx := context.Background()
	dir := t.TempDir()
	cases := []struct {
		name string
		body []byte
		want thumbResult
	}{
		{"png", pngBody(1000), thumbOK},
		{"html 200", append([]byte("<html>"), bytes.Repeat([]byte("x"), 500)...), thumbNetErr},
		{"tiny png", pngBody(100), thumbMissing},
		{"empty", nil, thumbMissing},
		{"too big", pngBody(thumbMaxBytes + 1), thumbMissing},
		{"exactly 8 MB", pngBody(thumbMaxBytes), thumbOK},
	}
	for _, c := range cases {
		body = c.body
		dst := filepath.Join(dir, c.name+".png")
		res, _, _ := fetchThumbOnce(ctx, srv.Client(), srv.URL, dst)
		if res != c.want {
			t.Errorf("%s: got %v want %v", c.name, res, c.want)
		}
		if _, err := os.Stat(dst); (err == nil) != (c.want == thumbOK) {
			t.Errorf("%s: file present=%v", c.name, err == nil)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.part")); len(left) != 0 {
		t.Errorf("left .part files: %v", left)
	}
}

func TestFetchThumbOnceLocalError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(pngBody(500)) }))
	defer srv.Close()
	blocker := filepath.Join(t.TempDir(), "file")
	_ = os.WriteFile(blocker, []byte("x"), 0o644)
	// the parent of dst is a file: MkdirAll fails, like a read-only or full disk
	if res, _, _ := fetchThumbOnce(context.Background(), srv.Client(), srv.URL, filepath.Join(blocker, "sub", "a.png")); res != thumbLocalErr {
		t.Fatalf("got %v, want thumbLocalErr", res)
	}
	if r := downloadThumb(context.Background(), srv.Client(), srv.URL, "F", "Named_Boxarts", "g", filepath.Join(blocker, "a.png")); r != thumbLocalErr {
		t.Fatalf("downloadThumb: got %v", r)
	}
}

func TestValidPNGFile(t *testing.T) {
	d := t.TempDir()
	w := func(n string, b []byte) string { p := filepath.Join(d, n); _ = os.WriteFile(p, b, 0o644); return p }
	if !validPNGFile(w("ok.png", pngBody(300))) || validPNGFile(w("small.png", pngBody(100))) ||
		validPNGFile(w("html.png", bytes.Repeat([]byte("<"), 400))) || validPNGFile(filepath.Join(d, "none.png")) || validPNGFile(d) {
		t.Fatal("validPNGFile wrong")
	}
}

func TestScrapeReplacesBrokenCover(t *testing.T) {
	f := newFake("Game (USA)")
	srv := httptest.NewServer(f.handler("x"))
	defer srv.Close()
	repo := fakeRepo(t, "Game.md")
	bad := filepath.Join(repo.CoversDir(), "genesis", "Game.png")
	_ = os.MkdirAll(filepath.Dir(bad), 0o755)
	_ = os.WriteFile(bad, []byte("<html>oops</html>"), 0o644)
	RunScraperContext(context.Background(), repo, srv.URL, srv.Client(), nil)
	if !validPNGFile(bad) {
		t.Fatal("broken cover was not replaced")
	}
}

func TestCleanStaleParts(t *testing.T) {
	d := t.TempDir()
	old, fresh, keep := filepath.Join(d, "a", "x.png.1.part"), filepath.Join(d, "a", "y.png.2.part"), filepath.Join(d, "a", "z.png")
	_ = os.MkdirAll(filepath.Dir(old), 0o755)
	for _, p := range []string{old, fresh, keep} {
		_ = os.WriteFile(p, []byte("x"), 0o644)
	}
	past := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(old, past, past)
	_ = os.Chtimes(keep, past, past)
	cleanStaleParts(d)
	if fileExists(old) || !fileExists(fresh) || !fileExists(keep) {
		t.Fatal("cleanStaleParts removed the wrong files")
	}
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMirror404DoesNotBeatNetworkError(t *testing.T) {
	old := scrapeRetryWaits
	scrapeRetryWaits = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { scrapeRetryWaits = old }()
	for _, tc := range []struct {
		rawStatus int // 0: connection error
		want      thumbResult
	}{{404, thumbNetErr}, {0, thumbNetErr}} {
		c := &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
			if strings.Contains(r.URL.Host, "raw.githubusercontent.com") {
				if tc.rawStatus == 0 {
					return nil, errors.New("boom")
				}
				return &http.Response{StatusCode: tc.rawStatus, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
			}
			return nil, errors.New("mirror down") // thumbnails.libretro.com fails by network
		})}
		if r := downloadThumb(context.Background(), c, "", "Sega - Mega Drive - Genesis", "Named_Boxarts", "g", filepath.Join(t.TempDir(), "a.png")); r != tc.want {
			t.Errorf("raw=%d: got %v want %v", tc.rawStatus, r, tc.want)
		}
	}
	// both mirrors answer 404: really missing
	c404 := &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
	})}
	if r := downloadThumb(context.Background(), c404, "", "F", "Named_Boxarts", "g", filepath.Join(t.TempDir(), "a.png")); r != thumbMissing {
		t.Errorf("both 404: got %v", r)
	}
}

// failingServer serves the name list and HEAD, then answers every cover with status (or closes the connection).
func failingServer(names []string, status int, down *atomic.Bool) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/_index/") {
			_ = json.NewEncoder(w).Encode(folderNames{Complete: true, Box: names})
			return
		}
		if down != nil && r.Method == http.MethodGet {
			down.Store(true) // the first cover request cuts the network
		}
		if down != nil && down.Load() {
			if hj, ok := w.(http.Hijacker); ok {
				c, _, _ := hj.Hijack()
				c.Close()
				return
			}
		}
		if r.Method == http.MethodHead || r.URL.Path == "/" {
			return
		}
		w.WriteHeader(status)
	}))
}

func manyGames(n int) (names, roms []string) {
	for i := 0; i < n; i++ {
		names = append(names, fmt.Sprintf("G%03d (USA)", i))
		roms = append(roms, fmt.Sprintf("G%03d.md", i))
	}
	return
}

func TestScrapeServerErrorsWithNetworkUpDoNotAbort(t *testing.T) {
	old := scrapeRetryWaits
	scrapeRetryWaits = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { scrapeRetryWaits = old }()
	names, roms := manyGames(40) // more than scrapeMaxNetErrs
	srv := failingServer(names, 500, nil)
	defer srv.Close()
	repo := fakeRepo(t, roms...)
	SetScrapeWorkers(4)
	defer SetScrapeWorkers(0)
	var last ScrapeProgress
	RunScraperContext(context.Background(), repo, srv.URL, srv.Client(), func(p ScrapeProgress) { last = p })
	if last.Current != "Completado" || last.NetFailed != 40 {
		t.Fatalf("last=%+v (the network answers, so the run must go on)", last)
	}
}

func TestScrapeAbortsWhenNetworkReallyDown(t *testing.T) {
	old, oldB := scrapeRetryWaits, scrapeProbeBackoff
	scrapeRetryWaits, scrapeProbeBackoff = []time.Duration{time.Millisecond, time.Millisecond}, time.Millisecond
	defer func() { scrapeRetryWaits, scrapeProbeBackoff = old, oldB }()
	names, roms := manyGames(80)
	var down atomic.Bool
	srv := failingServer(names, 500, &down)
	defer srv.Close()
	repo := fakeRepo(t, roms...)
	SetScrapeWorkers(4)
	defer SetScrapeWorkers(0)
	var last ScrapeProgress
	RunScraperContext(context.Background(), repo, srv.URL, srv.Client(), func(p ScrapeProgress) { last = p })
	if last.Current != "Sin Internet" || last.NetFailed == 0 {
		t.Fatalf("last=%+v", last)
	}
}

func TestScrapeDiskFullStopsWithoutCountingMissing(t *testing.T) {
	f := newFake("A (USA)", "B (USA)", "C (USA)")
	srv := httptest.NewServer(f.handler("x"))
	defer srv.Close()
	repo := fakeRepo(t, "A.md", "B.md", "C.md")
	// the genesis cover folder cannot be created: a file sits where the folder should be
	_ = os.MkdirAll(repo.CoversDir(), 0o755)
	_ = os.WriteFile(filepath.Join(repo.CoversDir(), "genesis"), []byte("x"), 0o644)
	SetScrapeWorkers(2)
	defer SetScrapeWorkers(0)
	var last ScrapeProgress
	RunScraperContext(context.Background(), repo, srv.URL, srv.Client(), func(p ScrapeProgress) { last = p })
	sum := LastCoversSummary()
	if last.Current != "Sin espacio" || sum == nil || sum.NotFound != 0 || len(sum.Warnings) == 0 {
		t.Fatalf("last=%+v sum=%+v", last, sum)
	}
}

// C-B4: ROMs that point to the same missing cover ask the server once.
func TestFlightsFailureIsSharedInRun(t *testing.T) {
	fl := newFlights()
	var calls int32
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, _ := fl.get(context.Background(), "k", "dst", func() thumbResult {
				atomic.AddInt32(&calls, 1)
				time.Sleep(30 * time.Millisecond)
				return thumbMissing
			})
			if res != thumbMissing {
				t.Errorf("got %v", res)
			}
		}()
	}
	wg.Wait()
	if calls != 1 {
		t.Fatalf("download tried %d times", calls)
	}
}
