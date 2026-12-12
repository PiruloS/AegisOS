package main

// Wave 7 commands, energy side (see docs/handover/w7_go.md):
//
//	power_caps                    what this machine can do: {governor, governors, cec, suspend, rtc_wake, is_root, wol}
//	power_set   {key, value}      key idle_off_min (0,30,60,120,240) | profile ("", saver, balanced, performance) | wol (bool)
//	power_pending {action?, seconds?}  without arguments: the countdown state. With action "poweroff": starts a
//	                              countdown (seconds 5..300, default 60) unless one runs or the box is busy
//	power_cancel                  stops the countdown
//
// The TV measures the idle time (it sees the pads), shows the countdown and calls power_pending to start it; aegisd
// keeps the clock, so a TV that crashes in the middle still ends in a power off or a cancel the user can see.
// Nothing powers off while a backup or a ROM import runs. Before every power off the network card is left as the
// owner chose for Wake-on-LAN (ethtool wol g), and the same is done at start.
// The "power" block of /api/status (wol_supported, wol_enabled, mac) comes from w7PowerStatus.

import (
	"encoding/json"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"aegis/internal/arcade"
	"aegis/internal/hardware"
	"aegis/internal/remote"
	"aegis/internal/state"
)

// powerEnv is everything the power commands touch, so tests can replace the machine.
type powerEnv struct {
	statePath string
	pw        *hardware.Power
	busy      func() []string // busyReasons: empty when free, else why the box must not power off
	poweroff  func()
	now       func() time.Time

	mu        sync.Mutex
	pending   string
	deadline  time.Time
	timer     *time.Timer
	blocked   string // why the last countdown ended without a power off
	blockedBy []string
	gen       int           // number of the running countdown; old timers check it
	tick      time.Duration // how often a countdown looks at busy (default 1 s)
	cache     struct {
		at         time.Time
		wol        bool
		mac        string
		hasContent bool
	}
}

var powerEnvCur *powerEnv

// initW7 wires wave 7: prefs and remap folders for the launcher, the power environment, and the start-up actions.
func initW7(statePath string, l *arcade.Launcher) {
	initRetro(statePath, l)
	powerEnvCur = newPowerEnv(statePath)
	go powerEnvCur.applyAtStart()
}

func newPowerEnv(statePath string) *powerEnv {
	return &powerEnv{
		statePath: statePath,
		pw:        hardware.NewPower(),
		busy:      busyReasons,
		poweroff:  func() { runWithTimeout(10*time.Second, "sudo", "/sbin/poweroff") },
		now:       time.Now,
	}
}

// applyAtStart leaves the CPU profile and the network card as the owner chose.
func (e *powerEnv) applyAtStart() {
	p := state.EffectivePower(state.Load(e.statePath))
	if p.Profile != "" {
		if _, err := e.pw.SetProfile(p.Profile); err != nil {
			log.Printf("aegisd: power profile %q: %v", p.Profile, err)
		}
	}
	if p.WOL {
		if _, err := e.pw.ApplyWOL(true); err != nil {
			log.Printf("aegisd: wake-on-lan: %v", err)
		}
	}
}

// w7BeforePoweroff is called before any power off (manual, idle, on exit): it leaves Wake-on-LAN armed when the
// owner asked for it (some drivers reset the card on shutdown).
func w7BeforePoweroff() {
	if e := powerEnvCur; e != nil {
		e.beforePoweroff()
	}
}

func (e *powerEnv) beforePoweroff() {
	if p := state.EffectivePower(state.Load(e.statePath)); p.WOL {
		if _, err := e.pw.ApplyWOL(true); err != nil {
			log.Printf("aegisd: wake-on-lan before power off: %v", err)
		}
	}
}

// w7PowerStatus fills the "power" block of /api/status. The card is looked up at most once a minute (ethtool).
func w7PowerStatus() remote.PowerStatus {
	e := powerEnvCur
	if e == nil {
		return remote.PowerStatus{}
	}
	return e.status()
}

func (e *powerEnv) status() remote.PowerStatus {
	e.mu.Lock()
	stale := !e.cache.hasContent || e.now().Sub(e.cache.at) > time.Minute
	e.mu.Unlock()
	if stale {
		// M-4: ethtool runs without the lock (it can take seconds on a slow card).
		n, mac := e.pw.WOLInterface()
		e.mu.Lock()
		e.cache.at, e.cache.wol, e.cache.mac, e.cache.hasContent = e.now(), n != "", mac, true
		e.mu.Unlock()
	}
	e.mu.Lock()
	ok, mac := e.cache.wol, e.cache.mac
	e.mu.Unlock()
	return remote.PowerStatus{WOLSupported: ok, WOLEnabled: state.EffectivePower(state.Load(e.statePath)).WOL, MAC: mac}
}

type powerReq struct {
	Cmd     string `json:"cmd"`
	Key     string `json:"key"`
	Value   any    `json:"value"`
	Action  string `json:"action"`
	Seconds int    `json:"seconds"`
}

// PendingView is the countdown state.
type PendingView struct {
	Pending     bool     `json:"pending"`
	Action      string   `json:"action,omitempty"`
	SecondsLeft int      `json:"seconds_left,omitempty"`
	Blocked     string   `json:"blocked,omitempty"`    // why the last countdown did not power off (busy:backup ...)
	BlockedBy   []string `json:"blocked_by,omitempty"` // the same as a list: game, app, import, scrape, backup, install, download, update, upload, extract, audio
}

// PowerResponse is the answer of the power commands.
type PowerResponse struct {
	OK      bool                `json:"ok"`
	Cmd     string              `json:"cmd"`
	Version string              `json:"version"`
	Phase   int                 `json:"phase"`
	Error   string              `json:"error,omitempty"`
	Caps    *hardware.PowerCaps `json:"caps,omitempty"`
	Power   *state.PowerPrefs   `json:"power,omitempty"`
	Pending *PendingView        `json:"pending,omitempty"`
	WOL     *remote.PowerStatus `json:"wol,omitempty"`
}

func (e *powerEnv) pendingView() PendingView {
	e.mu.Lock()
	defer e.mu.Unlock()
	v := PendingView{Blocked: e.blocked, BlockedBy: e.blockedBy}
	if e.pending != "" {
		v.Pending, v.Action = true, e.pending
		if left := e.deadline.Sub(e.now()); left > 0 {
			v.SecondsLeft = int((left + time.Second - 1) / time.Second)
		}
	}
	return v
}

func powerCommand(line, statePath string) []byte {
	e := powerEnvCur
	if e == nil {
		e = newPowerEnv(statePath)
	}
	return e.command(line)
}

func (e *powerEnv) command(line string) []byte {
	var req powerReq
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &req); err != nil {
		return marshalLine(PowerResponse{OK: false, Error: "invalid json"})
	}
	resp := PowerResponse{Cmd: req.Cmd, Version: Version, Phase: Phase}
	fail := func(code string) []byte { resp.Error = code; return marshalLine(resp) }
	switch req.Cmd {
	case "power_caps":
		c := e.pw.Caps()
		resp.Caps = &c
	case "power_set":
		if err := e.set(req.Key, req.Value); err != nil {
			return fail(err.Error())
		}
		state.RequestBackup()
		p := state.EffectivePower(state.Load(e.statePath))
		resp.Power = &p
		e.mu.Lock()
		e.cache.hasContent = false
		e.mu.Unlock()
		s := e.status()
		resp.WOL = &s
	case "power_pending":
		if req.Action != "" {
			if code := e.start(req.Action, req.Seconds); code != "" {
				v := e.pendingView()
				resp.Pending = &v
				return fail(code)
			}
		}
		v := e.pendingView()
		resp.Pending = &v
	case "power_cancel":
		e.cancel()
		v := e.pendingView()
		resp.Pending = &v
	}
	resp.OK = true
	return marshalLine(resp)
}

// errNoWOL: the owner asked for Wake-on-LAN but no wired card reports support for it.
var errNoWOL = errors.New("no_wol")

// set checks that the machine can do the choice, applies it and saves it (a choice that cannot work is not saved).
func (e *powerEnv) set(key string, value any) error {
	if _, err := state.ApplyPowerChoice(state.EffectivePower(state.Load(e.statePath)), key, value); err != nil {
		return err
	}
	switch key {
	case "profile":
		if s := value.(string); s != "" {
			if _, err := e.pw.SetProfile(s); err != nil {
				return err
			}
		}
	case "wol":
		on := value.(bool)
		n, _ := e.pw.WOLInterface()
		if n == "" && on {
			return errNoWOL
		}
		if n != "" {
			if err := e.pw.SetWOL(n, on); err != nil {
				return err
			}
		}
	}
	_, err := state.SetPower(e.statePath, key, value)
	return err
}

// start begins a countdown. It returns an error code, or "" when it started (or one already runs).
func (e *powerEnv) start(action string, seconds int) string {
	if strings.ToLower(strings.TrimSpace(action)) != "poweroff" {
		return "invalid_action"
	}
	if seconds == 0 {
		seconds = 60
	}
	if seconds < 5 || seconds > 300 {
		return "invalid_seconds"
	}
	if why := e.busy(); len(why) > 0 {
		e.setBlocked(why)
		return "busy"
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.pending != "" {
		return "" // already counting; the TV reads seconds_left
	}
	e.gen++
	gen := e.gen
	e.pending, e.blocked, e.blockedBy = "poweroff", "", nil
	d := time.Duration(seconds) * time.Second
	e.deadline = e.now().Add(d)
	e.timer = time.AfterFunc(d, func() { e.fire(gen) })
	go e.watch(gen)
	return ""
}

// setBlocked remembers why the last countdown did not (or will not) power off.
func (e *powerEnv) setBlocked(why []string) {
	e.mu.Lock()
	e.blocked, e.blockedBy = "busy:"+strings.Join(why, ","), append([]string(nil), why...)
	e.mu.Unlock()
}

// watch checks the busy signals every tick while the countdown of generation gen runs; anything busy cancels it.
func (e *powerEnv) watch(gen int) {
	tick := e.tick
	if tick <= 0 {
		tick = time.Second
	}
	for {
		time.Sleep(tick)
		e.mu.Lock()
		over := e.pending == "" || e.gen != gen
		e.mu.Unlock()
		if over {
			return
		}
		if why := e.busy(); len(why) > 0 {
			e.mu.Lock()
			if e.gen == gen && e.pending != "" {
				if e.timer != nil {
					e.timer.Stop()
				}
				e.pending, e.timer = "", nil
				e.mu.Unlock()
				e.setBlocked(why)
			} else {
				e.mu.Unlock()
			}
			return
		}
	}
}

func (e *powerEnv) cancel() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.timer != nil {
		e.timer.Stop()
	}
	e.gen++
	e.pending, e.timer, e.blocked, e.blockedBy = "", nil, "", nil
}

// fire runs when the countdown of generation gen ends (an old timer of a cancelled countdown does nothing).
// Anything busy at this moment cancels the power off.
func (e *powerEnv) fire(gen int) {
	e.mu.Lock()
	if e.pending == "" || e.gen != gen {
		e.mu.Unlock()
		return
	}
	e.pending, e.timer = "", nil
	e.mu.Unlock()
	if why := e.busy(); len(why) > 0 {
		e.setBlocked(why)
		return
	}
	e.beforePoweroff()
	e.poweroff()
}
