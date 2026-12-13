package arcade

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// buildLib makes n fake ROMs spread over several systems (a third are real tiny zips in arcade/neogeo)
// and returns the repo, its extra root, and the tiny zip bytes.
func buildLib(tb testing.TB, n int) (*Repository, string) {
	tb.Helper()
	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	w, _ := zw.Create("game.p1")
	_, _ = w.Write([]byte("x"))
	_ = zw.Close()
	base := tb.TempDir()
	extra := filepath.Join(tb.TempDir(), "roms")
	repo := NewRepository(filepath.Join(base, "arcade"), filepath.Join(base, "cores"))
	_ = os.MkdirAll(repo.CoreDir, 0o755)
	for _, c := range []string{CoreFBNeo, CoreMame2003Plus} {
		_ = os.WriteFile(filepath.Join(repo.CoreDir, c), []byte("x"), 0o644)
	}
	type sysExt struct{ key, ext string }
	set := []sysExt{{"arcade", ".zip"}, {"neogeo", ".zip"}, {"snes", ".sfc"}, {"nes", ".nes"}, {"genesis", ".md"}, {"gba", ".gba"}}
	for i := 0; i < n; i++ {
		s := set[i%len(set)]
		root := repo.RomsDir()
		if i%3 == 0 {
			root = extra
		}
		d := filepath.Join(root, s.key)
		_ = os.MkdirAll(d, 0o755)
		data := []byte("rom")
		if s.ext == ".zip" {
			data = zb.Bytes()
		}
		if err := os.WriteFile(filepath.Join(d, fmt.Sprintf("Game %05d%s", i, s.ext)), data, 0o644); err != nil {
			tb.Fatal(err)
		}
	}
	_ = os.MkdirAll(repo.CoversDir(), 0o755)
	repo.ExtraRoots = func() []string { return []string{extra} }
	return repo, extra
}

func TestScanBenchmark9100(t *testing.T) {
	repo, _ := buildLib(t, 9100)
	t0 := time.Now()
	g := repo.ScanGames()
	first := time.Since(t0)
	t0 = time.Now()
	_ = repo.ScanGames()
	idle := time.Since(t0)
	t.Logf("games=%d first_scan=%v idle_scan=%v", len(g), first, idle)
	if len(g) != 9100 {
		t.Fatalf("got %d games", len(g))
	}
}

func TestScanOnlyOneAtATime(t *testing.T) {
	repo, _ := buildLib(t, 600)
	var scans int32
	repo.CoreOverrideFn = func(string, string) string { return "" }
	// count real scans through the hook the scanner calls once per scan
	scanHook = func() { atomic.AddInt32(&scans, 1) }
	defer func() { scanHook = nil }()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _ = repo.ScanGames() }()
	}
	wg.Wait()
	if scans != 1 {
		t.Fatalf("real scans = %d, want 1", scans)
	}
	_ = repo.ScanGames()
	if scans != 1 {
		t.Fatalf("idle call rescanned: %d", scans)
	}
	repo.InvalidateCache()
	_ = repo.ScanGames()
	if scans != 2 {
		t.Fatalf("after invalidate: %d", scans)
	}
}

func TestScanSeesNewFileAndRemovedRoot(t *testing.T) {
	repo, extra := buildLib(t, 60)
	n := len(repo.ScanGames())
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(repo.RomsDir(), "snes", "New.sfc"), []byte("r"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := len(repo.ScanGames()); got != n+1 {
		t.Fatalf("new file not seen: %d vs %d", got, n+1)
	}
	_ = os.RemoveAll(extra)
	if got := len(repo.ScanGames()); got >= n+1 {
		t.Fatalf("removed root still listed: %d", got)
	}
}
