package arcade

// Wave 7: advanced game settings in three layers (global, console, game).
//
// The choices live in retro_prefs.json (next to state.json, it travels with the backup). At each launch Aegis turns
// the layers into plain "key = value" lines for RetroArch. Only keys the owner changed are written, so a launch
// with no choices is byte for byte the same as before. Every setting has a name, a closed list of values and one
// fixed RetroArch key: free text never reaches the .cfg.
//
// The RetroArch key names come from memory and from what bios.go already uses. They are checked on the ISO with
// "retroarch -v" (rule 6: delivered, not tested on a real machine).

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Errors of the prefs and remap commands (the text is what the TV reads in "error").
var (
	ErrInvalidScope  = errors.New("invalid_scope")
	ErrInvalidKey    = errors.New("invalid_key")
	ErrInvalidValue  = errors.New("invalid_value")
	ErrInvalidSystem = errors.New("invalid_system")
	ErrInvalidFile   = errors.New("invalid_file")
)

// Scopes of a setting.
const (
	ScopeGlobal = "global"
	ScopeSystem = "system"
	ScopeGame   = "game"
)

// PrefDef describes one setting.
type PrefDef struct {
	Key     string   `json:"key"`
	Kind    string   `json:"kind"` // "bool" or "enum"
	Values  []string `json:"values,omitempty"`
	Default string   `json:"default"`
	// Scopes are the layers this setting may be set in (the TV shows the row only there).
	Scopes []string `json:"scopes"`
}

var (
	scopesAll   = []string{ScopeGlobal, ScopeSystem, ScopeGame}
	scopesGS    = []string{ScopeGlobal, ScopeSystem}
	scopesSG    = []string{ScopeSystem, ScopeGame}
	scopesGlob  = []string{ScopeGlobal}
	delayValues = []string{"0", "1", "2", "3", "4", "5", "6", "7", "8"}
)

var prefDefs = []PrefDef{
	{Key: "aspect", Kind: "enum", Values: []string{"core", "4_3", "16_9", "full"}, Default: "core", Scopes: scopesAll},
	{Key: "integer_scale", Kind: "bool", Default: "false", Scopes: scopesAll},
	{Key: "rewind", Kind: "bool", Default: "false", Scopes: scopesAll},
	{Key: "autosave_state", Kind: "bool", Default: "false", Scopes: scopesAll},
	// Wave 7 graphics, second part.
	{Key: "vsync", Kind: "enum", Values: []string{"auto", "on", "off"}, Default: "auto", Scopes: scopesGS},
	{Key: "frame_delay", Kind: "enum", Values: delayValues, Default: "0", Scopes: scopesGS},
	{Key: "frameskip", Kind: "enum", Values: []string{"off", "auto"}, Default: "off", Scopes: scopesSG},
	{Key: "smooth", Kind: "bool", Default: "false", Scopes: scopesGS},
	{Key: "show_fps", Kind: "bool", Default: "false", Scopes: scopesGlob},
	{Key: "runahead", Kind: "enum", Values: []string{"0", "1", "2"}, Default: "0", Scopes: scopesSG},
	// shader: "none" or a preset that ships in the ISO (ShaderPresets). Hidden and ignored without a real GPU.
	{Key: "shader", Kind: "shader", Default: "none", Scopes: scopesSG},
	// R2 P2-06: performance profile per console or game. "light" switches the costly extras off (see lightProfile).
	{Key: "perf", Kind: "enum", Values: []string{"normal", "light"}, Default: "normal", Scopes: scopesSG},
}

// lightProfile are the values the "light" performance profile forces. A choice made in a MORE specific layer than
// the one that set the profile still wins (game over console over global); a global choice does not.
var lightProfile = map[string]string{"rewind": "false", "runahead": "0", "shader": "none", "smooth": "false", "frame_delay": "0"}

func prefRank(source string) int {
	switch source {
	case ScopeGlobal:
		return 1
	case ScopeSystem:
		return 2
	case ScopeGame:
		return 3
	}
	return 0
}

// ErrUnavailable: the setting does not apply to this console (run-ahead on a heavy core, shader without presets).
var ErrUnavailable = errors.New("unavailable")

// ShaderDirs are the folders searched for presets that already ship in the ISO. Aegis adds no preset files.
// Shortcut: .glslp only; when the ISO has none the "shader" row is simply absent.
var ShaderDirs = []string{"/usr/local/share/retroarch/shaders", "/usr/share/libretro/shaders", "/usr/local/share/aegis/shaders"}

// ShaderPresets lists the presets found (names relative to their folder, with "/"), at most two levels deep.
func ShaderPresets() []string {
	var out []string
	for _, root := range ShaderDirs {
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || len(out) >= 200 {
				return filepath.SkipDir
			}
			rel, _ := filepath.Rel(root, p)
			if d.IsDir() {
				if strings.Count(filepath.ToSlash(rel), "/") >= 2 {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.EqualFold(filepath.Ext(p), ".glslp") && safeShaderName(filepath.ToSlash(rel)) {
				out = append(out, filepath.ToSlash(rel))
			}
			return nil
		})
	}
	sort.Strings(out)
	return out
}

func safeShaderName(n string) bool {
	if n == "" || len(n) > 120 || strings.Contains(n, "..") || strings.HasPrefix(n, "/") {
		return false
	}
	for _, r := range n {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-/ ", r)) {
			return false
		}
	}
	return true
}

func shaderPath(name string) string {
	for _, root := range ShaderDirs {
		p := filepath.Join(root, filepath.FromSlash(name))
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// heavySystems are the consoles where run-ahead is refused and rewind warns (they already run near their limit).
var heavySystems = map[string]bool{"ps1": true, "n64": true, "psp": true, "dreamcast": true, "naomi": true, "atomiswave": true, "saturn": true, "segacd": true}

func scopeAllowed(d PrefDef, scope string) bool {
	for _, s := range d.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// PrefDefs returns the list of settings (a copy).
func PrefDefs() []PrefDef { return append([]PrefDef(nil), prefDefs...) }

func prefDef(key string) (PrefDef, bool) {
	for _, d := range prefDefs {
		if d.Key == key {
			return d, true
		}
	}
	return PrefDef{}, false
}

// NormalizePrefValue checks v (a JSON bool or string) against the list of the setting and returns its text form.
func NormalizePrefValue(key string, v any) (string, error) {
	d, ok := prefDef(key)
	if !ok {
		return "", ErrInvalidKey
	}
	var s string
	switch x := v.(type) {
	case bool:
		if x {
			s = "true"
		} else {
			s = "false"
		}
	case string:
		s = x
	case float64:
		if x != float64(int(x)) {
			return "", ErrInvalidValue
		}
		s = strconv.Itoa(int(x))
	default:
		return "", ErrInvalidValue
	}
	if d.Kind == "shader" {
		if s == "none" {
			return s, nil
		}
		for _, p := range ShaderPresets() {
			if p == s {
				return s, nil
			}
		}
		return "", ErrInvalidValue
	}
	if d.Kind == "bool" {
		if s == "true" || s == "false" {
			return s, nil
		}
		return "", ErrInvalidValue
	}
	for _, ok := range d.Values {
		if ok == s {
			return s, nil
		}
	}
	return "", ErrInvalidValue
}

// RetroPrefs is the content of retro_prefs.json.
type RetroPrefs struct {
	V      int                          `json:"v"`
	Global map[string]string            `json:"global"`
	System map[string]map[string]string `json:"system"`
	Game   map[string]map[string]string `json:"game"` // key "system/file"
}

const maxGamePrefs = 2000

func (p *RetroPrefs) fix() {
	p.V = 1
	if p.Global == nil {
		p.Global = map[string]string{}
	}
	if p.System == nil {
		p.System = map[string]map[string]string{}
	}
	if p.Game == nil {
		p.Game = map[string]map[string]string{}
	}
}

// ValidFileName reports whether f can be the name of a game: one file name, no path, no control characters.
func ValidFileName(f string) bool {
	if f == "" || len(f) > 255 || f == "." || f == ".." {
		return false
	}
	for _, r := range f {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return false
		}
	}
	return true
}

// GameKey is the key of a game in every store: "system/file".
func GameKey(system, file string) string { return system + "/" + file }

// checkTarget validates scope, system and file, and returns the lowercase system.
func checkTarget(scope, system, file string) (string, error) {
	system = strings.ToLower(strings.TrimSpace(system))
	switch scope {
	case ScopeGlobal:
		return "", nil
	case ScopeSystem, ScopeGame:
		if _, ok := GetSystemSpec(system); !ok {
			return "", ErrInvalidSystem
		}
		if scope == ScopeGame && !ValidFileName(file) {
			return "", ErrInvalidFile
		}
		return system, nil
	}
	return "", ErrInvalidScope
}

// PrefStore reads and writes retro_prefs.json.
type PrefStore struct {
	Path string
	mu   sync.Mutex
}

// Load reads the file. A missing or broken file is an empty set (the defaults).
func (s *PrefStore) Load() RetroPrefs {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked()
}

func (s *PrefStore) loadLocked() RetroPrefs {
	var p RetroPrefs
	if s.Path != "" {
		if info, err := os.Stat(s.Path); err == nil && info.Size() < 4<<20 {
			if raw, err := os.ReadFile(s.Path); err == nil {
				_ = json.Unmarshal(raw, &p)
			}
		}
	}
	p.fix()
	p.sanitize()
	return p
}

// sanitize runs every value read from disk through the same whitelist as Set (the file can come from a restored
// backup). Bad keys, values, consoles or game names are dropped.
func (p *RetroPrefs) sanitize() {
	clean := func(scope string, m map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range m {
			d, ok := prefDef(k)
			if !ok || !scopeAllowed(d, scope) {
				continue
			}
			if nv, err := NormalizePrefValue(k, v); err == nil {
				out[k] = nv
			}
		}
		return out
	}
	known := func(s string) bool {
		_, ok := GetSystemSpec(s)
		return ok && s == strings.ToLower(s)
	}
	p.Global = clean(ScopeGlobal, p.Global)
	sys := map[string]map[string]string{}
	for s, m := range p.System {
		if known(s) {
			sys[s] = clean(ScopeSystem, m)
		}
	}
	p.System = sys
	games := map[string]map[string]string{}
	for g, m := range p.Game {
		s, f, ok := strings.Cut(g, "/")
		if ok && known(s) && ValidFileName(f) {
			games[g] = clean(ScopeGame, m)
		}
	}
	p.Game = games
}

// isZeroPref reports whether v is a zero (string "0" or number 0): run-ahead off is always allowed.
func isZeroPref(v any) bool {
	switch x := v.(type) {
	case string:
		return x == "0"
	case float64:
		return x == 0
	}
	return false
}

func (s *PrefStore) saveLocked(p RetroPrefs) error {
	if s.Path == "" {
		return errors.New("prefs_disabled")
	}
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return err
	}
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path)
}

// Set saves one value. value nil removes it (the layer above shows again).
func (s *PrefStore) Set(scope, system, file, key string, value any) error {
	system, err := checkTarget(scope, system, file)
	if err != nil {
		return err
	}
	def, ok := prefDef(key)
	if !ok {
		return ErrInvalidKey
	}
	if !scopeAllowed(def, scope) {
		return ErrInvalidScope
	}
	if key == "runahead" && heavySystems[system] && value != nil && !isZeroPref(value) {
		return ErrUnavailable
	}
	val := ""
	if value != nil {
		if val, err = NormalizePrefValue(key, value); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.loadLocked()
	var layer map[string]string
	switch scope {
	case ScopeGlobal:
		layer = p.Global
	case ScopeSystem:
		if p.System[system] == nil {
			p.System[system] = map[string]string{}
		}
		layer = p.System[system]
	default:
		gk := GameKey(system, file)
		if p.Game[gk] == nil {
			if value == nil {
				return nil
			}
			if len(p.Game) >= maxGamePrefs {
				return errors.New("too_many_games")
			}
			p.Game[gk] = map[string]string{}
		}
		layer = p.Game[gk]
	}
	if value == nil {
		delete(layer, key)
	} else {
		layer[key] = val
	}
	p.prune()
	return s.saveLocked(p)
}

// prune drops empty layers.
func (p *RetroPrefs) prune() {
	for k, m := range p.System {
		if len(m) == 0 {
			delete(p.System, k)
		}
	}
	for k, m := range p.Game {
		if len(m) == 0 {
			delete(p.Game, k)
		}
	}
}

// Reset removes a whole layer.
func (s *PrefStore) Reset(scope, system, file string) error {
	system, err := checkTarget(scope, system, file)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.loadLocked()
	switch scope {
	case ScopeGlobal:
		p.Global = map[string]string{}
	case ScopeSystem:
		delete(p.System, system)
	default:
		delete(p.Game, GameKey(system, file))
	}
	return s.saveLocked(p)
}

// EffPref is the value of a setting for one game and where it comes from.
type EffPref struct {
	Value  string `json:"value"`
	Source string `json:"source"` // game | system | global | default
}

// Effective gives every setting its value for system/file. Game wins over console, console over global, global
// over the default.
func (p RetroPrefs) Effective(system, file string) map[string]EffPref {
	system = strings.ToLower(system)
	out := map[string]EffPref{}
	for _, d := range prefDefs {
		e := EffPref{Value: d.Default, Source: "default"}
		if v, ok := p.Global[d.Key]; ok {
			e = EffPref{v, ScopeGlobal}
		}
		if v, ok := p.System[system][d.Key]; ok && system != "" {
			e = EffPref{v, ScopeSystem}
		}
		if v, ok := p.Game[GameKey(system, file)][d.Key]; ok && system != "" && file != "" {
			e = EffPref{v, ScopeGame}
		}
		out[d.Key] = e
	}
	if perf := out["perf"]; perf.Value == "light" {
		for k, v := range lightProfile {
			if e := out[k]; prefRank(e.Source) < prefRank(perf.Source) {
				out[k] = EffPref{v, perf.Source}
			}
		}
	}
	return out
}

// cfgLines gives the RetroArch lines of one setting value.
func cfgLines(key, val string) []string {
	q := func(k, v string) string { return k + ` = "` + v + `"` }
	switch key {
	case "aspect":
		switch val {
		case "core":
			return []string{q("video_force_aspect", "true"), q("video_aspect_ratio_auto", "true")}
		case "4_3":
			return []string{q("video_force_aspect", "true"), q("video_aspect_ratio_auto", "false"), q("aspect_ratio_index", "0")}
		case "16_9":
			return []string{q("video_force_aspect", "true"), q("video_aspect_ratio_auto", "false"), q("aspect_ratio_index", "1")}
		case "full":
			return []string{q("video_force_aspect", "false"), q("video_aspect_ratio_auto", "false")}
		}
	case "integer_scale":
		return []string{q("video_scale_integer", val)}
	case "rewind":
		return []string{q("rewind_enable", val)}
	case "autosave_state":
		return []string{q("savestate_auto_save", val), q("savestate_auto_load", val)}
	case "vsync":
		switch val {
		case "on":
			return []string{q("video_vsync", "true")}
		case "off":
			return []string{q("video_vsync", "false")}
		}
		return nil // auto: bios.go picks by GPU
	case "frame_delay":
		return []string{q("video_frame_delay", val)}
	case "frameskip":
		if val == "auto" {
			return []string{q("video_frame_delay_auto", "true")}
		}
		return []string{q("video_frame_delay_auto", "false")}
	case "smooth":
		return []string{q("video_smooth", val)}
	case "show_fps":
		return []string{q("fps_show", val)}
	case "runahead":
		if val == "0" {
			return []string{q("run_ahead_enabled", "false"), q("run_ahead_frames", "0")}
		}
		return []string{q("run_ahead_enabled", "true"), q("run_ahead_frames", val), q("run_ahead_secondary_instance", "false")}
	case "shader":
		if val == "none" {
			return []string{q("video_shader_enable", "false")}
		}
		if p := shaderPath(val); p != "" {
			return []string{q("video_shader_enable", "true"), q("video_shader", p)}
		}
	}
	return nil
}

// PrefsConfig returns the lines for one launch: only the settings whose value does not come from the default,
// in a fixed order. "" when nothing was changed. The three layers are merged here (game > console > global);
// they go in ONE appended file because RetroArch may keep only the last --appendconfig it is given.
func PrefsConfig(p RetroPrefs, system, file string, gpu bool) string {
	eff := p.Effective(system, file)
	var b strings.Builder
	for _, d := range prefDefs {
		e := eff[d.Key]
		if e.Source == "default" {
			continue
		}
		// A shader without a real GPU, or run-ahead on a heavy core, is never passed to RetroArch.
		if (d.Key == "shader" && !gpu) || (d.Key == "runahead" && heavySystems[strings.ToLower(system)]) {
			continue
		}
		for _, ln := range cfgLines(d.Key, e.Value) {
			b.WriteString(ln)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// PrefCap is one line of retro_caps.
type PrefCap struct {
	PrefDef
	Warn string `json:"warn,omitempty"` // "heavy": costs speed on this console
}

// PrefCaps says which settings apply to system. All P1 settings apply everywhere; rewind carries a warning on
// heavy consoles. An unknown system is refused.
func PrefCaps(system string, gpu bool) ([]PrefCap, error) {
	system = strings.ToLower(strings.TrimSpace(system))
	if system != "" {
		if _, ok := GetSystemSpec(system); !ok {
			return nil, ErrInvalidSystem
		}
	}
	var out []PrefCap
	for _, d := range prefDefs {
		c := PrefCap{PrefDef: d}
		if d.Key == "rewind" && heavySystems[system] {
			c.Warn = "heavy"
		}
		if d.Key == "runahead" && heavySystems[system] {
			continue // hidden: it would double the load of a core that is already slow
		}
		if d.Key == "shader" {
			presets := ShaderPresets()
			if !gpu || len(presets) == 0 {
				continue // hidden: no real GPU, or the ISO has no presets
			}
			c.Values = append([]string{"none"}, presets...)
		}
		out = append(out, c)
	}
	return out, nil
}

// PrefsView is the answer of retro_prefs_get.
type PrefsView struct {
	Defs      []PrefDef          `json:"defs"`
	Global    map[string]string  `json:"global"`
	System    map[string]string  `json:"system,omitempty"`
	Game      map[string]string  `json:"game,omitempty"`
	Effective map[string]EffPref `json:"effective"`
	Systems   []string           `json:"systems_with_prefs,omitempty"`
}

// View builds the answer for system/file (both may be empty).
func (p RetroPrefs) View(system, file string) PrefsView {
	system = strings.ToLower(strings.TrimSpace(system))
	v := PrefsView{Defs: PrefDefs(), Global: p.Global, Effective: p.Effective(system, file)}
	if system != "" {
		v.System = p.System[system]
		if file != "" {
			v.Game = p.Game[GameKey(system, file)]
		}
	}
	for k := range p.System {
		v.Systems = append(v.Systems, k)
	}
	sort.Strings(v.Systems)
	return v
}

// gameConfig builds the extra RetroArch lines of one launch: the advanced settings and, when the owner remapped
// buttons, the folder of .rmp files. "" when nothing was changed (the launch stays as before).
func (l *Launcher) gameConfig(sys, file, corePath, launchRom string) string {
	if sys == "" {
		return ""
	}
	var b strings.Builder
	if l.PrefsPath != "" {
		ps := &PrefStore{Path: l.PrefsPath}
		b.WriteString(PrefsConfig(ps.Load(), sys, file, l.HasRealGPU()))
	}
	if l.RemapDir != "" && corePath != "" {
		runDir := filepath.Join(l.ConfigRoot, "aegis_remaps")
		stem := strings.TrimSuffix(filepath.Base(launchRom), filepath.Ext(launchRom))
		rs := &RemapStore{Dir: l.RemapDir}
		if rs.Materialize(runDir, corePath, sys, file, stem) {
			b.WriteString(`input_remapping_directory = "` + runDir + "\"\n")
		}
	}
	return b.String()
}

// HasRealGPU reports a real display adapter (not a VM or software renderer): shaders are only offered then.
func (l *Launcher) HasRealGPU() bool {
	return l != nil && l.CheckDRM != nil && l.CheckDRM() && !IsSoftwareOrVirtualGPU()
}
