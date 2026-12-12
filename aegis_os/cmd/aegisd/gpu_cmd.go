package main

import (
	"fmt"
	"os"

	"aegis/internal/gpu"
)

// runGPUDetect: `aegisd gpu-detect` prints shell lines for boot; `aegisd gpu-detect --report` prints the diagnostic text.
func runGPUDetect(args []string) {
	info := gpu.Detect("/sys")
	if len(args) > 0 && args[0] == "--report" {
		// The real Xorg log is /var/log/Xorg.0.log; /tmp/xorg.log only has what Xorg prints on screen.
		xlog, err := os.ReadFile("/var/log/Xorg.0.log")
		if err != nil || len(xlog) == 0 {
			xlog, _ = os.ReadFile("/tmp/xorg.log")
		}
		dm, _ := os.ReadFile("/tmp/aegis_dmesg_gpu.txt")
		fmt.Print(gpu.Report(info, string(xlog), string(dm)))
		return
	}
	fmt.Print(info.ShellVars())
}
