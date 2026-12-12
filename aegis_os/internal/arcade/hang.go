package arcade

import (
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	hangStartGrace = 60 * time.Second // loading a big disc image can be quiet for a long time
	hangPoll       = 5 * time.Second
	hangLimit      = 45 * time.Second // no log growth and no answer on the command port for this long = stuck
	retroCmdAddr   = "127.0.0.1:55355"
)

// hangDetector says a game is stuck when its log has not grown and the command port has not answered for limit.
type hangDetector struct {
	limit        time.Duration
	started      bool
	lastSize     int64
	lastProgress time.Time
}

// Observe takes one reading and reports whether the game counts as stuck.
func (h *hangDetector) Observe(now time.Time, logSize int64, alive bool) bool {
	if !h.started || alive || logSize != h.lastSize {
		h.started = true
		h.lastSize = logSize
		h.lastProgress = now
		return false
	}
	return now.Sub(h.lastProgress) >= h.limit
}

// probeRetroArch asks RetroArch's network command port (network_cmd_port = 55355) for its version.
func probeRetroArch() bool {
	conn, err := net.DialTimeout("udp", retroCmdAddr, time.Second)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	if _, err := conn.Write([]byte("VERSION")); err != nil {
		return false
	}
	buf := make([]byte, 64)
	n, err := conn.Read(buf)
	return err == nil && n > 0
}

// cpuTicks returns utime+stime of a process from /proc/<pid>/stat (ok=false if unreadable).
func cpuTicks(pid int) (uint64, bool) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, false
	}
	return parseCPUTicks(string(raw))
}

// parseCPUTicks reads fields 14 and 15 of a stat line; the name field may hold spaces, so cut after the last ')'.
func parseCPUTicks(s string) (uint64, bool) {
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0, false
	}
	f := strings.Fields(s[i+1:]) // f[0] is field 3 (state)
	if len(f) < 13 {
		return 0, false
	}
	u, err1 := strconv.ParseUint(f[11], 10, 64)
	k, err2 := strconv.ParseUint(f[12], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return u + k, true
}

// processBusy is true when the process used CPU during a short window. Unreadable stats count as not busy.
func processBusy(pid int) bool {
	a, ok := cpuTicks(pid)
	if !ok {
		return false
	}
	time.Sleep(2 * time.Second)
	b, ok := cpuTicks(pid)
	return ok && b > a+20 // shortcut: >20 ticks (~0.2 s of 2 s at 100 Hz); tune on real hardware
}

// watchHang closes a RetroArch that stopped answering. It ends when the process exits.
func (l *Launcher) watchHang(cmd *exec.Cmd, logPath string) {
	l.mu.Lock()
	done := l.done[cmd]
	l.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
		return
	case <-time.After(hangStartGrace):
	}
	// The command port never answered the first probe: it is not available, so do not guess a hang.
	if !probeRetroArch() {
		return
	}
	det := &hangDetector{limit: hangLimit}
	tick := time.NewTicker(hangPoll)
	defer tick.Stop()
	for {
		select {
		case <-done:
			return
		case now := <-tick.C:
			var size int64
			if st, err := os.Stat(logPath); err == nil {
				size = st.Size()
			}
			if det.Observe(now, size, probeRetroArch()) {
				// A process that still burns CPU is busy, not stuck.
				if cmd.Process != nil && processBusy(cmd.Process.Pid) {
					det.lastProgress = now
					continue
				}
				l.mu.Lock()
				current := l.activeCmd == cmd
				l.mu.Unlock()
				if current {
					l.setLaunchError(LaunchCrash, "El juego se colgo", "El juego dejo de responder y se cerro.")
				}
				l.stopAndWait(cmd)
				return
			}
		}
	}
}
