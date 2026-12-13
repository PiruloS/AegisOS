package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"aegis/internal/apps"
)

// W6: apps_add_streaming installs the 14 templates (7 in W6, 7 more in R2) once; status carries apps (list) and no launch error yet.
func TestAppsAddStreamingCmd(t *testing.T) {
	dir := t.TempDir()
	sp := filepath.Join(dir, "state.json")
	l := apps.NewLauncher(dir)
	run := func(line string) map[string]any {
		out := handleLine(line, sp, nil, false, nil, nil, l, nil, nil)
		var m map[string]any
		if err := json.Unmarshal(out, &m); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
		return m
	}
	m := run(`{"cmd":"apps_add_streaming"}`)
	if m["ok"] != true {
		t.Fatalf("not ok: %v", m)
	}
	if got, _ := m["added"].([]any); len(got) != 14 {
		t.Fatalf("added=%v", m["added"])
	}
	m = run(`{"cmd":"apps_add_streaming"}`)
	if m["ok"] != true || m["added"] != nil {
		t.Fatalf("second run must add nothing: %v", m)
	}
	n := 0
	for _, a := range m["apps"].([]any) {
		if id, _ := a.(map[string]any)["id"].(string); len(id) > 7 && id[:7] == "stream_" {
			n++
		}
	}
	if n != 14 {
		t.Fatalf("catalog has %d stream apps", n)
	}
	s := run(`{"cmd":"status"}`)
	if _, ok := s["app_launch_error"]; ok {
		t.Fatalf("no error yet, key must be absent")
	}
	if _, ok := s["apps"].([]any); !ok {
		t.Fatalf("apps must stay a list")
	}
}

// W6: a published launch error appears under app_launch_error with seq, title, msg and the English texts.
func TestStatusCarriesAppLaunchError(t *testing.T) {
	b, _ := json.Marshal(StatusResponse{AppLaunchError: &apps.LaunchError{Seq: 5, Code: apps.LaunchBrowserExited, Title: "t", Msg: "m", TitleEN: "te", MsgEN: "me"}})
	var m map[string]map[string]any
	_ = json.Unmarshal(b, &m)
	e := m["app_launch_error"]
	if e["seq"] != float64(5) || e["code"] != "browser_exited" || e["title_en"] != "te" || e["msg_en"] != "me" {
		t.Fatalf("%v", e)
	}
}
