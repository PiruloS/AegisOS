package arcade

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
