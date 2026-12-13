// Package updatenet looks for a newer AegisOS on GitHub Releases, downloads the package to the data
// partition, checks its ed25519 signature and leaves a folder that internal/update can Apply.
// No token is ever used: only public repositories answer (a private one gives "source_private").
package updatenet

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Stable error codes (the TV translates them).
const (
	CodeNoNetwork     = "no_network"
	CodeSourcePrivate = "source_private" // 404 or 403: the repo is private, does not exist or has no release
	CodeRateLimited   = "rate_limited"
	CodeBadSource     = "bad_source"
	CodeBadResponse   = "bad_response"
	CodeNoAsset       = "no_asset"
	CodeUpToDate      = "up_to_date"
	CodeNotNewer      = "not_newer"
	CodeTooBig        = "too_big"
	CodeNoSpace       = "no_space"
	CodeDownload      = "download_failed"
	CodeBadPackage    = "bad_package"
	CodeBadSignature  = "bad_signature"
	CodeCanceled      = "canceled"
)

// Error carries a stable code and a short text in simple Spanish.
type Error struct{ Code, Detail string }

func (e *Error) Error() string { return e.Code + ": " + e.Detail }

func fail(code, f string, a ...any) error { return &Error{code, fmt.Sprintf(f, a...)} }

// CodeOf returns the code of err ("download_failed" for a foreign error).
func CodeOf(err error) (string, string) {
	var e *Error
	if errors.As(err, &e) {
		return e.Code, e.Detail
	}
	return CodeDownload, err.Error()
}

// Config says where to look and where to write. Zero values take safe defaults.
type Config struct {
	Owner, Repo string
	APIBase     string // default https://api.github.com
	Dir         string // folder AEGIS_UPDATE on the data partition
	Current     string // installed version
	PubKey      ed25519.PublicKey
	MaxBytes    int64 // biggest accepted package (default 1 GiB)
	// Slack is the free space that must be left over after the download and unpacking (default 512 MiB): the data\n	// partition also holds the ROMs, covers and settings, and they must still be written afterwards.
	Slack         int64
	FreeBytes     func(dir string) (uint64, error)
	Client        *http.Client // tests; default has no total timeout, only header and idle timeouts
	AllowInsecure bool         // tests: allow http:// download links
	Retries       int          // download retries (default 4)
	RetryWait     time.Duration
	IdleTimeout   time.Duration // no byte for this long ends an attempt (default 30 s)
	Progress      func(Progress)
}

// Progress: Step is download | extract | verify.
type Progress struct {
	Step        string `json:"step"`
	Done, Total int64
}

func (c *Config) defaults() {
	if c.APIBase == "" {
		c.APIBase = "https://api.github.com"
	}
	if c.MaxBytes <= 0 {
		c.MaxBytes = 1 << 30
	}
	if c.Slack <= 0 {
		c.Slack = 512 << 20
	}
	if c.Retries <= 0 {
		c.Retries = 4
	}
	if c.RetryWait <= 0 {
		c.RetryWait = 3 * time.Second
	}
	if c.IdleTimeout <= 0 {
		c.IdleTimeout = 30 * time.Second
	}
	if c.PubKey == nil {
		c.PubKey = PublicKey()
	}
	if c.Client == nil {
		c.Client = &http.Client{Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
		}}
	}
	if c.FreeBytes == nil {
		c.FreeBytes = func(string) (uint64, error) { return 0, errors.New("sin dato de espacio") }
	}
}

func (c *Config) progress(step string, d, t int64) {
	if c.Progress != nil {
		c.Progress(Progress{step, d, t})
	}
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)

// ValidSource tells if owner and repo are safe to put in a URL.
func ValidSource(owner, repo string) bool {
	bad := func(s string) bool { return !nameRe.MatchString(s) || s == "." || s == ".." }
	return !bad(owner) && !bad(repo)
}

// Release is what Check finds.
type Release struct {
	Current string `json:"current"`
	Latest  string `json:"latest"`
	Newer   bool   `json:"newer"`
	URL     string `json:"url"`
	Asset   string `json:"asset"`
	Size    int64  `json:"size"`
	Notes   string `json:"notes"`
	Signed  bool   `json:"signed"` // the release carries a manifest.sig asset (the real check happens after download)
}

type ghRelease struct {
	TagName string `json:"tag_name"`
	Body    string `json:"body"`
	Draft   bool   `json:"draft"`
	Assets  []struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

func (c *Config) urlOK(u string) bool {
	return strings.HasPrefix(u, "https://") || (c.AllowInsecure && strings.HasPrefix(u, "http://"))
}

func isPackage(n string) bool {
	n = strings.ToLower(n)
	return strings.HasSuffix(n, ".tar") || strings.HasSuffix(n, ".zip") || strings.HasSuffix(n, ".tar.gz") || strings.HasSuffix(n, ".tgz")
}

// Check asks GitHub for the latest release. It writes nothing.
func Check(ctx context.Context, cfg Config) (*Release, error) {
	cfg.defaults()
	if !ValidSource(cfg.Owner, cfg.Repo) {
		return nil, fail(CodeBadSource, "el nombre del repositorio no es valido")
	}
	u := strings.TrimRight(cfg.APIBase, "/") + "/repos/" + cfg.Owner + "/" + cfg.Repo + "/releases/latest"
	rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(rctx, http.MethodGet, u, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "AegisOS-updater")
	resp, err := cfg.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fail(CodeCanceled, "cancelado")
		}
		return nil, fail(CodeNoNetwork, "no hay conexion con GitHub")
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, fail(CodeSourcePrivate, "GitHub no muestra el repositorio: es privado, no existe o aun no tiene un Release")
	case resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0"):
		return nil, fail(CodeRateLimited, "GitHub pide esperar un rato antes de volver a preguntar")
	case resp.StatusCode == http.StatusForbidden:
		return nil, fail(CodeSourcePrivate, "GitHub no deja leer el repositorio sin clave: es privado")
	case resp.StatusCode != http.StatusOK:
		return nil, fail(CodeBadResponse, "GitHub respondio %d", resp.StatusCode)
	}
	var gr ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&gr); err != nil || strings.TrimSpace(gr.TagName) == "" {
		return nil, fail(CodeBadResponse, "la respuesta de GitHub no se entiende")
	}
	rel := &Release{Current: cfg.Current, Latest: strings.TrimPrefix(strings.TrimSpace(gr.TagName), "v"), Notes: gr.Body}
	if len(rel.Notes) > 2000 {
		rel.Notes = strings.ToValidUTF8(rel.Notes[:2000], "") // L-7: do not leave half a character
	}
	rel.Newer = CompareVersions(rel.Latest, cfg.Current) > 0
	for _, a := range gr.Assets {
		if a.Name == "manifest.sig" {
			rel.Signed = true
		}
		if isPackage(a.Name) && (rel.Asset == "" || (strings.Contains(strings.ToLower(a.Name), "aegis") && !strings.Contains(strings.ToLower(rel.Asset), "aegis"))) {
			rel.Asset, rel.URL, rel.Size = a.Name, a.URL, a.Size
		}
	}
	if rel.Asset == "" {
		return rel, fail(CodeNoAsset, "el Release %s no trae un paquete .tar o .zip", rel.Latest)
	}
	return rel, nil
}

// CompareVersions compares "1.10.0" with "v1.9" numerically by part; text parts compare as 0. Returns -1, 0 or 1.
func CompareVersions(a, b string) int {
	pa, pb := verParts(a), verParts(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

func verParts(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+ "); i >= 0 {
		v = v[:i]
	}
	var out []int
	for _, p := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(p)
		out = append(out, n)
	}
	return out
}

// Signature states of a package folder.
const (
	SigValid    = "valid"
	SigUnsigned = "unsigned"
	SigBad      = "bad_signature"
)

// VerifyDir checks manifest.sig against manifest.json. A USB package without manifest.sig is "unsigned" (still usable).
func VerifyDir(dir string, pub ed25519.PublicKey) string {
	sigRaw, err := os.ReadFile(filepath.Join(dir, "manifest.sig"))
	if err != nil {
		return SigUnsigned
	}
	man, err := readLimited(filepath.Join(dir, "manifest.json"), 4<<20)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return SigBad
	}
	s := strings.TrimSpace(string(sigRaw))
	sig, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(sig) != ed25519.SignatureSize {
		if h, herr := hex.DecodeString(s); herr == nil && len(h) == ed25519.SignatureSize {
			sig, err = h, nil
		}
	}
	if err != nil || len(sig) != ed25519.SignatureSize || !ed25519.Verify(pub, man, sig) {
		return SigBad
	}
	return SigValid
}

func readLimited(p string, max int64) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err == nil && int64(len(b)) > max {
		err = errors.New("demasiado grande")
	}
	return b, err
}

var verDirRe = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// FinalDir is the folder where a downloaded version ends up (inside AEGIS_UPDATE, so internal/update accepts it).
func FinalDir(dir, version string) string {
	return filepath.Join(dir, "net-"+verDirRe.ReplaceAllString(version, "_"))
}

// Download fetches the package of rel, unpacks it and checks the signature. It returns the folder to Apply.
// The work area is Dir/.net; nothing is left there on success.
func Download(ctx context.Context, cfg Config, rel *Release) (string, error) {
	cfg.defaults()
	if rel == nil || rel.URL == "" {
		return "", fail(CodeNoAsset, "no hay paquete que bajar")
	}
	if !cfg.urlOK(rel.URL) {
		return "", fail(CodeBadResponse, "el enlace de descarga no es https")
	}
	if !rel.Newer {
		return "", fail(CodeUpToDate, "ya tienes la version %s", rel.Current)
	}
	if rel.Size <= 0 || rel.Size > cfg.MaxBytes {
		return "", fail(CodeTooBig, "el paquete mide %d MB y el limite es %d MB", rel.Size>>20, cfg.MaxBytes>>20)
	}
	work := filepath.Join(cfg.Dir, ".net")
	if err := os.MkdirAll(work, 0o755); err != nil {
		return "", fail(CodeDownload, "no se pudo crear la carpeta de descarga: %v", err)
	}
	part := filepath.Join(work, verDirRe.ReplaceAllString(rel.Asset, "_")+".part")
	// Space: the package itself, then its unpacked copy (we delete the package after unpacking), plus a margin.
	have := int64(0)
	if fi, err := os.Stat(part); err == nil && fi.Size() <= rel.Size {
		have = fi.Size()
	}
	need := uint64(rel.Size-have) + uint64(rel.Size) + uint64(cfg.Slack)
	free, err := cfg.FreeBytes(work)
	if err != nil {
		return "", fail(CodeNoSpace, "no se pudo medir el espacio libre")
	}
	if free < need {
		return "", fail(CodeNoSpace, "faltan %d MB libres en la particion de datos (hay %d MB)", need>>20, free>>20)
	}
	tmp := filepath.Join(work, "unpack")
	// M-5: a package that does not open (broken or stale .part of the full size) is deleted and fetched once more
	// from zero; a second failure is the real answer.
	for attempt := 0; ; attempt++ {
		if err := fetch(ctx, &cfg, rel, part); err != nil {
			return "", err
		}
		// U-M3: a .zip or .tar.gz opens bigger than it weighs. Measure the real size now and check the space again.
		if real, merr := unpackedSize(part); merr == nil {
			if real > cfg.MaxBytes {
				_ = os.Remove(part)
				return "", fail(CodeTooBig, "el paquete abierto mide %d MB y el limite es %d MB", real>>20, cfg.MaxBytes>>20)
			}
			free, ferr := cfg.FreeBytes(work)
			if ferr != nil || free < uint64(real)+uint64(cfg.Slack) {
				_ = os.Remove(part) // give the space back; the next try downloads again
				return "", fail(CodeNoSpace, "abrir el paquete necesita %d MB libres y quedar con %d MB de margen (hay %d MB)", real>>20, cfg.Slack>>20, free>>20)
			}
		}
		_ = os.RemoveAll(tmp)
		if err := os.MkdirAll(tmp, 0o755); err != nil {
			return "", fail(CodeDownload, "%v", err)
		}
		err := unpack(&cfg, part, tmp)
		if err == nil {
			break
		}
		_ = os.RemoveAll(tmp)
		_ = os.Remove(part)
		if c, _ := CodeOf(err); attempt >= 1 || c == CodeNoSpace || c == CodeCanceled {
			return "", err
		}
	}
	_ = os.Remove(part)
	cfg.progress("verify", 0, 1)
	if st := VerifyDir(tmp, cfg.PubKey); st != SigValid {
		_ = os.RemoveAll(tmp)
		if st == SigUnsigned {
			return "", fail(CodeBadSignature, "el paquete no trae firma (manifest.sig)")
		}
		return "", fail(CodeBadSignature, "la firma del paquete no es valida")
	}
	b, _ := readLimited(filepath.Join(tmp, "manifest.json"), 4<<20)
	var m struct {
		Version string `json:"version"`
		Files   []struct {
			Path   string `json:"path"`
			SHA256 string `json:"sha256"`
			Size   int64  `json:"size"`
		} `json:"files"`
	}
	if json.Unmarshal(b, &m) != nil || strings.TrimSpace(m.Version) == "" {
		_ = os.RemoveAll(tmp)
		return "", fail(CodeBadPackage, "el manifest.json no tiene version")
	}
	// The signature covers only manifest.json: check each file that came in the package against it now.
	// A file that is absent is a delta package (an .tcz the active space already has); Apply checks that.
	for _, f := range m.Files {
		p := filepath.Join(tmp, filepath.FromSlash(f.Path))
		if !strings.HasPrefix(filepath.Clean(p), filepath.Clean(tmp)+string(filepath.Separator)) {
			_ = os.RemoveAll(tmp)
			return "", fail(CodeBadPackage, "ruta peligrosa en el manifiesto: %s", f.Path)
		}
		fh, err := os.Open(p)
		if err != nil {
			continue
		}
		h := sha256.New()
		n, _ := io.Copy(h, fh)
		fh.Close()
		if n != f.Size || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), f.SHA256) {
			_ = os.RemoveAll(tmp)
			return "", fail(CodeBadPackage, "archivo danado en el paquete: %s", f.Path)
		}
	}
	if CompareVersions(m.Version, cfg.Current) <= 0 {
		_ = os.RemoveAll(tmp)
		return "", fail(CodeNotNewer, "el paquete es la version %s, no es mas nueva que %s", m.Version, cfg.Current)
	}
	final := FinalDir(cfg.Dir, m.Version)
	_ = os.RemoveAll(final)
	if err := os.Rename(tmp, final); err != nil {
		_ = os.RemoveAll(tmp)
		return "", fail(CodeDownload, "no se pudo dejar el paquete listo: %v", err)
	}
	cfg.progress("verify", 1, 1)
	return final, nil
}

// idleBody ends the request when no byte arrives for d.
type idleBody struct {
	r     io.Reader
	timer *time.Timer
	d     time.Duration
}

func (b *idleBody) Read(p []byte) (int, error) {
	b.timer.Reset(b.d)
	return b.r.Read(p)
}

func fetch(ctx context.Context, cfg *Config, rel *Release, part string) error {
	var last error
	for attempt := 0; attempt <= cfg.Retries; attempt++ {
		if ctx.Err() != nil {
			return fail(CodeCanceled, "cancelado")
		}
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return fail(CodeCanceled, "cancelado")
			case <-time.After(cfg.RetryWait):
			}
		}
		fi, err := os.Stat(part)
		have := int64(0)
		if err == nil {
			have = fi.Size()
		}
		if have > rel.Size {
			_ = os.Remove(part)
			have = 0
		}
		if have == rel.Size {
			return nil
		}
		last = fetchOnce(ctx, cfg, rel, part, have)
		if last == nil {
			if fi, err := os.Stat(part); err == nil && fi.Size() == rel.Size {
				return nil
			}
			last = fail(CodeDownload, "la descarga quedo incompleta")
			continue
		}
		var e *Error
		if errors.As(last, &e) && (e.Code == CodeNoSpace || e.Code == CodeCanceled || e.Code == CodeTooBig) {
			return last
		}
	}
	if last == nil {
		last = fail(CodeDownload, "la descarga fallo")
	}
	var e *Error
	if errors.As(last, &e) {
		return e
	}
	return fail(CodeDownload, "%v", last)
}

func fetchOnce(ctx context.Context, cfg *Config, rel *Release, part string, have int64) error {
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := time.AfterFunc(cfg.IdleTimeout, cancel)
	defer timer.Stop()
	req, _ := http.NewRequestWithContext(rctx, http.MethodGet, rel.URL, nil)
	req.Header.Set("User-Agent", "AegisOS-updater")
	if have > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(have, 10)+"-")
	}
	client := *cfg.Client
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) > 5 || !cfg.urlOK(r.URL.String()) {
			return errors.New("redireccion no permitida")
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fail(CodeCanceled, "cancelado")
		}
		return fail(CodeNoNetwork, "se perdio la conexion")
	}
	defer resp.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY
	switch resp.StatusCode {
	case http.StatusPartialContent:
		flags |= os.O_APPEND
	case http.StatusOK:
		flags |= os.O_TRUNC // the server ignored Range: start again
		have = 0
	case http.StatusRequestedRangeNotSatisfiable:
		_ = os.Remove(part)
		return fail(CodeDownload, "el servidor no acepto reanudar")
	default:
		return fail(CodeDownload, "el servidor respondio %d", resp.StatusCode)
	}
	if resp.ContentLength > 0 && have+resp.ContentLength > cfg.MaxBytes {
		return fail(CodeTooBig, "el paquete es mas grande que el limite")
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return fail(CodeDownload, "no se pudo escribir: %v", err)
	}
	body := &idleBody{r: io.LimitReader(resp.Body, rel.Size-have+1), timer: timer, d: cfg.IdleTimeout}
	buf := make([]byte, 256<<10)
	done := have
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				_ = f.Close()
				if errors.Is(werr, syscall.ENOSPC) {
					return fail(CodeNoSpace, "se lleno la particion de datos")
				}
				return fail(CodeDownload, "no se pudo escribir: %v", werr)
			}
			done += int64(n)
			cfg.progress("download", done, rel.Size)
			if done > rel.Size {
				_ = f.Close()
				_ = os.Remove(part)
				return fail(CodeDownload, "el servidor mando mas bytes de lo anunciado")
			}
		}
		if rerr != nil {
			if rerr != io.EOF {
				_ = f.Sync()
				_ = f.Close()
				if ctx.Err() != nil {
					return fail(CodeCanceled, "cancelado")
				}
				return fail(CodeNoNetwork, "se corto la descarga")
			}
			break
		}
	}
	_ = f.Sync()
	return f.Close()
}

// safeName cleans an archive path; "" means refuse.
func safeName(n string) string {
	if n == "" || strings.ContainsAny(n, "\\\x00") || strings.HasPrefix(n, "/") {
		return ""
	}
	c := path.Clean(n)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") || strings.Contains(c, ":") {
		return ""
	}
	return c
}

func unpack(cfg *Config, archive, dst string) error {
	f, err := os.Open(archive)
	if err != nil {
		return fail(CodeBadPackage, "%v", err)
	}
	defer f.Close()
	br := bufio.NewReader(f)
	magic, _ := br.Peek(4)
	var total int64
	write := func(name string, size int64, r io.Reader) error {
		c := safeName(name)
		if c == "" {
			return fail(CodeBadPackage, "ruta peligrosa en el paquete: %q", name)
		}
		if total += size; total > cfg.MaxBytes {
			return fail(CodeTooBig, "el paquete abierto es mas grande que el limite")
		}
		out := filepath.Join(dst, filepath.FromSlash(c))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return fail(CodeDownload, "%v", err)
		}
		w, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return fail(CodeBadPackage, "archivo repetido o ilegible: %s", c)
		}
		n, err := io.Copy(w, io.LimitReader(r, size+1))
		cerr := w.Close()
		if err == nil {
			err = cerr
		}
		if err != nil {
			if errors.Is(err, syscall.ENOSPC) {
				return fail(CodeNoSpace, "se lleno la particion de datos")
			}
			return fail(CodeBadPackage, "%v", err)
		}
		if n != size {
			return fail(CodeBadPackage, "tamano raro en %s", c)
		}
		cfg.progress("extract", total, 0)
		return nil
	}
	if len(magic) >= 2 && string(magic[:2]) == "PK" {
		fi, _ := f.Stat()
		zr, err := zip.NewReader(f, fi.Size())
		if err != nil {
			return fail(CodeBadPackage, "el .zip no se puede abrir")
		}
		for _, zf := range zr.File {
			if zf.FileInfo().IsDir() {
				continue
			}
			if !zf.Mode().IsRegular() {
				return fail(CodeBadPackage, "el paquete trae algo que no es un archivo: %s", zf.Name)
			}
			rc, err := zf.Open()
			if err != nil {
				return fail(CodeBadPackage, "%v", err)
			}
			err = write(zf.Name, int64(zf.UncompressedSize64), rc)
			rc.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}
	var src io.Reader = br
	if len(magic) >= 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return fail(CodeBadPackage, "el .gz no se puede abrir")
		}
		defer gz.Close()
		src = gz
	}
	tr := tar.NewReader(src)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fail(CodeBadPackage, "el .tar esta danado")
		}
		switch h.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeReg:
			if err := write(h.Name, h.Size, tr); err != nil {
				return err
			}
		default:
			return fail(CodeBadPackage, "el paquete trae algo que no es un archivo: %s", h.Name)
		}
	}
}

// unpackedSize is how many bytes the package will take once opened (sum of the file sizes inside).
func unpackedSize(archive string) (int64, error) {
	f, err := os.Open(archive)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	br := bufio.NewReader(f)
	magic, _ := br.Peek(4)
	if len(magic) >= 2 && string(magic[:2]) == "PK" {
		fi, err := f.Stat()
		if err != nil {
			return 0, err
		}
		zr, err := zip.NewReader(f, fi.Size())
		if err != nil {
			return 0, err
		}
		var n int64
		for _, zf := range zr.File {
			n += int64(zf.UncompressedSize64)
		}
		return n, nil
	}
	var src io.Reader = br
	if len(magic) >= 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return 0, err
		}
		defer gz.Close()
		src = gz
	}
	tr := tar.NewReader(io.LimitReader(src, 4<<30)) // shortcut: a gzip bomb stops reading at 4 GiB; unpack enforces MaxBytes
	var n int64
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return n, nil
		}
		if err != nil {
			return 0, err
		}
		if h.Typeflag == tar.TypeReg {
			n += h.Size
		}
	}
}

// CleanWork deletes the work area Dir/.net (partial downloads, half-unpacked folders). Call it when no download runs.
func CleanWork(dir string) {
	_ = os.RemoveAll(filepath.Join(dir, ".net"))
}

// RemoveDownloaded deletes the unpacked packages net-* in dir, except keep (the version on trial, may be empty).
// It returns how many it removed. Only folders made by Download (FinalDir) are touched.
func RemoveDownloaded(dir, keep string) int {
	ents, _ := os.ReadDir(dir)
	n := 0
	for _, e := range ents {
		p := filepath.Join(dir, e.Name())
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "net-") || (keep != "" && filepath.Clean(p) == filepath.Clean(keep)) {
			continue
		}
		if os.RemoveAll(p) == nil {
			n++
		}
	}
	return n
}
