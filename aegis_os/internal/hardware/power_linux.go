//go:build linux

package hardware

import "os"

func isRoot() bool { return os.Geteuid() == 0 }
