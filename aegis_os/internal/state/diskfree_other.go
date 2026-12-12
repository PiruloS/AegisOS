//go:build !linux

package state

import "errors"

// freeBytesOS cannot tell on this system (Aegis runs on Linux; this keeps tests building elsewhere).
func freeBytesOS(path string) (uint64, error) {
	return 0, errors.New("free_space_unknown")
}

// sameDisk: without a way to tell, treat everything as one disk (the safe side: both sizes are added).
func sameDisk(a, b string) bool { return true }
