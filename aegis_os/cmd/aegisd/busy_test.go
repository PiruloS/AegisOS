package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// fakeProc writes /proc/<pid>/stat for a process called comm whose parent is ppid.
func fakeProc(t *testing.T, root string, pid int, comm string, ppid int) {
	d := filepath.Join(root, strconv.Itoa(pid))
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	s := strconv.Itoa(pid) + " (" + comm + ") S " + strconv.Itoa(ppid) + " 1 1 0\n"
	if err := os.WriteFile(filepath.Join(d, "stat"), []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fakeAudio(t *testing.T, root, state string) {
	d := filepath.Join(root, "card0", "pcm0p", "sub0")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "status"), []byte(state+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Table of cases: each signal alone gives its reason; nothing gives an empty list.
func TestBusyReasonsTable(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T)
		want  []string
	}{
		{"libre", func(t *testing.T) {}, nil},
		{"importando", func(t *testing.T) {
			importTracker.mu.Lock()
			importTracker.state.Importing = true
			importTracker.mu.Unlock()
		}, []string{"import"}},
		{"carátulas", func(t *testing.T) {
			scrapeTracker.mu.Lock()
			scrapeTracker.state.Scraping = true
			scrapeTracker.mu.Unlock()
		}, []string{"scrape"}},
		{"respaldo", func(t *testing.T) {
			backupTracker.mu.Lock()
			backupTracker.job.Running = true
			backupTracker.mu.Unlock()
		}, []string{"backup"}},
		{"actualización", func(t *testing.T) { updSvc.mu.Lock(); updSvc.job.Running = true; updSvc.mu.Unlock() }, []string{"update"}},
		{"descarga", func(t *testing.T) { netSvc.mu.Lock(); netSvc.job.Running = true; netSvc.mu.Unlock() }, []string{"download"}},
		{"audio sonando", func(t *testing.T) { fakeAudio(t, asoundDir, "state: RUNNING") }, []string{"audio"}},
		{"audio parado", func(t *testing.T) { fakeAudio(t, asoundDir, "closed") }, nil},
		{"7z hijo", func(t *testing.T) { fakeProc(t, procRoot, 50, "7z", 4242) }, []string{"extract"}},
		{"7z de otro padre", func(t *testing.T) { fakeProc(t, procRoot, 51, "7z", 7) }, nil},
		{"hijo que no extrae", func(t *testing.T) { fakeProc(t, procRoot, 52, "retroarch", 4242) }, nil},
		{"dos cosas", func(t *testing.T) {
			importTracker.mu.Lock()
			importTracker.state.Importing = true
			importTracker.mu.Unlock()
			fakeAudio(t, asoundDir, "state: RUNNING")
		}, []string{"import", "audio"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			oldP, oldA, oldS := procRoot, asoundDir, selfPID
			procRoot, asoundDir, selfPID = t.TempDir(), t.TempDir(), func() int { return 4242 }
			t.Cleanup(func() {
				procRoot, asoundDir, selfPID = oldP, oldA, oldS
				importTracker.mu.Lock()
				importTracker.state.Importing = false
				importTracker.mu.Unlock()
				scrapeTracker.mu.Lock()
				scrapeTracker.state.Scraping = false
				scrapeTracker.mu.Unlock()
				backupTracker.mu.Lock()
				backupTracker.job.Running = false
				backupTracker.mu.Unlock()
				updSvc.mu.Lock()
				updSvc.job.Running = false
				updSvc.mu.Unlock()
				netSvc.mu.Lock()
				netSvc.job.Running = false
				netSvc.mu.Unlock()
			})
			c.setup(t)
			if got := busyReasons(); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %v want %v", got, c.want)
			}
		})
	}
}

// Something that turns busy during the countdown cancels it, and blocked_by says why.
func TestCountdownCancelledWhenBusy(t *testing.T) {
	e, _ := newTestPower(t, &w7Box{})
	e.tick = 5 * time.Millisecond
	var busy atomic.Bool
	var off atomic.Int32
	e.poweroff = func() { off.Add(1) }
	e.busy = func() []string {
		if busy.Load() {
			return []string{"audio", "app"}
		}
		return nil
	}
	if code := e.start("poweroff", 5); code != "" {
		t.Fatal(code)
	}
	busy.Store(true)
	time.Sleep(100 * time.Millisecond)
	v := e.pendingView()
	if v.Pending || !reflect.DeepEqual(v.BlockedBy, []string{"audio", "app"}) || v.Blocked != "busy:audio,app" {
		t.Fatalf("view %+v", v)
	}
	if off.Load() != 0 {
		t.Fatal("must not power off")
	}
}
