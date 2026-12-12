package main

import (
	"os"

	"aegis/internal/system"
)

// installedSystem reports true only when /proc/cmdline can be read and says this is NOT the live media
// (0.8.1: the installer does nothing on an installed system). shortcut: an unreadable cmdline counts as live.
func installedSystem() bool {
	b, err := os.ReadFile("/proc/cmdline")
	if err != nil {
		return false
	}
	live, _ := system.ParseCmdline(string(b))
	return !live
}
