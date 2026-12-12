//go:build !linux

package hardware

func isRoot() bool { return false }
