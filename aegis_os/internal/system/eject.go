package system

import (
	"errors"
	"path/filepath"
	"strings"
	"time"
)

// Eject unmounts a USB drive safely. Only a mount that is in vols and marked removable is touched; the text
// that comes from the caller is only compared, never passed to the program.
// Errors: invalid_mount, not_found, not_removable, busy (a backup or import runs, or the drive is in use),
// eject_failed.
func (s *Sys) Eject(mount string, vols []VolumeIn, busy func() string) error {
	mount = strings.TrimSpace(mount)
	if mount == "" || strings.ContainsAny(mount, "\r\n\x00") {
		return errors.New("invalid_mount")
	}
	clean := filepath.Clean(mount)
	var target *VolumeIn
	for i := range vols {
		if filepath.Clean(vols[i].Mount) == clean {
			target = &vols[i]
			break
		}
	}
	if target == nil {
		return errors.New("not_found")
	}
	if !target.Removable {
		return errors.New("not_removable")
	}
	if busy != nil && busy() != "" {
		return errors.New("busy")
	}
	if sync, err := s.Run.LookPath("sync"); err == nil {
		_, _ = s.Run.Run(20*time.Second, sync)
	}
	out, err := s.priv(15*time.Second, "umount", target.Mount)
	if err != nil {
		if strings.Contains(strings.ToLower(out), "busy") {
			return errors.New("busy")
		}
		return errors.New("eject_failed")
	}
	return nil
}
