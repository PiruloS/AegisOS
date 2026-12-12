//go:build linux

package system

import "syscall"

// statfsMB returns total and free space (for a normal user) in MB; zeros when the path cannot be read.
func statfsMB(path string) (total, free int64) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return 0, 0
	}
	bs := int64(s.Bsize)
	return int64(s.Blocks) * bs >> 20, int64(s.Bavail) * bs >> 20
}
