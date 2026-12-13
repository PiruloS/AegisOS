package arcade

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Live import progress (0.8.7). One import runs at a time. Counters are atomics, so reading them never blocks a
// copy; the only lock guards a few strings and the speed samples and is held for microseconds.

// ErrImportCanceled is returned by a copy that was stopped with CancelImport.
var ErrImportCanceled = errors.New("import_canceled")

// ErrImportBusy is returned when an import is already running.
var ErrImportBusy = errors.New("import_already_running")

var (
	importCountWait   = 5 * time.Second // how long an import waits for the first count before it starts anyway
	importSampleEvery = time.Second
)

const etaWindow = 10 * time.Second

// ImportProgress is the JSON the TV reads (arcade_status -> arcade.import_progress).
type ImportProgress struct {
	Active       bool            `json:"active"`
	Kind         string          `json:"kind"`  // usb, explorer, bios
	Phase        string          `json:"phase"` // "", contando, copiando, extrayendo, bios, caratulas, listo
	FilesTotal   int64           `json:"files_total"`
	FilesDone    int64           `json:"files_done"`
	BytesTotal   int64           `json:"bytes_total"`
	BytesDone    int64           `json:"bytes_done"`
	Current      string          `json:"current"`
	StartedAt    int64           `json:"started_at"`
	ETASeconds   int             `json:"eta_seconds"`
	TotalPartial bool            `json:"total_partial"`
	Percent      int             `json:"percent"`
	Errors       int64           `json:"errors"`
	LastError    string          `json:"last_error"`
	Canceled     bool            `json:"canceled"`
	BiosResult   *BiosDirReport  `json:"bios_result,omitempty"`
	Covers       *CoversProgress `json:"covers,omitempty"` // kind caratulas: found / not found / network failed
}

type progSample struct {
	at           time.Time
	bytes, files int64
}

type importRun struct {
	kind    string
	started time.Time

	filesTotal, filesDone atomic.Int64
	bytesTotal, bytesDone atomic.Int64
	inflight              atomic.Int64 // bytes of the file being copied right now
	errs                  atomic.Int64
	partial, canceled     atomic.Bool
	active                atomic.Bool

	mu                      sync.Mutex
	phase, current, lastErr string
	samples                 []progSample
	result                  *BiosDirReport
	covers                  atomic.Pointer[coversStats]
	stop                    chan struct{}
	stopOnce                sync.Once
}

var (
	curRun     atomic.Pointer[importRun]
	runBeginMu sync.Mutex
)

func beginImport(kind string) (*importRun, error) {
	runBeginMu.Lock()
	defer runBeginMu.Unlock()
	if r := curRun.Load(); r != nil && r.active.Load() {
		return nil, ErrImportBusy
	}
	r := &importRun{kind: kind, started: time.Now(), stop: make(chan struct{})}
	r.active.Store(true)
	r.phase = "contando"
	curRun.Store(r)
	go r.sampler(importSampleEvery) // read here: tests change the variable while an old sampler may still run
	return r, nil
}

func (r *importRun) sampler(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-r.stop:
			return
		case now := <-t.C:
			s := progSample{at: now, bytes: r.bytesDone.Load() + r.inflight.Load(), files: r.filesDone.Load()}
			r.mu.Lock()
			r.samples = append(r.samples, s)
			if len(r.samples) > 30 {
				r.samples = r.samples[len(r.samples)-30:]
			}
			r.mu.Unlock()
		}
	}
}

func (r *importRun) end() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.phase, r.current = "listo", ""
	r.mu.Unlock()
	r.partial.Store(false)
	r.active.Store(false)
	r.stopOnce.Do(func() { close(r.stop) })
}

func activeRun() *importRun {
	if r := curRun.Load(); r != nil && r.active.Load() {
		return r
	}
	return nil
}

// CancelImport asks the running import to stop. It reports whether one was running.
func CancelImport() bool {
	r := activeRun()
	if r == nil {
		return false
	}
	r.canceled.Store(true)
	return true
}

func importCanceled() bool {
	r := activeRun()
	return r != nil && r.canceled.Load()
}

func (r *importRun) setPhase(phase, cur string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if phase != "" {
		r.phase = phase
	}
	if cur != "" {
		r.current = cur
	}
	r.mu.Unlock()
}

func (r *importRun) addTotal(files, bytes int64) {
	if r != nil {
		r.filesTotal.Add(files)
		r.bytesTotal.Add(bytes)
	}
}

func (r *importRun) fileDone(size int64) {
	if r != nil {
		r.filesDone.Add(1)
		if size > 0 {
			r.bytesDone.Add(size)
		}
	}
}

func (r *importRun) err(name string, err error) {
	if r == nil || errors.Is(err, ErrImportCanceled) {
		return
	}
	r.errs.Add(1)
	msg := err.Error()
	if name != "" {
		msg = name + ": " + msg
	}
	r.mu.Lock()
	r.lastErr = msg
	r.mu.Unlock()
}

// Package-level hooks used by the import code. All are no-ops when no import runs.
func progPhase(phase, current string) {
	if current != "" {
		current = filepath.Base(current)
	}
	activeRun().setPhase(phase, current)
}
func progFileDone(size int64)        { activeRun().fileDone(size) }
func progErr(name string, err error) { activeRun().err(name, err) }

func progFileDonePath(p string) {
	if r := activeRun(); r != nil {
		var size int64
		if st, err := os.Stat(p); err == nil {
			size = st.Size()
		}
		r.fileDone(size)
	}
}

// progSkipTree counts every file under dir as done (a pack folder whose firmware was taken and the rest ignored).
func progSkipTree(dir string) {
	r := activeRun()
	if r == nil {
		return
	}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || r.canceled.Load() {
			return nil
		}
		if d.IsDir() {
			if p != dir && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		var size int64
		if info, ierr := d.Info(); ierr == nil {
			size = info.Size()
		}
		r.fileDone(size)
		return nil
	})
}

// countTree counts the files and bytes under root in the background. It waits at most wait for the count; if it is
// not finished the import starts with partial totals (total_partial=true) that keep growing until the count ends.
func (r *importRun) countTree(root string, wait time.Duration) {
	if r == nil {
		return
	}
	r.partial.Store(true)
	r.setPhase("contando", "")
	done := make(chan struct{})
	go func() {
		defer close(done)
		n := 0
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if r.canceled.Load() || !r.active.Load() {
				return filepath.SkipAll
			}
			if err != nil {
				return nil
			}
			if p != root && strings.HasPrefix(d.Name(), ".") {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			var size int64
			if info, ierr := d.Info(); ierr == nil {
				size = info.Size()
			}
			r.addTotal(1, size)
			if n++; n%2000 == 0 {
				time.Sleep(time.Millisecond) // let the copy have the disk
			}
			return nil
		})
		r.partial.Store(false)
	}()
	select {
	case <-done:
	case <-time.After(wait):
	}
	r.setPhase("copiando", "")
}

// ImportProgressNow is a cheap copy of the live counters.
func ImportProgressNow() ImportProgress {
	r := curRun.Load()
	if r == nil {
		return ImportProgress{}
	}
	p := ImportProgress{
		Active:       r.active.Load(),
		Kind:         r.kind,
		StartedAt:    r.started.Unix(),
		TotalPartial: r.partial.Load(),
		Errors:       r.errs.Load(),
		Canceled:     r.canceled.Load(),
		FilesDone:    r.filesDone.Load(),
		FilesTotal:   r.filesTotal.Load(),
		BytesTotal:   r.bytesTotal.Load(),
	}
	p.BytesDone = r.bytesDone.Load() + r.inflight.Load()
	if p.FilesTotal < p.FilesDone {
		p.FilesTotal = p.FilesDone
	}
	if p.BytesTotal < p.BytesDone {
		p.BytesTotal = p.BytesDone
	}
	r.mu.Lock()
	p.Phase, p.Current, p.LastError, p.BiosResult = r.phase, r.current, r.lastErr, r.result
	samples := r.samples
	p.Covers = r.covers.Load().snapshot()
	var window []progSample
	if n := len(samples); n > 0 {
		last := samples[n-1].at
		for _, s := range samples {
			if last.Sub(s.at) <= etaWindow {
				window = append(window, s)
			}
		}
	}
	r.mu.Unlock()
	switch {
	case p.BytesTotal > 0:
		p.Percent = int(p.BytesDone * 100 / p.BytesTotal)
	case p.FilesTotal > 0:
		p.Percent = int(p.FilesDone * 100 / p.FilesTotal)
	}
	if p.Percent > 100 {
		p.Percent = 100
	}
	if p.Active {
		p.ETASeconds = etaSeconds(window, p.BytesTotal-p.BytesDone, p.FilesTotal-p.FilesDone, p.BytesTotal > 0)
	}
	return p
}

// etaSeconds estimates the seconds left from the speed between the first and last sample of the window (the last
// 10 s). It returns 0 when the speed is unknown.
func etaSeconds(w []progSample, remBytes, remFiles int64, byBytes bool) int {
	if len(w) < 2 {
		return 0
	}
	a, b := w[0], w[len(w)-1]
	dt := b.at.Sub(a.at).Seconds()
	if dt < 1 {
		return 0
	}
	var rate, rem float64
	if byBytes {
		rate, rem = float64(b.bytes-a.bytes)/dt, float64(remBytes)
	} else {
		rate, rem = float64(b.files-a.files)/dt, float64(remFiles)
	}
	if rate <= 0 || rem <= 0 {
		return 0
	}
	return int(rem/rate + 0.999)
}

// progReader counts the bytes of the file being copied and stops the copy when the import is canceled.
type progReader struct {
	r   io.Reader
	run *importRun
	n   int64
}

// progTestHook lets tests slow the copy down.
var progTestHook func()

func (p *progReader) Read(b []byte) (int, error) {
	if progTestHook != nil {
		progTestHook()
	}
	if p.run.canceled.Load() {
		return 0, ErrImportCanceled
	}
	n, err := p.r.Read(b)
	if n > 0 {
		p.n += int64(n)
		p.run.inflight.Add(int64(n))
	}
	return n, err
}
