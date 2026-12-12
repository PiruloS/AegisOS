package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func ptrI(v int) *int   { return &v }
func ptrB(v bool) *bool { return &v }

// W5: defaults, a saved change, a bad value, and a broken file.
func TestAccessPrefs(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "state.json")
	if a := LoadAccess(sp); a.SafePct != 5 || a.HighContrast || !a.ThickFocus {
		t.Fatalf("defaults: %+v", a)
	}
	a, e := SetAccess(sp, ptrI(7), ptrB(true), nil)
	if e != "" || a.SafePct != 7 || !a.HighContrast || !a.ThickFocus {
		t.Fatalf("set: %+v %q", a, e)
	}
	if b := LoadAccess(sp); b != a {
		t.Fatalf("not saved: %+v vs %+v", b, a)
	}
	if _, e := SetAccess(sp, ptrI(4), nil, nil); e != "safe_pct_invalid" {
		t.Fatalf("bad value: %q", e)
	}
	if b := LoadAccess(sp); b.SafePct != 7 {
		t.Fatalf("a bad value changed the file: %+v", b)
	}
	if err := os.WriteFile(accessPath(sp), []byte(`{"safe_pct": 99, "high_contrast": true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if b := LoadAccess(sp); b.SafePct != 5 || !b.HighContrast {
		t.Fatalf("out of range value must fall back: %+v", b)
	}
	if err := os.WriteFile(accessPath(sp), []byte(`{broken`), 0o644); err != nil {
		t.Fatal(err)
	}
	if b := LoadAccess(sp); b != DefaultAccess() {
		t.Fatalf("broken file: %+v", b)
	}
}

// W5: the socket command and the status block.
func TestSetAccessCommandAndStatus(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "state.json")
	raw := handleLine(`{"cmd":"set_access","safe_pct":10,"thick_focus":false}`, sp, nil, false, nil, nil, nil, nil, nil)
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m["ok"] != true {
		t.Fatalf("set_access: %s", raw)
	}
	acc, _ := m["access"].(map[string]any)
	if acc["safe_pct"] != float64(10) || acc["thick_focus"] != false {
		t.Fatalf("access: %v", acc)
	}
	raw = handleLine(`{"cmd":"set_access","safe_pct":4}`, sp, nil, false, nil, nil, nil, nil, nil)
	_ = json.Unmarshal(raw, &m)
	if m["ok"] != false || m["error"] != "safe_pct_invalid" {
		t.Fatalf("bad value: %s", raw)
	}
	raw = handleLine(`{"cmd":"status"}`, sp, nil, false, nil, nil, nil, nil, nil)
	m = nil
	_ = json.Unmarshal(raw, &m)
	acc, _ = m["access"].(map[string]any)
	if acc["safe_pct"] != float64(10) {
		t.Fatalf("status.access: %s", raw)
	}
}
