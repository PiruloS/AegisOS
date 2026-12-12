package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// Wave 5, accessibility: three TV display choices that the TV reads from status.access and changes with
// set_access. They live in their own file next to state.json (the state package is not part of this wave). The USB backup saves it (backup_cmds.go).


// AccessPrefs is what status.access carries.
type AccessPrefs struct {
	// SafePct is the margin kept free around the picture, in percent of the screen (0, 3, 5, 7 or 10).
	SafePct int `json:"safe_pct"`
	// HighContrast draws black panels, white text and white borders.
	HighContrast bool `json:"high_contrast"`
	// ThickFocus draws the selected item with a thick border.
	ThickFocus bool `json:"thick_focus"`
}

// DefaultAccess is what a TV without the file gets: 5 % safe margin, thick focus, normal contrast.
func DefaultAccess() AccessPrefs { return AccessPrefs{SafePct: 5, ThickFocus: true} }

var accessMu sync.Mutex

func accessPath(statePath string) string {
	return filepath.Join(filepath.Dir(statePath), "access.json")
}

// validSafePct accepts only the values the TV offers.
func validSafePct(v int) bool {
	switch v {
	case 0, 3, 5, 7, 10:
		return true
	}
	return false
}

// LoadAccess reads the file. A missing, broken or out-of-range file gives the defaults (a bad value never reaches the TV).
func LoadAccess(statePath string) AccessPrefs {
	a := DefaultAccess()
	b, err := os.ReadFile(accessPath(statePath))
	if err != nil {
		return a
	}
	var f struct {
		SafePct      *int  `json:"safe_pct"`
		HighContrast *bool `json:"high_contrast"`
		ThickFocus   *bool `json:"thick_focus"`
	}
	if json.Unmarshal(b, &f) != nil {
		return a
	}
	if f.SafePct != nil && validSafePct(*f.SafePct) {
		a.SafePct = *f.SafePct
	}
	if f.HighContrast != nil {
		a.HighContrast = *f.HighContrast
	}
	if f.ThickFocus != nil {
		a.ThickFocus = *f.ThickFocus
	}
	return a
}

// SetAccess changes the given fields (nil = keep), saves the file and returns the result. An invalid
// safe_pct is an error and changes nothing.
func SetAccess(statePath string, safePct *int, contrast, thick *bool) (AccessPrefs, string) {
	accessMu.Lock()
	defer accessMu.Unlock()
	a := LoadAccess(statePath)
	if safePct != nil {
		if !validSafePct(*safePct) {
			return a, "safe_pct_invalid"
		}
		a.SafePct = *safePct
	}
	if contrast != nil {
		a.HighContrast = *contrast
	}
	if thick != nil {
		a.ThickFocus = *thick
	}
	b, _ := json.MarshalIndent(a, "", "  ")
	p := accessPath(statePath)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return a, "access_not_saved"
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return a, "access_not_saved"
	}
	return a, ""
}
