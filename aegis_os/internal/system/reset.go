package system

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"aegis/internal/state"
)

// settingsFiles are the files of the state folder that hold choices (not data). They are copied, then removed.
var settingsFiles = []string{"pads.json", "access.json", "retro_prefs.json", PrefsFile}

// settingsDirs are folders of choices inside the state folder (button remaps per game).
var settingsDirs = []string{"remaps"}

const keepResetCopies = 3

// ResetResult says where the copy went. The TV must be restarted to read the new values.
type ResetResult struct {
	BackupDir string `json:"backup_dir"`
	Restart   bool   `json:"restart"`
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		rel, _ := filepath.Rel(src, p)
		return copyFile(p, filepath.Join(dst, rel))
	})
}

// ResetSettings sets the choices back to factory values after confirm == "RESET".
// It keeps what the user made: favorites, recent games, the apps they added, the boot counter, the Wi-Fi
// networks, ROMs, saves and backups. First it copies state.json and the settings files to
// <state folder>/reset_backup/<time>/ (the last 3 copies are kept); undo = copy those files back and restart.
// Errors: confirm_required, backup_failed.
func (s *Sys) ResetSettings(confirm string) (ResetResult, error) {
	if confirm != "RESET" {
		return ResetResult{}, errors.New("confirm_required")
	}
	sd := s.StateDir()
	root := filepath.Join(sd, "reset_backup")
	dir := filepath.Join(root, s.now().UTC().Format("20060102-150405"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ResetResult{}, errors.New("backup_failed")
	}
	cur := state.Load(s.StatePath)
	if _, err := os.Stat(s.StatePath); err == nil {
		if err := copyFile(s.StatePath, filepath.Join(dir, filepath.Base(s.StatePath))); err != nil {
			return ResetResult{}, errors.New("backup_failed")
		}
	}
	for _, n := range settingsFiles {
		if _, err := os.Stat(filepath.Join(sd, n)); err == nil {
			if err := copyFile(filepath.Join(sd, n), filepath.Join(dir, n)); err != nil {
				return ResetResult{}, errors.New("backup_failed")
			}
		}
	}
	for _, n := range settingsDirs {
		if err := copyTree(filepath.Join(sd, n), filepath.Join(dir, n)); err != nil {
			return ResetResult{}, errors.New("backup_failed")
		}
	}

	// The copy is safe: now remove the choices and write a state with only the kept parts.
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range settingsFiles {
		_ = os.Remove(filepath.Join(sd, n))
	}
	for _, n := range settingsDirs {
		_ = os.RemoveAll(filepath.Join(sd, n))
	}
	_ = os.Remove(s.StatePath)
	fresh := state.Load(s.StatePath) // no file: factory values
	fresh.Boots, fresh.LastBoot, fresh.Restored = cur.Boots, cur.LastBoot, cur.Restored
	fresh.Favorites, fresh.RecentGames, fresh.CustomApps = cur.Favorites, cur.RecentGames, cur.CustomApps
	if err := state.SaveAtomic(fresh, s.StatePath); err != nil {
		return ResetResult{BackupDir: dir}, err
	}
	pruneResetCopies(root)
	_ = s.ApplyTZ() // back to UTC
	return ResetResult{BackupDir: dir, Restart: true}, nil
}

func pruneResetCopies(root string) {
	ents, err := os.ReadDir(root)
	if err != nil {
		return
	}
	var names []string
	for _, e := range ents {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names) // the names are times, so oldest first
	for len(names) > keepResetCopies {
		_ = os.RemoveAll(filepath.Join(root, names[0]))
		names = names[1:]
	}
}
