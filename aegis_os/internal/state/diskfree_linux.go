//go:build linux

package state

import (
	"path/filepath"
	"syscall"
)

// freeBytesOS returns the space a normal user can still write on the disk that holds path.
func freeBytesOS(path string) (uint64, error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return 0, err
	}
	return uint64(s.Bavail) * uint64(s.Bsize), nil
}

// sameDisk tells whether two paths (or the nearest folders above them that exist) are on the same device.
func sameDisk(a, b string) bool {
	da, ok1 := devOf(a)
	db, ok2 := devOf(b)
	return ok1 && ok2 && da == db
}

func devOf(p string) (uint64, bool) {
	for {
		var s syscall.Stat_t
		if err := syscall.Stat(p, &s); err == nil {
			return uint64(s.Dev), true
		}
		up := filepath.Dir(p)
		if up == p {
			return 0, false
		}
		p = up
	}
}
