package updatenet

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func makeTar(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for n, d := range files {
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(d)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write(d)
	}
	tw.Close()
	return b.Bytes()
}

func goodFiles(priv ed25519.PrivateKey, version string) map[string][]byte {
	man := []byte(`{"version":"` + version + `","files":[]}`)
	return map[string][]byte{
		"manifest.json":        man,
		"manifest.sig":         []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, man)) + "\n"),
		"boot/vmlinuz64":       bytes.Repeat([]byte("k"), 5000),
		"boot/aegis_initrd.gz": bytes.Repeat([]byte("i"), 5000),
	}
}

type fake struct {
	srv     *httptest.Server
	pkg     []byte
	tag     string
	status  int // API status (0 = 200)
	cutOnce int32
	hits    int32
	noRange bool
}

func newFake(t *testing.T, pkg []byte, tag string) *fake {
	f := &fake{pkg: pkg, tag: tag}
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/o/r/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		if f.status != 0 {
			w.WriteHeader(f.status)
			return
		}
		fmt.Fprintf(w, `{"tag_name":%q,"body":"notas","assets":[{"name":"aegis-update.tar","size":%d,"browser_download_url":"%s/dl/aegis-update.tar"},{"name":"manifest.sig","size":88,"browser_download_url":"x"}]}`, f.tag, len(f.pkg), f.srv.URL)
	})
	mux.HandleFunc("/dl/aegis-update.tar", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&f.hits, 1)
		start := 0
		if rg := r.Header.Get("Range"); rg != "" && !f.noRange {
			start, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rg, "bytes="), "-"))
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(f.pkg)-1, len(f.pkg)))
			w.Header().Set("Content-Length", strconv.Itoa(len(f.pkg)-start))
			w.WriteHeader(206)
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(len(f.pkg)))
		}
		data := f.pkg[start:]
		if atomic.AddInt32(&f.cutOnce, -1) >= 0 { // first attempt: send half and drop
			w.Write(data[:len(data)/2])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}
		w.Write(data)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func cfgFor(t *testing.T, f *fake, pub ed25519.PublicKey, cur string) Config {
	return Config{Owner: "o", Repo: "r", APIBase: f.srv.URL, Dir: t.TempDir(), Current: cur, PubKey: pub,
		AllowInsecure: true, RetryWait: time.Millisecond, Retries: 3,
		FreeBytes: func(string) (uint64, error) { return 1 << 30, nil }}
}

func keys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	p, k, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	return p, k
}

func codeIs(t *testing.T, err error, want string) {
	t.Helper()
	c, _ := CodeOf(err)
	if err == nil || c != want {
		t.Fatalf("quería %s, obtuve %v", want, err)
	}
}

func TestEmbeddedKey(t *testing.T) {
	if len(PublicKey()) != ed25519.PublicKeySize {
		t.Fatal("la clave embebida no es valida")
	}
}

func TestHappyPath(t *testing.T) {
	pub, priv := keys(t)
	f := newFake(t, makeTar(t, goodFiles(priv, "1.3.0")), "v1.3.0")
	cfg := cfgFor(t, f, pub, "1.2.0")
	rel, err := Check(context.Background(), cfg)
	if err != nil || !rel.Newer || rel.Latest != "1.3.0" || !rel.Signed || rel.Size != int64(len(f.pkg)) || rel.Notes != "notas" {
		t.Fatalf("check: %+v %v", rel, err)
	}
	dir, err := Download(context.Background(), cfg, rel)
	if err != nil {
		t.Fatal(err)
	}
	if dir != FinalDir(cfg.Dir, "1.3.0") || VerifyDir(dir, pub) != SigValid {
		t.Fatalf("dir %s", dir)
	}
	if _, err := os.Stat(filepath.Join(dir, "boot", "vmlinuz64")); err != nil {
		t.Fatal(err)
	}
	if ents, _ := os.ReadDir(filepath.Join(cfg.Dir, ".net")); len(ents) != 0 {
		t.Fatalf("quedó basura: %v", ents)
	}
}

func TestSameVersionAndOlder(t *testing.T) {
	pub, priv := keys(t)
	f := newFake(t, makeTar(t, goodFiles(priv, "1.2.0")), "v1.2.0")
	cfg := cfgFor(t, f, pub, "1.2.0")
	rel, err := Check(context.Background(), cfg)
	if err != nil || rel.Newer {
		t.Fatalf("%+v %v", rel, err)
	}
	_, err = Download(context.Background(), cfg, rel)
	codeIs(t, err, CodeUpToDate)
	if CompareVersions("1.10.0", "1.9") != 1 || CompareVersions("v1.2", "1.2.0") != 0 || CompareVersions("1.2.0", "1.3") != -1 {
		t.Fatal("compare")
	}
}

func TestPrivateAndErrors(t *testing.T) {
	pub, priv := keys(t)
	f := newFake(t, makeTar(t, goodFiles(priv, "1.3.0")), "v1.3.0")
	cfg := cfgFor(t, f, pub, "1.2.0")
	for _, st := range []int{404, 403} {
		f.status = st
		_, err := Check(context.Background(), cfg)
		codeIs(t, err, CodeSourcePrivate)
	}
	f.status = 500
	_, err := Check(context.Background(), cfg)
	codeIs(t, err, CodeBadResponse)
	f.status = 429
	_, err = Check(context.Background(), cfg)
	codeIs(t, err, CodeRateLimited)
	cfg.Owner = "../x"
	_, err = Check(context.Background(), cfg)
	codeIs(t, err, CodeBadSource)
}

func TestNoNetwork(t *testing.T) {
	pub, priv := keys(t)
	f := newFake(t, makeTar(t, goodFiles(priv, "1.3.0")), "v1.3.0")
	cfg := cfgFor(t, f, pub, "1.2.0")
	f.srv.Close()
	_, err := Check(context.Background(), cfg)
	codeIs(t, err, CodeNoNetwork)
}

func TestBadSignature(t *testing.T) {
	pub, priv := keys(t)
	files := goodFiles(priv, "1.3.0")
	files["manifest.json"] = []byte(`{"version":"9.9.9","files":[]}`) // changed after signing
	f := newFake(t, makeTar(t, files), "v1.3.0")
	cfg := cfgFor(t, f, pub, "1.2.0")
	rel, _ := Check(context.Background(), cfg)
	_, err := Download(context.Background(), cfg, rel)
	codeIs(t, err, CodeBadSignature)
	// signed by another key
	_, other := keys(t)
	f.pkg = makeTar(t, goodFiles(other, "1.3.0"))
	rel, _ = Check(context.Background(), cfg)
	_, err = Download(context.Background(), cfg, rel)
	codeIs(t, err, CodeBadSignature)
	// no signature at all
	files = goodFiles(priv, "1.3.0")
	delete(files, "manifest.sig")
	f.pkg = makeTar(t, files)
	rel, _ = Check(context.Background(), cfg)
	_, err = Download(context.Background(), cfg, rel)
	codeIs(t, err, CodeBadSignature)
	if _, e := os.Stat(FinalDir(cfg.Dir, "1.3.0")); e == nil {
		t.Fatal("quedó una carpeta lista con firma mala")
	}
}

func TestSignedPackageOlderThanInstalled(t *testing.T) {
	pub, priv := keys(t)
	f := newFake(t, makeTar(t, goodFiles(priv, "1.0.0")), "v1.3.0") // tag lies, manifest says 1.0.0
	cfg := cfgFor(t, f, pub, "1.2.0")
	rel, _ := Check(context.Background(), cfg)
	_, err := Download(context.Background(), cfg, rel)
	codeIs(t, err, CodeNotNewer)
}

func TestCutDownloadResumes(t *testing.T) {
	pub, priv := keys(t)
	f := newFake(t, makeTar(t, goodFiles(priv, "1.3.0")), "v1.3.0")
	f.cutOnce = 1
	cfg := cfgFor(t, f, pub, "1.2.0")
	rel, _ := Check(context.Background(), cfg)
	dir, err := Download(context.Background(), cfg, rel)
	if err != nil || VerifyDir(dir, pub) != SigValid {
		t.Fatalf("%v", err)
	}
	if f.hits < 2 {
		t.Fatalf("no reintentó: %d", f.hits)
	}
}

func TestCutWithoutRangeRestarts(t *testing.T) {
	pub, priv := keys(t)
	f := newFake(t, makeTar(t, goodFiles(priv, "1.3.0")), "v1.3.0")
	f.cutOnce, f.noRange = 1, true
	cfg := cfgFor(t, f, pub, "1.2.0")
	rel, _ := Check(context.Background(), cfg)
	if _, err := Download(context.Background(), cfg, rel); err != nil {
		t.Fatal(err)
	}
}

func TestAlwaysCutFails(t *testing.T) {
	pub, priv := keys(t)
	f := newFake(t, makeTar(t, goodFiles(priv, "1.3.0")), "v1.3.0")
	f.cutOnce = 100
	cfg := cfgFor(t, f, pub, "1.2.0")
	cfg.Retries = 2
	rel, _ := Check(context.Background(), cfg)
	_, err := Download(context.Background(), cfg, rel)
	if err == nil {
		t.Fatal("debía fallar")
	}
	if c, _ := CodeOf(err); c != CodeNoNetwork && c != CodeDownload {
		t.Fatalf("código %s", c)
	}
}

func TestNoSpaceAndTooBig(t *testing.T) {
	pub, priv := keys(t)
	f := newFake(t, makeTar(t, goodFiles(priv, "1.3.0")), "v1.3.0")
	cfg := cfgFor(t, f, pub, "1.2.0")
	cfg.FreeBytes = func(string) (uint64, error) { return 1000, nil }
	rel, _ := Check(context.Background(), cfg)
	_, err := Download(context.Background(), cfg, rel)
	codeIs(t, err, CodeNoSpace)
	cfg.FreeBytes = func(string) (uint64, error) { return 0, fmt.Errorf("x") }
	_, err = Download(context.Background(), cfg, rel)
	codeIs(t, err, CodeNoSpace)
	cfg = cfgFor(t, f, pub, "1.2.0")
	cfg.MaxBytes = 1000
	_, err = Download(context.Background(), cfg, rel)
	codeIs(t, err, CodeTooBig)
}

func TestDangerousPaths(t *testing.T) {
	pub, priv := keys(t)
	for _, bad := range []string{"../evil", "/etc/x", `a\b`, "boot/../../x"} {
		files := goodFiles(priv, "1.3.0")
		files[bad] = []byte("x")
		f := newFake(t, makeTar(t, files), "v1.3.0")
		cfg := cfgFor(t, f, pub, "1.2.0")
		rel, _ := Check(context.Background(), cfg)
		_, err := Download(context.Background(), cfg, rel)
		codeIs(t, err, CodeBadPackage)
	}
}

func TestNoPackageAsset(t *testing.T) {
	pub, _ := keys(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"tag_name": "v2", "assets": []any{}})
	}))
	defer srv.Close()
	_, err := Check(context.Background(), Config{Owner: "o", Repo: "r", APIBase: srv.URL, Current: "1", PubKey: pub})
	codeIs(t, err, CodeNoAsset)
}

func TestVerifyDirStates(t *testing.T) {
	pub, priv := keys(t)
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "manifest.json"), []byte(`{"version":"1"}`), 0o644)
	if VerifyDir(d, pub) != SigUnsigned {
		t.Fatal("unsigned")
	}
	os.WriteFile(filepath.Join(d, "manifest.sig"), []byte("basura"), 0o644)
	if VerifyDir(d, pub) != SigBad {
		t.Fatal("bad")
	}
	sig := ed25519.Sign(priv, []byte(`{"version":"1"}`))
	os.WriteFile(filepath.Join(d, "manifest.sig"), []byte(base64.StdEncoding.EncodeToString(sig)), 0o644)
	if VerifyDir(d, pub) != SigValid || VerifyDir(d, nil) != SigBad {
		t.Fatal("valid")
	}
}

// M-5: a stale .part of the full size that does not open is deleted and fetched again.
func TestCorruptPartIsRefetched(t *testing.T) {
	pub, priv := keys(t)
	pkg := makeTar(t, goodFiles(priv, "1.3.0"))
	f := newFake(t, pkg, "v1.3.0")
	cfg := cfgFor(t, f, pub, "1.2.0")
	rel, err := Check(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(cfg.Dir, ".net")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	part := filepath.Join(work, verDirRe.ReplaceAllString(rel.Asset, "_")+".part")
	if err := os.WriteFile(part, bytes.Repeat([]byte("x"), len(pkg)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Download(context.Background(), cfg, rel); err != nil {
		t.Fatalf("must recover: %v", err)
	}
	if _, err := os.Stat(part); err == nil {
		t.Fatal(".part must be gone")
	}
}

// The signature covers only manifest.json, so a file changed after signing must be refused at download.
func TestChangedFileRefused(t *testing.T) {
	pub, priv := keys(t)
	body := bytes.Repeat([]byte("i"), 5000)
	sum := sha256.Sum256(body)
	man := []byte(`{"version":"1.3.0","files":[{"path":"boot/aegis_initrd.gz","sha256":"` + hex.EncodeToString(sum[:]) + `","size":5000}]}`)
	files := map[string][]byte{
		"manifest.json":        man,
		"manifest.sig":         []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, man)) + "\n"),
		"boot/aegis_initrd.gz": body,
	}
	f := newFake(t, makeTar(t, files), "v1.3.0")
	cfg := cfgFor(t, f, pub, "1.2.0")
	rel, _ := Check(context.Background(), cfg)
	if _, err := Download(context.Background(), cfg, rel); err != nil {
		t.Fatalf("intact package: %v", err)
	}
	files["boot/aegis_initrd.gz"] = append([]byte("X"), body[1:]...)
	f.pkg = makeTar(t, files)
	_ = os.RemoveAll(FinalDir(cfg.Dir, "1.3.0"))
	rel, _ = Check(context.Background(), cfg)
	_, err := Download(context.Background(), cfg, rel)
	codeIs(t, err, CodeBadPackage)
	if _, e := os.Stat(FinalDir(cfg.Dir, "1.3.0")); e == nil {
		t.Fatal("a folder was left for a changed file")
	}
}

func makeZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for n, d := range files {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(d)
	}
	zw.Close()
	return b.Bytes()
}

func TestDefaultSlackIs512MiB(t *testing.T) {
	var c Config
	c.defaults()
	if c.Slack != 512<<20 {
		t.Fatalf("slack %d", c.Slack)
	}
}

// U-M3: a zip weighs little but opens big; the space is measured again after the download.
func TestZipRealSizeNeedsSpace(t *testing.T) {
	pub, priv := keys(t)
	files := goodFiles(priv, "1.3.0")
	files["boot/big.bin"] = make([]byte, 30<<20) // compresses to a few KB
	pkg := makeZip(t, files)
	if len(pkg) > 1<<20 {
		t.Fatalf("zip too big for the test: %d", len(pkg))
	}
	f := newFake(t, pkg, "v1.3.0")
	cfg := cfgFor(t, f, pub, "1.2.0")
	cfg.Slack = 1 << 20
	calls := 0
	cfg.FreeBytes = func(string) (uint64, error) { // enough for the package, not for what is inside
		calls++
		return 20 << 20, nil
	}
	rel, err := Check(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Download(context.Background(), cfg, rel)
	codeIs(t, err, CodeNoSpace)
	if calls != 2 {
		t.Fatalf("FreeBytes calls: %d (want 2: before and after the download)", calls)
	}
	if ents, _ := os.ReadDir(filepath.Join(cfg.Dir, ".net")); len(ents) != 0 {
		t.Fatalf("left over: %v", ents)
	}
	cfg.FreeBytes = func(string) (uint64, error) { return 100 << 20, nil }
	if _, err := Download(context.Background(), cfg, rel); err != nil {
		t.Fatalf("with space: %v", err)
	}
}

func TestRemoveDownloadedAndCleanWork(t *testing.T) {
	d := t.TempDir()
	for _, n := range []string{"net-1.0.0", "net-1.1.0", "other", ".net"} {
		_ = os.MkdirAll(filepath.Join(d, n, "boot"), 0o755)
	}
	_ = os.WriteFile(filepath.Join(d, "net-file"), []byte("x"), 0o644) // a file, not a package
	if n := RemoveDownloaded(d, filepath.Join(d, "net-1.1.0")); n != 1 {
		t.Fatalf("removed %d", n)
	}
	for n, want := range map[string]bool{"net-1.0.0": false, "net-1.1.0": true, "other": true, "net-file": true} {
		if _, err := os.Stat(filepath.Join(d, n)); (err == nil) != want {
			t.Errorf("%s present=%v want %v", n, err == nil, want)
		}
	}
	if n := RemoveDownloaded(d, ""); n != 1 {
		t.Fatalf("removed %d", n)
	}
	CleanWork(d)
	if _, err := os.Stat(filepath.Join(d, ".net")); err == nil {
		t.Fatal(".net still there")
	}
}
