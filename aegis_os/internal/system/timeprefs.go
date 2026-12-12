package system

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// PrefsFile is the name of the clock settings, beside state.json (it travels with the backup).
const PrefsFile = "system_prefs.json"

// Zone is one entry of the short list the TV offers.
type Zone struct {
	ID    string `json:"id"`    // name of the zone, e.g. America/Santiago
	Label string `json:"label"` // what the TV shows
	POSIX string `json:"-"`     // value of TZ; no tzdata needed on Tiny Core
}

// Zones is the list of about 40 zones. Daylight saving rules are written in POSIX form.
// shortcut: a fixed list, not the full tz database; add a line here when a place is missing.
var Zones = []Zone{
	{"UTC", "UTC", "UTC0"},
	{"America/Santiago", "Chile (Santiago)", "<-04>4<-03>,M9.1.6/24,M4.1.6/24"},
	{"America/Punta_Arenas", "Chile (Magallanes)", "<-03>3"},
	{"Pacific/Easter", "Chile (Isla de Pascua)", "<-06>6<-05>,M9.1.6/22,M4.1.6/22"},
	{"America/Argentina/Buenos_Aires", "Argentina", "<-03>3"},
	{"America/Montevideo", "Uruguay", "<-03>3"},
	{"America/Asuncion", "Paraguay", "<-03>3"},
	{"America/La_Paz", "Bolivia", "<-04>4"},
	{"America/Lima", "Perú", "<-05>5"},
	{"America/Bogota", "Colombia", "<-05>5"},
	{"America/Guayaquil", "Ecuador", "<-05>5"},
	{"America/Caracas", "Venezuela", "<-04>4"},
	{"America/Sao_Paulo", "Brasil (São Paulo)", "<-03>3"},
	{"America/Mexico_City", "México (Ciudad de México)", "CST6"},
	{"America/Panama", "Panamá", "EST5"},
	{"America/New_York", "EE. UU. Este (Nueva York)", "EST5EDT,M3.2.0,M11.1.0"},
	{"America/Chicago", "EE. UU. Centro (Chicago)", "CST6CDT,M3.2.0,M11.1.0"},
	{"America/Denver", "EE. UU. Montaña (Denver)", "MST7MDT,M3.2.0,M11.1.0"},
	{"America/Phoenix", "EE. UU. Arizona", "MST7"},
	{"America/Los_Angeles", "EE. UU. Pacífico (Los Ángeles)", "PST8PDT,M3.2.0,M11.1.0"},
	{"America/Anchorage", "Alaska", "AKST9AKDT,M3.2.0,M11.1.0"},
	{"Pacific/Honolulu", "Hawái", "HST10"},
	{"Europe/London", "Reino Unido (Londres)", "GMT0BST,M3.5.0/1,M10.5.0"},
	{"Europe/Lisbon", "Portugal (Lisboa)", "WET0WEST,M3.5.0/1,M10.5.0"},
	{"Europe/Madrid", "España (Madrid)", "CET-1CEST,M3.5.0,M10.5.0/3"},
	{"Europe/Paris", "Francia (París)", "CET-1CEST,M3.5.0,M10.5.0/3"},
	{"Europe/Berlin", "Alemania (Berlín)", "CET-1CEST,M3.5.0,M10.5.0/3"},
	{"Europe/Moscow", "Rusia (Moscú)", "MSK-3"},
	{"Europe/Istanbul", "Turquía (Estambul)", "<+03>-3"},
	{"Africa/Johannesburg", "Sudáfrica", "SAST-2"},
	{"Asia/Dubai", "Emiratos Árabes", "<+04>-4"},
	{"Asia/Kolkata", "India", "IST-5:30"},
	{"Asia/Bangkok", "Tailandia", "<+07>-7"},
	{"Asia/Shanghai", "China", "CST-8"},
	{"Asia/Tokyo", "Japón", "JST-9"},
	{"Asia/Seoul", "Corea del Sur", "KST-9"},
	{"Australia/Sydney", "Australia (Sídney)", "AEST-10AEDT,M10.1.0,M4.1.0/3"},
	{"Pacific/Auckland", "Nueva Zelanda", "NZST-12NZDT,M9.5.0,M4.1.0/3"},
}

// Prefs is system_prefs.json. A missing or broken file means UTC, 24 hours, no NTP run yet.
type Prefs struct {
	TZ        string `json:"tz,omitempty"`     // zone id; "" = UTC
	Format    string `json:"format,omitempty"` // "24" (default) or "12"
	NTPLastOK string `json:"ntp_last_ok,omitempty"`
	NTPState  string `json:"ntp_state,omitempty"`
}

// FindZone returns the zone with this id.
func FindZone(id string) (Zone, bool) {
	for _, z := range Zones {
		if z.ID == id {
			return z, true
		}
	}
	return Zone{}, false
}

func (s *Sys) prefsPath() string { return filepath.Join(s.StateDir(), PrefsFile) }

// LoadPrefs reads the file with defaults for anything missing or wrong (an old or damaged file never fails).
func (s *Sys) LoadPrefs() Prefs {
	var p Prefs
	if b, err := os.ReadFile(s.prefsPath()); err == nil {
		_ = json.Unmarshal(b, &p)
	}
	if _, ok := FindZone(p.TZ); !ok {
		p.TZ = "UTC"
	}
	if p.Format != "12" {
		p.Format = "24"
	}
	return p
}

// savePrefs writes the file atomically (temp file in the same folder, then rename).
func (s *Sys) savePrefs(p Prefs) error {
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.StateDir(), 0o755); err != nil {
		return err
	}
	tmp := s.prefsPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.prefsPath())
}

// TimeInfo is the answer of sys_time_get.
type TimeInfo struct {
	TZ      string    `json:"tz"`
	TZLabel string    `json:"tz_label"`
	TZPOSIX string    `json:"tz_posix"`
	Format  string    `json:"format"`
	Now     string    `json:"now"` // UTC, RFC 3339 (the TV shows local time itself, with TZ)
	NTP     NTPInfo   `json:"ntp"`
	Zones   []ZoneOut `json:"zones"`
}

// NTPInfo: State is never, ok, failed, no_network, not_available or running.
type NTPInfo struct {
	LastOK string `json:"last_ok"`
	State  string `json:"state"`
}

// ZoneOut is a zone as the TV sees it.
type ZoneOut struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// TimeGet reads the clock settings.
func (s *Sys) TimeGet() TimeInfo {
	s.mu.Lock()
	p := s.LoadPrefs()
	running := s.syncing
	s.mu.Unlock()
	z, _ := FindZone(p.TZ)
	ti := TimeInfo{
		TZ: z.ID, TZLabel: z.Label, TZPOSIX: z.POSIX, Format: p.Format,
		Now: s.now().UTC().Format(time.RFC3339),
		NTP: NTPInfo{LastOK: p.NTPLastOK, State: p.NTPState},
	}
	if ti.NTP.State == "" {
		ti.NTP.State = "never"
	}
	if running {
		ti.NTP.State = "running"
	}
	for _, z := range Zones {
		ti.Zones = append(ti.Zones, ZoneOut{ID: z.ID, Label: z.Label})
	}
	return ti
}

// TimeSet saves and applies the zone and/or the 12/24 format. Empty arguments are left as they are.
// Errors: invalid_tz, invalid_format, nothing_to_set.
func (s *Sys) TimeSet(tz, format string) (TimeInfo, error) {
	tz, format = strings.TrimSpace(tz), strings.TrimSpace(format)
	if tz == "" && format == "" {
		return s.TimeGet(), errors.New("nothing_to_set")
	}
	if tz != "" {
		if _, ok := FindZone(tz); !ok {
			return s.TimeGet(), errors.New("invalid_tz")
		}
	}
	if format != "" && format != "12" && format != "24" {
		return s.TimeGet(), errors.New("invalid_format")
	}
	s.mu.Lock()
	p := s.LoadPrefs()
	if tz != "" {
		p.TZ = tz
	}
	if format != "" {
		p.Format = format
	}
	err := s.savePrefs(p)
	s.mu.Unlock()
	if err != nil {
		return s.TimeGet(), err
	}
	if tz != "" {
		s.ApplyTZ() // best effort: a failure here leaves the choice saved and is tried again at start
	}
	return s.TimeGet(), nil
}

// ApplyTZ makes the saved zone live: TZ in aegisd's own environment (so the programs it starts inherit it),
// a copy at <state folder>/TZ that the TV can read without root, and /etc/TZ (copied with sudo when needed).
func (s *Sys) ApplyTZ() error {
	z, _ := FindZone(s.LoadPrefs().TZ)
	_ = os.Setenv("TZ", z.POSIX)
	text := []byte(z.POSIX + "\n")
	if err := os.MkdirAll(s.StateDir(), 0o755); err != nil {
		return err
	}
	mine := filepath.Join(s.StateDir(), "TZ")
	if err := os.WriteFile(mine, text, 0o644); err != nil {
		return err
	}
	etc := filepath.Join(s.EtcDir, "TZ")
	if err := os.WriteFile(etc, text, 0o644); err != nil {
		if _, e2 := s.priv(5*time.Second, "cp", mine, etc); e2 != nil {
			return e2
		}
	}
	return nil
}
