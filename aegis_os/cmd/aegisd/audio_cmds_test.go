package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aegis/internal/hardware"
)

// 0.9.1: the five input commands keep their names and error codes (no microphone on the test machine).
func TestAudioInputCommandsNoHardware(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "aegis", "state.json")
	if err := os.MkdirAll(filepath.Dir(sp), 0o755); err != nil {
		t.Fatal(err)
	}
	if m := call(t, audioCommand(`{"cmd":"audio_sources"}`, sp, nil)); m["ok"] != false || m["error"] != "hw_disabled" {
		t.Fatalf("no service: %v", m)
	}
	hw := hardware.NewService(filepath.Dir(sp))
	hw.Runner = noToolRunner{}
	m := call(t, audioCommand(`{"cmd":"audio_sources"}`, sp, hw))
	in, _ := m["audio_in"].(map[string]any)
	if m["ok"] != true || in["available"] != false {
		t.Fatalf("no mic must answer available:false, got %v", m)
	}
	for line, want := range map[string]string{
		`{"cmd":"audio_source_set","id":"x"}`:       "no_source",
		`{"cmd":"audio_input_volume","percent":50}`: "no_source",
		`{"cmd":"audio_input_volume"}`:              "bad_percent",
		`{"cmd":"audio_input_mute"}`:                "mute_required",
		`{"cmd":"audio_input_mute","mute":true}`:    "no_source",
		`{"cmd":"audio_input_test"}`:                "no_source",
	} {
		if m := call(t, audioCommand(line, sp, hw)); m["ok"] != false || m["error"] != want {
			t.Fatalf("%s: want %s, got %v", line, want, m)
		}
	}
}

// noToolRunner is a machine with no sound tools at all.
type noToolRunner struct{}

func (noToolRunner) LookPath(string) (string, error) { return "", os.ErrNotExist }
func (noToolRunner) Run(time.Duration, string, ...string) (string, error) {
	return "", os.ErrNotExist
}
func (noToolRunner) RunStdin(time.Duration, string, string, ...string) (string, error) {
	return "", os.ErrNotExist
}
func (noToolRunner) ReadFile(string) (string, error)             { return "", os.ErrNotExist }
func (noToolRunner) WriteFile(string, []byte, fs.FileMode) error { return nil }
func (noToolRunner) Glob(string) ([]string, error)               { return nil, nil }
