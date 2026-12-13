package main

// Wave 7 commands, game side (see docs/handover/w7_go.md). Each one is one JSON line in, one JSON line out:
//
//	retro_prefs_get    {system?, file?}                         the layers and the value each setting has for that game
//	retro_pref_set     {scope, system?, file?, key, value}      value null/missing removes the choice (the layer above shows)
//	retro_prefs_reset  {scope, system?, file?}                  removes a whole layer
//	retro_caps         {system?}                                the settings that apply to that console
//	remap_save         {scope, system?, file?, player?, mapping} mapping: {"a":"b","x":"none"}; player 1..4 (default 1)
//	remap_clear        {scope, system?, file?, player?}         player 0 or missing: the whole layer
//
// scope is "global", "system" or "game". Errors are short codes in "error": invalid_scope, invalid_system,
// invalid_file, invalid_key, invalid_value, invalid_mapping, invalid_player.

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"aegis/internal/arcade"
	"aegis/internal/state"
)

type retroReq struct {
	Cmd     string            `json:"cmd"`
	Scope   string            `json:"scope"`
	System  string            `json:"system"`
	File    string            `json:"file"`
	Key     string            `json:"key"`
	Value   any               `json:"value"`
	Player  int               `json:"player"`
	Mapping map[string]string `json:"mapping"`
}

// RetroResponse is the answer of the retro and remap commands.
type RetroResponse struct {
	OK      bool                    `json:"ok"`
	Cmd     string                  `json:"cmd"`
	Version string                  `json:"version"`
	Phase   int                     `json:"phase"`
	Error   string                  `json:"error,omitempty"`
	Prefs   *arcade.PrefsView       `json:"prefs,omitempty"`
	Caps    []arcade.PrefCap        `json:"caps,omitempty"`
	Remap   map[string]arcade.Remap `json:"remap,omitempty"` // layers of the asked game: global, system, game
}

func retroPrefsPath(statePath string) string {
	return filepath.Join(filepath.Dir(statePath), "retro_prefs.json")
}
func remapsDir(statePath string) string { return filepath.Join(filepath.Dir(statePath), "remaps") }

// initRetro points the launcher at the prefs file and the remap folder.
func initRetro(statePath string, l *arcade.Launcher) {
	if l == nil {
		return
	}
	l.PrefsPath = retroPrefsPath(statePath)
	l.RemapDir = remapsDir(statePath)
}

func retroCommand(line, statePath string, l *arcade.Launcher) []byte {
	var req retroReq
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &req); err != nil {
		return marshalLine(RetroResponse{OK: false, Error: "invalid json"})
	}
	resp := RetroResponse{Cmd: req.Cmd, Version: Version, Phase: Phase}
	ps := &arcade.PrefStore{Path: retroPrefsPath(statePath)}
	rs := &arcade.RemapStore{Dir: remapsDir(statePath)}
	sys := strings.ToLower(strings.TrimSpace(req.System))
	var err error
	changed := false
	switch req.Cmd {
	case "retro_prefs_get":
	case "retro_pref_set":
		if req.Value != nil {
			if _, e := arcade.NormalizePrefValue(req.Key, req.Value); e != nil {
				err = e
				break
			}
		}
		err = ps.Set(req.Scope, sys, req.File, req.Key, req.Value)
		changed = err == nil
	case "retro_prefs_reset":
		err = ps.Reset(req.Scope, sys, req.File)
		changed = err == nil
	case "retro_caps":
		resp.Caps, err = arcade.PrefCaps(sys, l.HasRealGPU())
	case "remap_save":
		pl := req.Player
		if pl == 0 {
			pl = 1
		}
		err = rs.Save(req.Scope, sys, req.File, pl, req.Mapping)
		changed = err == nil
	case "remap_clear":
		err = rs.Clear(req.Scope, sys, req.File, req.Player)
		changed = err == nil
	}
	if err != nil {
		resp.Error = err.Error()
		return marshalLine(resp)
	}
	if req.Cmd != "retro_caps" {
		// An unknown system or file in a plain "get" is not an error: it just shows the global layer.
		v := ps.Load().View(sys, req.File)
		resp.Prefs = &v
		resp.Remap = map[string]arcade.Remap{}
		for _, sc := range []string{arcade.ScopeGlobal, arcade.ScopeSystem, arcade.ScopeGame} {
			if r, e := rs.Get(sc, sys, req.File); e == nil {
				resp.Remap[sc] = r
			}
		}
	}
	if changed {
		state.RequestBackup()
	}
	resp.OK = true
	return marshalLine(resp)
}

// UIPrefResponse is the answer of ui_pref_set.
type UIPrefResponse struct {
	OK      bool        `json:"ok"`
	Cmd     string      `json:"cmd"`
	Version string      `json:"version"`
	Phase   int         `json:"phase"`
	Error   string      `json:"error,omitempty"`
	State   state.State `json:"state"`
}

// uiPrefCommand answers ui_pref_set {key, value}. Only key "overscan" exists: value 0 to 15 (percent of safe margin
// on each side; state.json "ui_overscan"). The TV reads it from state and keeps its content inside the margin.
func uiPrefCommand(line, statePath string) []byte {
	var req struct {
		Key   string `json:"key"`
		Value any    `json:"value"`
	}
	resp := UIPrefResponse{Cmd: "ui_pref_set", Version: Version, Phase: Phase}
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &req); err != nil {
		resp.Error = "invalid json"
		return marshalLine(resp)
	}
	if req.Key != "overscan" {
		resp.Error = "invalid_key"
		return marshalLine(resp)
	}
	f, ok := req.Value.(float64)
	if !ok || f != float64(int(f)) {
		resp.Error = "invalid_value"
		return marshalLine(resp)
	}
	st, err := state.SetUIOverscan(statePath, int(f))
	resp.State = st
	if err != nil {
		resp.Error = err.Error()
		return marshalLine(resp)
	}
	state.RequestBackup()
	resp.OK = true
	return marshalLine(resp)
}
