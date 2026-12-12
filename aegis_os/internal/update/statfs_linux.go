//go:build linux

package update

import "syscall"

// DiskFree devuelve los bytes libres para un usuario normal en la carpeta dada.
func DiskFree(path string) (uint64, error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return 0, err
	}
	return uint64(s.Bavail) * uint64(s.Bsize), nil
}
