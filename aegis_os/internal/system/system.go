// Package system holds the "Sistema" and "Hora" settings of wave 7 C: About, storage, USB eject, logs, reset
// to factory settings and the clock (time zone, NTP, 12/24 h). Every outside effect goes through Sys, so tests
// replace the machine with temporary folders and fake commands.
package system

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Runner runs outside programs. hardware.OSRunner satisfies it.
type Runner interface {
	LookPath(name string) (string, error)
	Run(timeout time.Duration, name string, args ...string) (string, error)
}

// Sys is the machine seen by this package. Paths are fields so tests can point them at temporary folders.
type Sys struct {
	Run       Runner
	StatePath string // .../state.json; the other settings files sit beside it
	Version   string // aegisd version
	IsRoot    bool   // when false, privileged programs go through "sudo -n"
	ProcDir   string // /proc
	NetDir    string // /sys/class/net (unused by tests that give Net)
	EtcDir    string // /etc
	TmpDir    string // /tmp
	Hostname  func() string
	// Net gives the address of the active connection ("" when none). GPU gives the video driver name.
	Net func() (ip, mac, gateway string)
	GPU func() string
	Now func() time.Time

	mu      sync.Mutex // guards system_prefs.json read-modify-write and the NTP run
	syncing bool
}

// New fills a Sys with the real machine.
func New(r Runner, statePath, version string) *Sys {
	return &Sys{
		Run: r, StatePath: statePath, Version: version, IsRoot: os.Geteuid() == 0,
		ProcDir: "/proc", EtcDir: "/etc", TmpDir: "/tmp",
		Hostname: func() string { h, _ := os.Hostname(); return h },
		Net:      func() (string, string, string) { return "", "", "" },
		GPU:      func() string { return "" },
		Now:      time.Now,
	}
}

// StateDir is the folder of state.json.
func (s *Sys) StateDir() string { return filepath.Dir(s.StatePath) }

func (s *Sys) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// priv runs a program that needs root: directly when aegisd is root, else through sudo -n (the tc user has it).
func (s *Sys) priv(timeout time.Duration, name string, args ...string) (string, error) {
	if s.IsRoot {
		return s.Run.Run(timeout, name, args...)
	}
	sudo, err := s.Run.LookPath("sudo")
	if err != nil {
		return s.Run.Run(timeout, name, args...)
	}
	return s.Run.Run(timeout, sudo, append([]string{"-n", name}, args...)...)
}

// ErrNotAvailable: the ISO has no program for this job. The TV shows "No disponible".
var ErrNotAvailable = errors.New("not_available")

func readFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}
