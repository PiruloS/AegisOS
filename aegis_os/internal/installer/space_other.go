//go:build !linux

package installer

import "math"

// freeBytes: the installer only runs on Linux; elsewhere (tests) report "plenty".
func freeBytes(dir string) (uint64, error) { return math.MaxUint64, nil }
