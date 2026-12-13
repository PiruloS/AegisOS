package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSafeHandleLineRecovers(t *testing.T) {
	old := crashLogPath
	crashLogPath = filepath.Join(t.TempDir(), "crash.log")
	defer func() { crashLogPath = old }()
	out := safeHandleLine("x", func(string) []byte { panic("boom") })
	if !strings.Contains(string(out), `"error":"internal"`) {
		t.Fatalf("unexpected reply: %s", out)
	}
	b, err := os.ReadFile(crashLogPath)
	if err != nil || !strings.Contains(string(b), "boom") || !strings.Contains(string(b), "goroutine") {
		t.Fatalf("crash.log missing stack: %v %q", err, b)
	}
	// a normal call still passes through
	if string(safeHandleLine("x", func(string) []byte { return []byte("ok") })) != "ok" {
		t.Fatal("pass-through broken")
	}
}

func TestRecoverToSwallows(t *testing.T) {
	old := crashLogPath
	crashLogPath = filepath.Join(t.TempDir(), "crash.log")
	defer func() { crashLogPath = old }()
	done := make(chan struct{})
	go func() { defer close(done); defer recoverTo("t"); panic("x") }()
	<-done
}
