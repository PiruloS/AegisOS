package system

import (
	"errors"
	"strings"
	"time"
)

// ntpServers are asked in this order by busybox ntpd.
var ntpServers = []string{"pool.ntp.org", "time.cloudflare.com"}

// HasRoute tells whether the machine has a way out (a default gateway). Net gives it.
func (s *Sys) hasRoute() bool {
	if s.Net == nil {
		return false
	}
	_, _, gw := s.Net()
	return gw != ""
}

// SyncTime sets the clock once from the network: `ntpd -q -n -p server` (busybox) as root, then hwclock.
// Errors: not_available (no ntpd on the ISO), no_network, busy (a run is already going), failed.
// The result is saved in system_prefs.json (state and, when it worked, the time).
func (s *Sys) SyncTime() error {
	ntpd, err := s.Run.LookPath("ntpd")
	if err != nil {
		s.setNTP("not_available", false)
		return ErrNotAvailable
	}
	if !s.hasRoute() {
		s.setNTP("no_network", false)
		return errors.New("no_network")
	}
	s.mu.Lock()
	if s.syncing {
		s.mu.Unlock()
		return errors.New("busy")
	}
	s.syncing = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.syncing = false; s.mu.Unlock() }()

	args := []string{"-q", "-n"}
	for _, srv := range ntpServers {
		args = append(args, "-p", srv)
	}
	_, err = s.priv(25*time.Second, ntpd, args...)
	if err != nil {
		s.setNTP("failed", false)
		return errors.New("failed")
	}
	if hw, e := s.Run.LookPath("hwclock"); e == nil { // keep the board clock too; failure is not an error
		_, _ = s.priv(5*time.Second, hw, "-w", "-u")
	}
	s.setNTP("ok", true)
	return nil
}

func (s *Sys) setNTP(state string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.LoadPrefs()
	p.NTPState = state
	if ok {
		p.NTPLastOK = s.now().UTC().Format(time.RFC3339)
	}
	_ = s.savePrefs(p)
}

// AutoSync tries to set the clock once the network is up: first try after 15 s, then every 30 s, at most 8 times.
// It stops at the first success or when the ISO has no ntpd.
func (s *Sys) AutoSync(sleep func(time.Duration)) {
	if sleep == nil {
		sleep = time.Sleep
	}
	sleep(15 * time.Second)
	for i := 0; i < 8; i++ {
		err := s.SyncTime()
		if err == nil || strings.Contains(err.Error(), "not_available") {
			return
		}
		sleep(30 * time.Second)
	}
}
