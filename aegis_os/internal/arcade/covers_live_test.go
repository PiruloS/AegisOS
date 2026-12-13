package arcade

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestCoversLive runs the real search against the real servers on a sample of the reference image's ROMs and
// compares each downloaded cover with the box the image carries. Skipped unless AEGIS_LIVE_TSV, AEGIS_LIVE_TRUTH
// (folder with <system>/media/box/<name>.png) and AEGIS_EVAL_IDX (lists of names) are set. AEGIS_LIVE_STEP is
// "take one ROM of every N" (default 12). AEGIS_LIVE_OUT receives the table.
func TestCoversLive(t *testing.T) {
	tsv, truth, idxDir := os.Getenv("AEGIS_LIVE_TSV"), os.Getenv("AEGIS_LIVE_TRUTH"), os.Getenv("AEGIS_EVAL_IDX")
	if tsv == "" || truth == "" || idxDir == "" {
		t.Skip("live inputs not set")
	}
	step, _ := strconv.Atoi(os.Getenv("AEGIS_LIVE_STEP"))
	if step <= 0 {
		step = 12
	}
	raw, err := os.ReadFile(tsv)
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	if d := os.Getenv("AEGIS_LIVE_DIR"); d != "" {
		base = d
	}
	repo := NewRepository(base, "")
	// seed the lists of names (as if they had been read from the server) so no GitHub API call is needed
	for _, folders := range libretroSources {
		for _, f := range folders {
			src := filepath.Join(idxDir, f+".json")
			if b, err := os.ReadFile(src); err == nil {
				dst := filepath.Join(repo.CoversDir(), ".thumb_index", safeFolderFile(f))
				_ = os.MkdirAll(filepath.Dir(dst), 0o755)
				_ = os.WriteFile(dst, b, 0o644)
			}
		}
	}
	type ref struct{ dir, stem string }
	refs := map[string][]ref{} // system key -> sampled ROMs
	n := 0
	for _, ln := range strings.Split(string(raw), "\n") {
		f := strings.Split(strings.TrimSpace(ln), "\t")
		if len(f) < 3 {
			continue
		}
		key, ok := evalDirKey[f[0]]
		if !ok {
			continue
		}
		n++
		if n%step != 0 {
			continue
		}
		p := filepath.Join(repo.RomsDir(), key, f[1])
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte("x"), 0o644)
		refs[key] = append(refs[key], ref{f[0], stemOf(f[1])})
	}
	start := time.Now()
	var last ScrapeProgress
	dl := RunScraperContext(context.Background(), repo, "", nil, func(p ScrapeProgress) { last = p })
	t.Logf("downloaded %d in %s, last=%+v", dl, time.Since(start), last)
	sum := LastCoversSummary()
	var sb strings.Builder
	sb.WriteString("| sistema | ROMs muestra | bajadas | misma caratula que la imagen | distintas | no existe en el servidor | falló la red |\n|---|---|---|---|---|---|---|\n")
	var keys []string
	for k := range refs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var tot [5]int
	for _, k := range keys {
		got, same, diff := 0, 0, 0
		for _, r := range refs[k] {
			a, err := os.ReadFile(filepath.Join(repo.CoversDir(), k, r.stem+".png"))
			if err != nil {
				continue
			}
			got++
			b, err := os.ReadFile(filepath.Join(truth, r.dir, "media", "box", r.stem+".png"))
			if err == nil && sameCover(a, b) {
				same++
			} else {
				diff++
			}
		}
		nf, ne := 0, 0
		if sum != nil {
			for _, s := range sum.Systems {
				if s.System == k {
					nf, ne = s.NotFound, s.NetFailed
				}
			}
		}
		fmt.Fprintf(&sb, "| %s | %d | %d | %d | %d | %d | %d |\n", k, len(refs[k]), got, same, diff, nf, ne)
		tot[0] += len(refs[k])
		tot[1] += got
		tot[2] += same
		tot[3] += diff
		tot[4] += nf
	}
	fmt.Fprintf(&sb, "| **TOTAL** | %d | %d | %d | %d | %d | %d |\n", tot[0], tot[1], tot[2], tot[3], tot[4], 0)
	if sum != nil {
		fmt.Fprintf(&sb, "\nresumen: bajadas=%d no_existe=%d fallo_red=%d limitado_por_servidor=%d listas=%s workers=%d tiempo=%s\n",
			sum.Found, sum.NotFound, sum.NetFailed, sum.Throttled, sum.Source, sum.Workers, time.Since(start).Round(time.Second))
	}
	if out := os.Getenv("AEGIS_LIVE_OUT"); out != "" {
		_ = os.WriteFile(out, []byte(sb.String()), 0o644)
	} else {
		t.Log("\n" + sb.String())
	}
}

// sameCover: the image carries the same art resized (213x300 against 480x680), so compare the proportions.
func sameCover(a, b []byte) bool {
	ca, _, e1 := image.DecodeConfig(bytes.NewReader(a))
	cb, _, e2 := image.DecodeConfig(bytes.NewReader(b))
	if e1 != nil || e2 != nil || ca.Height == 0 || cb.Height == 0 {
		return false
	}
	ra, rb := float64(ca.Width)/float64(ca.Height), float64(cb.Width)/float64(cb.Height)
	return math.Abs(ra-rb)/rb < 0.06
}
