package drivers

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Stable error codes (the TV translates them).
const (
	CodeNoNetwork  = "sin_red"
	CodeNoSpace    = "sin_espacio"
	CodeNotFound   = "no_disponible"
	CodeBadMD5     = "md5_malo"
	CodeTooBig     = "demasiado_grande"
	CodeCanceled   = "cancelado"
	CodeInstall    = "error_instalar"
	CodeUnknownID  = "id_desconocido"
	CodeBusy       = "ocupado"
	CodeNoLicense  = "licencia_no_aceptada"
	CodeNvidiaNone = "nvidia_no_disponible"
)

// RepoURL is the official Tiny Core 15.x x86_64 repository (same kernel 6.6.8). It only speaks plain http.
// The md5 file comes from the same server, so it catches broken or cut files, not a man in the middle:
// that is why only names from catalog() (and their .dep files) are ever fetched.
const RepoURL = "http://repo.tinycorelinux.net/15.x/x86_64/tcz/"

// Error has a stable code and a simple Spanish text.
type Error struct{ Code, Detail string }

func (e *Error) Error() string { return e.Code + ": " + e.Detail }
func fail(code, f string, a ...any) error {
	return &Error{code, fmt.Sprintf(f, a...)}
}

// CodeOf returns the code and detail of an error from this package.
func CodeOf(err error) (string, string) {
	var e *Error
	if errors.As(err, &e) {
		return e.Code, e.Detail
	}
	if err == nil {
		return "", ""
	}
	return CodeInstall, err.Error()
}

// Progress is reported while the job runs.
type Progress struct {
	Step  string // resolve | download | install | persist
	Pkg   string
	Index int // 1-based package number
	Count int
	Done  int64 // bytes over all packages
	Total int64
}

// Config of an install run.
type Config struct {
	Env         Env
	Repo        string                                                       // default RepoURL (must end with /)
	OptionalDir string                                                       // tcedir/optional: where .tcz files live
	OnBootList  string                                                       // tcedir/onboot.lst; "" = this session only
	Client      *http.Client                                                 // tests
	FreeBytes   func(dir string) (uint64, error)                             // free space of the folder
	Run         func(ctx context.Context, name string, args ...string) error // runs tce-load (tests replace it)
	MaxPkg      int64                                                        // biggest extension (default 200 MiB)
	MaxTotal    int64                                                        // biggest job (default 500 MiB)
	Slack       int64                                                        // free space left after the job (default 64 MiB)
	IdleTimeout time.Duration                                                // no byte for this long ends an attempt (default 30 s)
	Retries     int                                                          // default 4
	RetryWait   time.Duration                                                // default 3 s
	Progress    func(Progress)
}

func (c *Config) defaults() {
	if c.Repo == "" {
		c.Repo = RepoURL
	}
	if c.MaxPkg == 0 {
		c.MaxPkg = 200 << 20
	}
	if c.MaxTotal == 0 {
		c.MaxTotal = 500 << 20
	}
	if c.Slack == 0 {
		c.Slack = 64 << 20
	}
	if c.IdleTimeout == 0 {
		c.IdleTimeout = 30 * time.Second
	}
	if c.Retries == 0 {
		c.Retries = 4
	}
	if c.RetryWait == 0 {
		c.RetryWait = 3 * time.Second
	}
	if c.Client == nil {
		c.Client = &http.Client{Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 15 * time.Second}).DialContext,
			ResponseHeaderTimeout: 20 * time.Second,
		}}
	}
	if c.Run == nil {
		c.Run = RunTCELoad
	}
	if c.FreeBytes == nil {
		c.FreeBytes = func(string) (uint64, error) { return 0, errors.New("sin medidor") }
	}
	c.Env.defaults()
}

func (c *Config) progress(p Progress) {
	if c.Progress != nil {
		c.Progress(p)
	}
}

// RunTCELoad loads one extension with tce-load -i. tce-load refuses to run as root, so aegisd (root) asks user tc.
func RunTCELoad(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	if os.Geteuid() == 0 {
		if sudo, err := exec.LookPath("sudo"); err == nil {
			cmd = exec.CommandContext(ctx, sudo, append([]string{"-u", "tc", name}, args...)...)
		}
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t := strings.TrimSpace(string(out))
		if len(t) > 300 {
			t = t[len(t)-300:]
		}
		return fmt.Errorf("%v: %s", err, t)
	}
	return nil
}

// Pkg is one extension to fetch.
type Pkg struct {
	Name string // without .tcz
	Size int64
	MD5  string
}

var (
	nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]{0,80}$`)
	md5Re  = regexp.MustCompile(`^[0-9a-fA-F]{32}`)
)

func (c *Config) get(ctx context.Context, method, name string, max int64) ([]byte, int64, int, error) {
	req, _ := http.NewRequestWithContext(ctx, method, c.Repo+name, nil)
	req.Header.Set("User-Agent", "AegisOS-drivers")
	resp, err := c.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, 0, fail(CodeCanceled, "cancelado")
		}
		return nil, 0, 0, fail(CodeNoNetwork, "no hay conexion con el repositorio de Tiny Core")
	}
	defer resp.Body.Close()
	if method == http.MethodHead || resp.StatusCode != 200 {
		return nil, resp.ContentLength, resp.StatusCode, nil
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max))
	if err != nil {
		return nil, 0, 0, fail(CodeNoNetwork, "se corto la conexion")
	}
	return b, int64(len(b)), 200, nil
}

// Resolve lists the extensions to fetch for the named ones: dependencies first, loaded ones skipped.
func Resolve(ctx context.Context, cfg Config, names []string) ([]Pkg, error) {
	cfg.defaults()
	var out []Pkg
	seen := map[string]bool{}
	var walk func(n string, depth int) error
	walk = func(n string, depth int) error {
		n = strings.ReplaceAll(strings.TrimSuffix(strings.TrimSpace(n), ".tcz"), "-KERNEL", "-"+KernelTag)
		if !nameRe.MatchString(n) || depth > 8 || len(seen) > 40 {
			return fail(CodeNotFound, "nombre de extension no valido: %q", n)
		}
		if seen[n] {
			return nil
		}
		seen[n] = true
		if cfg.Env.Installed(n) {
			return nil
		}
		b, _, st, err := cfg.get(ctx, "GET", n+".tcz.md5.txt", 4096)
		if err != nil {
			return err
		}
		if st != 200 || !md5Re.Match(b) {
			return fail(CodeNotFound, "%s no esta en el repositorio de Tiny Core 15 (HTTP %d)", n, st)
		}
		_, size, st, err := cfg.get(ctx, "HEAD", n+".tcz", 0)
		if err != nil {
			return err
		}
		if st != 200 || size <= 0 {
			return fail(CodeNotFound, "%s no tiene tamano en el repositorio (HTTP %d)", n, st)
		}
		if size > cfg.MaxPkg {
			return fail(CodeTooBig, "%s pesa %d MB y el limite es %d MB", n, size>>20, cfg.MaxPkg>>20)
		}
		deps, _, st, err := cfg.get(ctx, "GET", n+".tcz.dep", 16<<10)
		if err != nil {
			return err
		}
		if st == 200 {
			for _, d := range strings.Fields(string(deps)) {
				if err := walk(d, depth+1); err != nil {
					return err
				}
			}
		}
		out = append(out, Pkg{Name: n, Size: size, MD5: strings.ToLower(string(md5Re.Find(b)))})
		return nil
	}
	for _, n := range names {
		if err := walk(n, 0); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Result of Install.
type Result struct {
	Installed    []string `json:"installed"`     // extensions loaded now
	Persisted    bool     `json:"persisted"`     // written to onboot.lst
	RebootNeeded bool     `json:"reboot_needed"` // the new driver is used after the next start
	Bytes        int64    `json:"bytes"`
}

func md5File(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Install fetches, checks and loads the packages of one catalog entry.
func Install(ctx context.Context, cfg Config, cand Candidate) (Result, error) {
	cfg.defaults()
	var res Result
	for _, p := range cand.Packages {
		if strings.HasSuffix(p, KernelTag) && cfg.Env.Kernel != KernelTag {
			return res, fail(CodeNotFound, "este kernel (%s) no es %s: las extensiones del repositorio no sirven", cfg.Env.Kernel, KernelTag)
		}
	}
	cfg.progress(Progress{Step: "resolve"})
	pkgs, err := Resolve(ctx, cfg, cand.Packages)
	if err != nil {
		return res, err
	}
	if len(pkgs) == 0 {
		res.Persisted = false
		return res, nil // everything is loaded already
	}
	var total, need int64
	for _, p := range pkgs {
		total += p.Size
		need += p.Size
		if fi, err := os.Stat(filepath.Join(cfg.OptionalDir, p.Name+".tcz")); err == nil && fi.Size() == p.Size {
			need -= p.Size
		} else if fi, err := os.Stat(filepath.Join(cfg.OptionalDir, p.Name+".tcz.part")); err == nil && fi.Size() < p.Size {
			need -= fi.Size()
		}
	}
	if total > cfg.MaxTotal {
		return res, fail(CodeTooBig, "son %d MB y el limite es %d MB", total>>20, cfg.MaxTotal>>20)
	}
	if err := os.MkdirAll(cfg.OptionalDir, 0o755); err != nil {
		return res, fail(CodeInstall, "no se pudo crear %s: %v", cfg.OptionalDir, err)
	}
	free, err := cfg.FreeBytes(cfg.OptionalDir)
	if err != nil {
		return res, fail(CodeNoSpace, "no se pudo medir el espacio libre")
	}
	if free < uint64(need+cfg.Slack) {
		return res, fail(CodeNoSpace, "faltan %d MB libres (hay %d MB)", (need+cfg.Slack)>>20, free>>20)
	}
	var done int64
	for i, p := range pkgs {
		pr := Progress{Step: "download", Pkg: p.Name, Index: i + 1, Count: len(pkgs), Total: total}
		pr.Done = done
		cfg.progress(pr)
		if err := fetchPkg(ctx, &cfg, p, done, total, pr); err != nil {
			return res, err
		}
		done += p.Size
	}
	res.Bytes = total
	for i, p := range pkgs {
		cfg.progress(Progress{Step: "install", Pkg: p.Name, Index: i + 1, Count: len(pkgs), Done: total, Total: total})
		if err := cfg.Run(ctx, "tce-load", "-i", p.Name); err != nil {
			return res, fail(CodeInstall, "tce-load fallo con %s: %v", p.Name, err)
		}
		res.Installed = append(res.Installed, p.Name)
	}
	res.RebootNeeded = true
	if cfg.OnBootList != "" {
		cfg.progress(Progress{Step: "persist", Done: total, Total: total})
		if err := persist(cfg.OnBootList, cand.Packages); err != nil {
			return res, fail(CodeInstall, "quedo instalado pero no se pudo guardar en onboot.lst: %v", err)
		}
		res.Persisted = true
	}
	return res, nil
}

// persist adds the extension names to onboot.lst (once each).
func persist(path string, names []string) error {
	b, _ := os.ReadFile(path)
	have := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		have[strings.TrimSpace(l)] = true
	}
	var add strings.Builder
	if len(b) > 0 && b[len(b)-1] != '\n' {
		add.WriteString("\n")
	}
	for _, n := range names {
		n = strings.ReplaceAll(n, "-KERNEL", "-"+KernelTag) + ".tcz"
		if !have[n] {
			add.WriteString(n + "\n")
		}
	}
	if add.Len() == 0 || add.String() == "\n" {
		return nil
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, append(b, add.String()...), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func fetchPkg(ctx context.Context, cfg *Config, p Pkg, base, total int64, pr Progress) error {
	final := filepath.Join(cfg.OptionalDir, p.Name+".tcz")
	if got, err := md5File(final); err == nil && got == p.MD5 {
		return nil // already here and good
	}
	_ = os.Remove(final)
	part := final + ".part"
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
		have := int64(0)
		if fi, err := os.Stat(part); err == nil {
			have = fi.Size()
		}
		if have > p.Size {
			_ = os.Remove(part)
			have = 0
		}
		if have < p.Size {
			last = fetchOnce(ctx, cfg, p, part, have, base, total, pr)
			if last != nil {
				var e *Error
				if errors.As(last, &e) && (e.Code == CodeNoSpace || e.Code == CodeCanceled) {
					return last
				}
				continue
			}
		}
		fi, err := os.Stat(part)
		if err != nil || fi.Size() != p.Size {
			last = fail(CodeNoNetwork, "la descarga de %s quedo incompleta", p.Name)
			continue
		}
		got, err := md5File(part)
		if err != nil || got != p.MD5 {
			_ = os.Remove(part)
			return fail(CodeBadMD5, "%s no coincide con el md5 del repositorio: se borro", p.Name)
		}
		if err := os.Rename(part, final); err != nil {
			return fail(CodeInstall, "%v", err)
		}
		// tce-load reads these two files next to the extension.
		_ = os.WriteFile(final+".md5.txt", []byte(p.MD5+"  "+p.Name+".tcz\n"), 0o644)
		if d, _, st, err := cfg.get(ctx, "GET", p.Name+".tcz.dep", 16<<10); err == nil && st == 200 {
			_ = os.WriteFile(final+".dep", []byte(strings.ReplaceAll(string(d), "-KERNEL", "-"+KernelTag)), 0o644)
		}
		return nil
	}
	if last == nil {
		last = fail(CodeNoNetwork, "la descarga fallo")
	}
	return last
}

type idleBody struct {
	r     io.Reader
	timer *time.Timer
	d     time.Duration
}

func (b *idleBody) Read(p []byte) (int, error) {
	b.timer.Reset(b.d)
	return b.r.Read(p)
}

func fetchOnce(ctx context.Context, cfg *Config, p Pkg, part string, have, base, total int64, pr Progress) error {
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := time.AfterFunc(cfg.IdleTimeout, cancel)
	defer timer.Stop()
	req, _ := http.NewRequestWithContext(rctx, http.MethodGet, cfg.Repo+p.Name+".tcz", nil)
	req.Header.Set("User-Agent", "AegisOS-drivers")
	if have > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(have, 10)+"-")
	}
	resp, err := cfg.Client.Do(req)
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
		flags |= os.O_TRUNC
		have = 0
	case http.StatusRequestedRangeNotSatisfiable:
		_ = os.Remove(part)
		return fail(CodeNoNetwork, "el servidor no acepto reanudar")
	case http.StatusNotFound:
		return fail(CodeNotFound, "%s ya no esta en el repositorio", p.Name)
	default:
		return fail(CodeNoNetwork, "el servidor respondio %d", resp.StatusCode)
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return fail(CodeInstall, "no se pudo escribir: %v", err)
	}
	defer f.Close()
	body := &idleBody{r: io.LimitReader(resp.Body, p.Size-have+1), timer: timer, d: cfg.IdleTimeout}
	buf := make([]byte, 128<<10)
	done := have
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				if strings.Contains(strings.ToLower(werr.Error()), "space") {
					return fail(CodeNoSpace, "se acabo el espacio mientras se escribia %s", p.Name)
				}
				return fail(CodeInstall, "no se pudo escribir: %v", werr)
			}
			done += int64(n)
			if done > p.Size {
				_ = os.Remove(part)
				return fail(CodeBadMD5, "%s es mas grande de lo que dice el repositorio", p.Name)
			}
			q := pr
			q.Done = base + done
			cfg.progress(q)
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			if ctx.Err() != nil {
				return fail(CodeCanceled, "cancelado")
			}
			return fail(CodeNoNetwork, "se corto la descarga")
		}
	}
}
