//go:build !linux

package system

// statfsMB cannot tell on this system (Aegis runs on Linux; this keeps tests building elsewhere).
func statfsMB(path string) (total, free int64) { return 0, 0 }
