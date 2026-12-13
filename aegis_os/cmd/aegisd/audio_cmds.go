package main

// 0.9.1 commands, sound input (see docs/bigupdate/audio_io_091.md). One JSON line in, one JSON line out.
//
//	audio_sources                    list inputs (never opens the microphone)  -> audio_in
//	audio_source_set {id}            choose the input and save it              -> audio_in
//	audio_input_volume {percent}     0 to 100 on the active input              -> audio_in
//	audio_input_mute {mute}          silence / restore (not saved)             -> audio_in
//	audio_input_test                 records 3 s IN MEMORY, answers test:{levels[30],peak,heard}
//
// Answer: {ok, cmd, version, phase, error?, audio_in:{available,backend,active_id,active_label,volume_pct,muted,sources[]}}.
// Errors: hw_disabled, no_source, unknown_source, busy, bad_percent, mute_required, not_available.

import (
	"encoding/json"
	"strings"

	"aegis/internal/hardware"
	"aegis/internal/state"
)

type audioInReq struct {
	Cmd     string `json:"cmd"`
	ID      string `json:"id"`
	Percent *int   `json:"percent"`
	Mute    *bool  `json:"mute"`
}

func audioCommand(line, statePath string, hw *hardware.Service) []byte {
	var req audioInReq
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &req); err != nil {
		return marshalLine(map[string]any{"ok": false, "error": "invalid json"})
	}
	resp := map[string]any{"cmd": req.Cmd, "version": Version, "phase": Phase}
	if hw == nil {
		resp["ok"], resp["error"] = false, "hw_disabled"
		return marshalLine(resp)
	}
	var st hardware.AudioInStatus
	var err error
	switch req.Cmd {
	case "audio_sources":
		st = hw.AudioInInfo(statePath)
	case "audio_source_set":
		st, err = hw.SelectAudioSource(req.ID, statePath)
	case "audio_input_volume":
		if req.Percent == nil {
			st, err = hw.AudioInInfo(statePath), hardware.ErrBadPercent
		} else {
			st, err = hw.SetInputVolume(*req.Percent, statePath)
		}
	case "audio_input_mute":
		if req.Mute == nil {
			st, err = hw.AudioInInfo(statePath), errMuteRequired
		} else {
			st, err = hw.SetInputMute(*req.Mute, statePath)
		}
	case "audio_input_test":
		st = hw.AudioInInfo(statePath)
		var r hardware.MicTestResult
		if r, err = hw.MicTest(statePath); err == nil {
			resp["test"] = r
		}
	}
	if err == nil && (req.Cmd == "audio_source_set" || req.Cmd == "audio_input_volume") {
		state.RequestBackup()
	}
	resp["audio_in"] = st
	resp["ok"] = err == nil
	if err != nil {
		resp["error"] = audioErrCode(err)
	}
	return marshalLine(resp)
}

var errMuteRequired = &audioErr{"mute_required"}

type audioErr struct{ code string }

func (e *audioErr) Error() string { return e.code }

// audioErrCode keeps the short codes; anything else is shown as a tool error.
func audioErrCode(err error) string {
	if err == hardware.ErrNotAvailable {
		return "not_available"
	}
	return err.Error()
}
