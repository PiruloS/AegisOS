package system

import (
	"io/fs"
	"path/filepath"
	"time"
)

// VolumeIn is a disk or USB drive found by the arcade package (aegisd passes them in, so this package does not
// depend on it).
type VolumeIn struct {
	Mount     string
	Label     string
	Removable bool
}

// Volume is one line of the storage screen.
type Volume struct {
	Mount     string `json:"mount"`
	Label     string `json:"label"`
	TotalMB   int64  `json:"total_mb"`
	FreeMB    int64  `json:"free_mb"`
	Removable bool   `json:"removable"`
}

// Usage says how much room the user's things take.
type Usage struct {
	GamesMB   int64 `json:"games_mb"`
	SavesMB   int64 `json:"saves_mb"`
	BackupsMB int64 `json:"backups_mb"`
	AppsMB    int64 `json:"apps_mb"`
}

// UsageDirs are the folders counted in Usage. Empty or missing folders count 0.
type UsageDirs struct{ Games, Saves, Backups, Apps string }

// dirSizeLimit stops the walk of a very large folder.
// shortcut: counts at most 300000 files and 3 s per folder; the size is then a lower bound. Upgrade if a
// library of that size is ever real.
const (
	dirSizeMaxFiles = 300000
	dirSizeMaxTime  = 3 * time.Second
)

// DirSizeMB adds the size of the regular files under dir, in MB rounded up. Links are not followed.
func DirSizeMB(dir string) int64 {
	if dir == "" {
		return 0
	}
	var total int64
	n := 0
	deadline := time.Now().Add(dirSizeMaxTime)
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if n++; n > dirSizeMaxFiles || time.Now().After(deadline) {
			return filepath.SkipAll
		}
		if d.Type().IsRegular() {
			if info, e := d.Info(); e == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return (total + 1<<20 - 1) >> 20
}

// Storage lists the volumes with their sizes and counts the user's folders.
func (s *Sys) Storage(in []VolumeIn, dirs UsageDirs) ([]Volume, Usage) {
	vols := make([]Volume, 0, len(in))
	for _, v := range in {
		total, free := statfsMB(v.Mount)
		vols = append(vols, Volume{Mount: v.Mount, Label: v.Label, TotalMB: total, FreeMB: free, Removable: v.Removable})
	}
	return vols, Usage{
		GamesMB: DirSizeMB(dirs.Games), SavesMB: DirSizeMB(dirs.Saves),
		BackupsMB: DirSizeMB(dirs.Backups), AppsMB: DirSizeMB(dirs.Apps),
	}
}
