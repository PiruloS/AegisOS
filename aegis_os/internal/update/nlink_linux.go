//go:build linux

package update

import (
	"os"
	"syscall"
)

// isLinked: the file has more than one hard link (a .tcz shared with the active space). Deleting it frees no space.
func isLinked(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Nlink > 1
}
