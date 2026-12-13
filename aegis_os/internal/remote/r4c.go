package remote

import "time"

// appsCacheFor: the phone may ask for "apps" in a loop; state.json is read at most once in this time (R4-c B-1).
const appsCacheFor = 2 * time.Second

func (s *Server) appsLineCached() string {
	s.mu.Lock()
	if s.appsLine != "" && time.Since(s.appsAt) < appsCacheFor {
		l := s.appsLine
		s.mu.Unlock()
		return l
	}
	s.mu.Unlock()
	l := AppsReply(s.cfg.ListApps)
	s.mu.Lock()
	s.appsLine, s.appsAt = l, time.Now()
	s.mu.Unlock()
	return l
}

// launchAllowed: "retroarch" and "settings" are the TV itself; any other target must be in the visible app list.
// Without a ListApps (tests, old setups) nothing is checked.
func (s *Server) launchAllowed(target string) bool {
	if target == "retroarch" || target == "settings" {
		return true
	}
	if s.cfg.ListApps == nil {
		return true
	}
	for _, a := range s.cfg.ListApps() {
		if a.ID == target {
			return true
		}
	}
	return false
}
