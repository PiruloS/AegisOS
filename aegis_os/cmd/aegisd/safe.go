package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"time"
)

// crashLogPath is where a recovered panic leaves its stack. Tests point it elsewhere.
var crashLogPath = "/home/tc/.aegis/crash.log"

var crashMu sync.Mutex

// logPanic appends the panic value and the stack to crash.log (falls back to the temp folder).
func logPanic(where string, v any) {
	crashMu.Lock()
	defer crashMu.Unlock()
	line := fmt.Sprintf("%s panic in %s: %v\n%s\n", time.Now().Format(time.RFC3339), where, v, debug.Stack())
	for _, p := range []string{crashLogPath, filepath.Join(os.TempDir(), "aegis_crash.log")} {
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			continue
		}
		_, _ = f.WriteString(line)
		_ = f.Close()
		return
	}
}

// recoverTo is meant for `defer recoverTo("name")` at the top of a goroutine.
func recoverTo(where string) {
	if v := recover(); v != nil {
		logPanic(where, v)
	}
}

// safeHandleLine runs handleLine; a panic becomes {ok:false,error:"internal"} and the service keeps going.
func safeHandleLine(line string, run func(string) []byte) (out []byte) {
	defer func() {
		if v := recover(); v != nil {
			logPanic("handleLine", v)
			out = marshalLine(StatusResponse{OK: false, Error: "internal"})
		}
	}()
	return run(line)
}
