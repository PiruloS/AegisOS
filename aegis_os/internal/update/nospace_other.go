//go:build !linux

package update

func isNoSpace(error) bool { return false }
