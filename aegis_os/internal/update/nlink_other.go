//go:build !linux

package update

import "os"

func isLinked(os.FileInfo) bool { return false }
