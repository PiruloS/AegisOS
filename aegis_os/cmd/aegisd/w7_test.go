package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aegis/internal/arcade"
	"aegis/internal/hardware"
	"aegis/internal/state"
)

// w7Box is a fake machine for the power commands: one wired card with Wake-on-LAN, cpufreq, no VM tricks.
type w7Box struct {
	ran     []string
	noCard  bool
	written map[string]string
}

func (b *w7Box) files() map[string]string {
	m := map[string]string{
		"/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor":            "ondemand",
		"/sys/devices/system/cpu/cpu0/cpufreq/scaling_available_governors": "performance ondemand powersave",
	}
	if !b.noCard {
		m["/sys/class/net/enp3s0/device"] = "x"
		m["/sys/class/net/enp3s0/type"] = "1"
		m["/sys/class/net/enp3s0/address"] = "aa:bb:cc:dd:ee:ff"
	}
	return m
}
func (b *w7Box) LookPath(n string) (string, error) {
	if n == "ethtool" {
		return "/sbin/ethtool", nil
	}
	return "", errors.New("no")
}
func (b *w7Box) Run(_ time.Duration, name string, args ...string) (string, error) {
	b.ran = append(b.ran, name+" "+strings.Join(args, " "))
	if name == "ethtool" && len(args) == 1 {
		return "Supports Wake-on: pumbg\n", nil
	}
	return "", nil
}
func (b *w7Box) RunStdin(_ time.Duration, _ string, name string, args ...string) (string, error) {
	return b.Run(0, name, args...)
}
func (b *w7Box) ReadFile(p string) (string, error) {
	if v, ok := b.files()[filepath.ToSlash(p)]; ok {
		return v, nil
	}
	return "", errors.New("no file")
}
func (b *w7Box) WriteFile(p string, d []byte, _ fs.FileMode) error {
	if b.written == nil {
		b.written = map[string]string{}
	}
	b.written[filepath.ToSlash(p)] = string(d)
	return nil
}
func (b *w7Box) Glob(pattern string) ([]string, error) {
	pattern = filepath.ToSlash(pattern)
	seen := map[string]bool{}
	var out []string
	for p := range b.files() {
		for q := p; q != "/" && q != "." && !seen[q]; q = filepath.ToSlash(filepath.Dir(q)) {
			seen[q] = true
			if ok, _ := filepath.Match(pattern, q); ok {
				out = append(out, q)
			}
		}
	}
	return out, nil
}

func newTestPower(t *testing.T, box *w7Box) (*powerEnv, string) {
	sp := filepath.Join(t.TempDir(), "state.json")
	e := &powerEnv{
		statePath: sp,
		pw:        &hardware.Power{R: box, IsRoot: true},
		busy:      func() []string { return nil },
		poweroff:  func() { box.ran = append(box.ran, "POWEROFF") },
		now:       time.Now,
	}
	return e, sp
}

func call(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("bad json %q: %v", b, err)
	}
	return m
}

func TestW7RetroCommandsContract(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "state.json")
	r := call(t, retroCommand(`{"cmd":"retro_pref_set","scope":"game","system":"snes","file":"A.sfc","key":"rewind","value":true}`, sp, nil))
	if r["ok"] != true || r["cmd"] != "retro_pref_set" || r["version"] == nil {
		t.Fatalf("%v", r)
	}
	eff := r["prefs"].(map[string]any)["effective"].(map[string]any)["rewind"].(map[string]any)
	if eff["value"] != "true" || eff["source"] != "game" {
		t.Fatalf("%v", eff)
	}
	bad := call(t, retroCommand(`{"cmd":"retro_pref_set","scope":"game","system":"snes","file":"A.sfc","key":"aspect","value":"x\ny"}`, sp, nil))
	if bad["ok"] != false || bad["error"] != "invalid_value" {
		t.Fatalf("%v", bad)
	}
	bad = call(t, retroCommand(`{"cmd":"retro_pref_set","scope":"game","system":"snes","file":"../x","key":"rewind","value":true}`, sp, nil))
	if bad["error"] != "invalid_file" {
		t.Fatalf("%v", bad)
	}
	if got := call(t, retroCommand(`{"cmd":"retro_pref_set","scope":"game","system":"snes","file":"A.sfc","key":"rewind","value":null}`, sp, nil)); got["ok"] != true {
		t.Fatalf("null removes: %v", got)
	}
	get := call(t, retroCommand(`{"cmd":"retro_prefs_get","system":"snes","file":"A.sfc"}`, sp, nil))
	if get["prefs"].(map[string]any)["effective"].(map[string]any)["rewind"].(map[string]any)["source"] != "default" {
		t.Fatalf("%v", get)
	}
	caps := call(t, retroCommand(`{"cmd":"retro_caps","system":"ps1"}`, sp, nil))
	if caps["ok"] != true || len(caps["caps"].([]any)) < 5 {
		t.Fatalf("%v", caps)
	}
	rm := call(t, retroCommand(`{"cmd":"remap_save","scope":"system","system":"nes","mapping":{"a":"b","x":"none"}}`, sp, nil))
	if rm["ok"] != true {
		t.Fatalf("%v", rm)
	}
	layer := rm["remap"].(map[string]any)["system"].(map[string]any)["players"].(map[string]any)["1"].(map[string]any)
	if layer["a"] != "b" || layer["x"] != "none" {
		t.Fatalf("%v", layer)
	}
	if bad := call(t, retroCommand(`{"cmd":"remap_save","scope":"global","mapping":{"a":"nope"}}`, sp, nil)); bad["error"] != "invalid_mapping" {
		t.Fatalf("%v", bad)
	}
	if ok := call(t, retroCommand(`{"cmd":"remap_clear","scope":"system","system":"nes"}`, sp, nil)); ok["ok"] != true {
		t.Fatalf("%v", ok)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(sp), "remaps", "sys-nes.json")); err == nil {
		t.Fatal("remap_clear must delete the file")
	}
}

func TestW7BackupIncludesNewFiles(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "aegis", "state.json")
	c := backupConfig(sp, nil)
	var haveRemaps, havePrefs bool
	for _, r := range c.Roots {
		if r.Name == "remaps" && r.Dir == remapsDir(sp) {
			haveRemaps = true
		}
		for _, o := range r.Only {
			havePrefs = havePrefs || o == "retro_prefs.json"
		}
	}
	if !haveRemaps || !havePrefs {
		t.Fatalf("backup must hold retro_prefs.json and remaps/: %+v", c.Roots)
	}
}

func TestW7LauncherPaths(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "state.json")
	l := &arcade.Launcher{}
	initRetro(sp, l)
	if l.PrefsPath != retroPrefsPath(sp) || l.RemapDir != remapsDir(sp) {
		t.Fatalf("%s %s", l.PrefsPath, l.RemapDir)
	}
}

func TestW7PowerCapsAndSet(t *testing.T) {
	box := &w7Box{}
	e, sp := newTestPower(t, box)
	caps := call(t, e.command(`{"cmd":"power_caps"}`))["caps"].(map[string]any)
	if caps["governor"] != true || caps["wol"] != true || caps["suspend"] != false || caps["is_root"] != true {
		t.Fatalf("%v", caps)
	}
	if r := call(t, e.command(`{"cmd":"power_set","key":"idle_off_min","value":60}`)); r["ok"] != true || r["power"].(map[string]any)["idle_off_min"] != float64(60) {
		t.Fatalf("%v", r)
	}
	for _, bad := range []string{`{"cmd":"power_set","key":"idle_off_min","value":45}`, `{"cmd":"power_set","key":"idle_off_min","value":"60"}`,
		`{"cmd":"power_set","key":"profile","value":"turbo"}`, `{"cmd":"power_set","key":"wol","value":"yes"}`, `{"cmd":"power_set","key":"zzz","value":1}`} {
		if r := call(t, e.command(bad)); r["ok"] != false || r["error"] == nil {
			t.Fatalf("%s must fail: %v", bad, r)
		}
	}
	if st := state.Load(sp); st.Power == nil || st.Power.IdleOffMin != 60 || st.Power.WOL {
		t.Fatalf("failed sets must not change the state: %+v", st.Power)
	}
	if r := call(t, e.command(`{"cmd":"power_set","key":"profile","value":"performance"}`)); r["ok"] != true || len(box.written) != 1 {
		t.Fatalf("%v %v", r, box.written)
	}
}

func TestW7WakeOnLAN(t *testing.T) {
	box := &w7Box{}
	e, sp := newTestPower(t, box)
	r := call(t, e.command(`{"cmd":"power_set","key":"wol","value":true}`))
	if r["ok"] != true {
		t.Fatalf("%v", r)
	}
	w := r["wol"].(map[string]any)
	if w["wol_supported"] != true || w["wol_enabled"] != true || w["mac"] != "aa:bb:cc:dd:ee:ff" {
		t.Fatalf("status block: %v", w)
	}
	if !strings.Contains(strings.Join(box.ran, "|"), "ethtool -s enp3s0 wol g") {
		t.Fatalf("ethtool not run: %v", box.ran)
	}
	// Power off arms it again; start-up too.
	box.ran = nil
	e.beforePoweroff()
	e.applyAtStart()
	if n := strings.Count(strings.Join(box.ran, "|"), "wol g"); n != 2 {
		t.Fatalf("expected 2 arm calls, got %d: %v", n, box.ran)
	}
	// Off: not armed again, and "d" is sent when the owner turns it off.
	box.ran = nil
	call(t, e.command(`{"cmd":"power_set","key":"wol","value":false}`))
	e.beforePoweroff()
	if joined := strings.Join(box.ran, "|"); !strings.Contains(joined, "wol d") || strings.Contains(joined, "wol g") {
		t.Fatalf("%v", box.ran)
	}
	if state.Load(sp).Power.WOL {
		t.Fatal("not saved off")
	}
	// No wired card: turning it on is refused and not saved.
	bare := &w7Box{noCard: true}
	e2, sp2 := newTestPower(t, bare)
	if r := call(t, e2.command(`{"cmd":"power_set","key":"wol","value":true}`)); r["ok"] != false || r["error"] != "no_wol" {
		t.Fatalf("%v", r)
	}
	if st := state.Load(sp2); st.Power != nil && st.Power.WOL {
		t.Fatal("must not save wol on a machine without it")
	}
	if s := e2.status(); s.WOLSupported || s.MAC != "" {
		t.Fatalf("%+v", s)
	}
}

func TestW7PowerStatusJSONContract(t *testing.T) {
	box := &w7Box{}
	e, _ := newTestPower(t, box)
	raw, _ := json.Marshal(e.status())
	m := call(t, raw)
	if len(m) != 3 || m["wol_supported"] == nil || m["wol_enabled"] == nil || m["mac"] == nil {
		t.Fatalf("the block has exactly wol_supported, wol_enabled, mac: %s", raw)
	}
}

func TestW7CountdownCancelAndBusy(t *testing.T) {
	box := &w7Box{}
	e, _ := newTestPower(t, box)
	if r := call(t, e.command(`{"cmd":"power_pending","action":"reboot"}`)); r["error"] != "invalid_action" {
		t.Fatalf("%v", r)
	}
	if r := call(t, e.command(`{"cmd":"power_pending","action":"poweroff","seconds":2}`)); r["error"] != "invalid_seconds" {
		t.Fatalf("%v", r)
	}
	r := call(t, e.command(`{"cmd":"power_pending","action":"poweroff","seconds":60}`))
	p := r["pending"].(map[string]any)
	if r["ok"] != true || p["pending"] != true || p["seconds_left"].(float64) < 55 {
		t.Fatalf("%v", r)
	}
	c := call(t, e.command(`{"cmd":"power_cancel"}`))
	if c["pending"].(map[string]any)["pending"] == true {
		t.Fatalf("%v", c)
	}
	// Busy: never starts.
	e.busy = func() []string { return []string{"backup"} }
	if r := call(t, e.command(`{"cmd":"power_pending","action":"poweroff"}`)); r["error"] != "busy" || r["pending"].(map[string]any)["blocked"] != "busy:backup" {
		t.Fatalf("%v", r)
	}
	// Running to the end: powers off once (short timer through fire).
	e.busy = func() []string { return nil }
	var off atomic.Int32
	e.poweroff = func() { off.Add(1) }
	e.mu.Lock()
	e.pending = "poweroff"
	e.mu.Unlock()
	e.fire(e.gen)
	if off.Load() != 1 {
		t.Fatal("must power off")
	}
	// A backup that began during the countdown cancels the power off.
	e.mu.Lock()
	e.pending = "poweroff"
	e.mu.Unlock()
	e.busy = func() []string { return []string{"import"} }
	e.fire(e.gen)
	if off.Load() != 1 || e.pendingView().Blocked != "busy:import" {
		t.Fatal("busy at the end must not power off")
	}
}

func TestW7UIOverscan(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "state.json")
	if r := call(t, uiPrefCommand(`{"cmd":"ui_pref_set","key":"overscan","value":5}`, sp)); r["ok"] != true || state.Load(sp).UIOverscan != 5 {
		t.Fatalf("%v", r)
	}
	for _, bad := range []string{`{"key":"overscan","value":11}`, `{"key":"overscan","value":-1}`, `{"key":"overscan","value":2.5}`, `{"key":"overscan","value":"3"}`} {
		if r := call(t, uiPrefCommand(bad, sp)); r["ok"] != false || r["error"] != "invalid_value" {
			t.Fatalf("%s: %v", bad, r)
		}
	}
	if r := call(t, uiPrefCommand(`{"key":"zoom","value":1}`, sp)); r["error"] != "invalid_key" {
		t.Fatalf("%v", r)
	}
	if state.Load(sp).UIOverscan != 5 {
		t.Fatal("a refused value must not change the state")
	}
	if st := state.Load(sp); st.Power != nil {
		t.Fatal("old states stay without a power block")
	}
}

// The state of an old install (no power block, no overscan) loads with the defaults.
func TestW7OldStateLoads(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "state.json")
	_ = os.WriteFile(sp, []byte(`{"lang":"en"}`), 0o644)
	st := state.Load(sp)
	if p := state.EffectivePower(st); p.IdleOffMin != 0 || p.WOL || p.Profile != "" || st.UIOverscan != 0 {
		t.Fatalf("%+v", p)
	}
}
