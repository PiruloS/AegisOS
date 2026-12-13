package hardware

// 0.9.1: sound input (microphone). See docs/bigupdate/audio_io_091.md.
//
// Privacy rules kept here:
//   - Listing, choosing, volume and mute never open the microphone (pactl list, arecord -l, amixer only talk to the mixer).
//   - Only MicTest records, 3 s, once at a time, in memory. Nothing is written to disk and nothing is logged.

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"aegis/internal/state"
)

// AudioSource is one selectable input (USB, jack, HDMI capture, Bluetooth voice).
type AudioSource struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Kind      string `json:"kind"` // usb, analog, bt, hdmi, other
	Default   bool   `json:"default"`
	VolumePct int    `json:"-"`
	Muted     bool   `json:"-"`
}

// AudioInStatus is the "audio_in" block of the audio_* input commands.
type AudioInStatus struct {
	Available bool          `json:"available"`
	Backend   string        `json:"backend"` // pipewire, pulseaudio, alsa
	ActiveID  string        `json:"active_id,omitempty"`
	ActiveLbl string        `json:"active_label,omitempty"`
	VolumePct int           `json:"volume_pct"`
	Muted     bool          `json:"muted"`
	Sources   []AudioSource `json:"sources"`
}

// MicTestResult is the answer of the 3 s level test: 30 levels (0 to 100, one per 100 ms) and the highest one.
type MicTestResult struct {
	Levels []int `json:"levels"`
	Peak   int   `json:"peak"`
	Heard  bool  `json:"heard"`
}

// Errors of the input side (short codes the TV maps to texts).
var (
	ErrNoSource      = fmt.Errorf("no_source")
	ErrUnknownSource = fmt.Errorf("unknown_source")
	ErrMicBusy       = fmt.Errorf("busy")
	ErrBadPercent    = fmt.Errorf("bad_percent")
)

const (
	micTestSecs    = 3
	micWindowBytes = 3200 // 100 ms of 16 kHz mono s16le
	micWindows     = 30
)

var safeSourceID = regexp.MustCompile(`^[A-Za-z0-9_.:+,\-]+$`)

// AudioInInfo lists inputs. Never records.
func (m *Service) AudioInInfo(statePath string) AudioInStatus {
	st := AudioInStatus{Backend: "alsa", VolumePct: 100, Sources: []AudioSource{}}
	saved := state.Load(statePath).AudioInDevice

	if pactl, err := m.Runner.LookPath("pactl"); err == nil {
		if infoOut, err := m.Runner.Run(3*time.Second, pactl, "info"); err == nil {
			if strings.Contains(strings.ToLower(infoOut), "pipewire") {
				st.Backend = "pipewire"
			} else if strings.Contains(strings.ToLower(infoOut), "server name:") {
				st.Backend = "pulseaudio"
			}
			def := ""
			for _, line := range strings.Split(infoOut, "\n") {
				if strings.HasPrefix(line, "Default Source:") {
					def = strings.TrimSpace(strings.TrimPrefix(line, "Default Source:"))
				}
			}
			out, _ := m.Runner.Run(3*time.Second, pactl, "list", "sources")
			st.Sources = ParsePactlSources(out, def)
		}
	}
	if len(st.Sources) == 0 && st.Backend == "alsa" {
		if arecord, err := m.Runner.LookPath("arecord"); err == nil {
			if out, err := m.Runner.Run(3*time.Second, arecord, "-l"); err == nil {
				st.Sources = ParseArecordSources(out, saved)
			}
		}
	}
	if len(st.Sources) == 0 {
		return st
	}
	st.Available = true
	hasDef := false
	for _, s := range st.Sources {
		if s.Default {
			hasDef = true
		}
	}
	if !hasDef {
		st.Sources[0].Default = true
	}
	for _, s := range st.Sources {
		if s.Default {
			st.ActiveID, st.ActiveLbl, st.Muted = s.ID, s.Label, s.Muted
			if s.VolumePct >= 0 {
				st.VolumePct = s.VolumePct
			}
		}
	}
	if st.Backend == "alsa" {
		if card, ok := alsaCardOf(st.ActiveID); ok {
			if amixer, err := m.Runner.LookPath("amixer"); err == nil {
				if out, err := m.Runner.Run(2*time.Second, amixer, "-c", card, "sget", "Capture"); err == nil {
					st.VolumePct = parseFirstBracketPercent(out, st.VolumePct)
					st.Muted = strings.Contains(out, "[off]")
				}
			}
		}
	}
	return st
}

// SelectAudioSource makes id the input and saves it. The id must be one of the listed inputs.
func (m *Service) SelectAudioSource(id, statePath string) (AudioInStatus, error) {
	id = strings.TrimSpace(id)
	cur := m.AudioInInfo(statePath)
	if !cur.Available {
		return cur, ErrNoSource
	}
	if !cur.has(id) {
		return cur, ErrUnknownSource
	}
	st := state.Load(statePath)
	st.AudioInDevice = id
	if err := state.SaveAtomic(st, statePath); err != nil {
		return cur, err
	}
	if err := m.applySource(id, statePath, cur.Backend); err != nil {
		return m.AudioInInfo(statePath), err
	}
	return m.AudioInInfo(statePath), nil
}

func (a AudioInStatus) has(id string) bool {
	for _, s := range a.Sources {
		if s.ID == id {
			return true
		}
	}
	return false
}

// applySource switches the real input (no saving). ALSA only: rewrites ~/.asoundrc with both directions.
func (m *Service) applySource(id, statePath, backend string) error {
	if strings.HasPrefix(id, "alsa:hw:") {
		return m.writeAsound(statePath)
	}
	pactl, err := m.Runner.LookPath("pactl")
	if err != nil {
		return fmt.Errorf("pactl_missing")
	}
	if out, err := m.Runner.Run(3*time.Second, pactl, "set-default-source", id); err != nil {
		return fmt.Errorf("set_default_source_failed: %s", strings.TrimSpace(out))
	}
	if outs, err := m.Runner.Run(2*time.Second, pactl, "list", "short", "source-outputs"); err == nil {
		for _, line := range strings.Split(outs, "\n") {
			if f := strings.Fields(line); len(f) > 0 {
				_, _ = m.Runner.Run(2*time.Second, pactl, "move-source-output", f[0], id)
			}
		}
	}
	return nil
}

// ApplySavedAudioIn reapplies the saved input and volume at start. A missing device is ignored. Mute is never restored.
func (m *Service) ApplySavedAudioIn(statePath string) {
	st := state.Load(statePath)
	if st.AudioInDevice == "" && st.AudioInVolume == 0 {
		return
	}
	cur := m.AudioInInfo(statePath)
	if !cur.Available {
		return
	}
	if st.AudioInDevice != "" && cur.has(st.AudioInDevice) && cur.ActiveID != st.AudioInDevice {
		_ = m.applySource(st.AudioInDevice, statePath, cur.Backend)
	}
	if st.AudioInVolume > 0 {
		_, _ = m.SetInputVolume(st.AudioInVolume, statePath)
	}
}

// SetInputVolume sets the active input level (0 to 100) and saves it.
func (m *Service) SetInputVolume(pct int, statePath string) (AudioInStatus, error) {
	if pct < 0 || pct > 100 {
		return m.AudioInInfo(statePath), ErrBadPercent
	}
	cur := m.AudioInInfo(statePath)
	if !cur.Available {
		return cur, ErrNoSource
	}
	if err := m.mixInput(cur, fmt.Sprintf("%d%%", pct), "volume"); err != nil {
		return m.AudioInInfo(statePath), err
	}
	st := state.Load(statePath)
	st.AudioInVolume = pct
	if err := state.SaveAtomic(st, statePath); err != nil {
		return m.AudioInInfo(statePath), err
	}
	return m.AudioInInfo(statePath), nil
}

// SetInputMute silences or restores the active input. The state is not saved: the box never starts "armed" by itself.
func (m *Service) SetInputMute(mute bool, statePath string) (AudioInStatus, error) {
	cur := m.AudioInInfo(statePath)
	if !cur.Available {
		return cur, ErrNoSource
	}
	if err := m.mixInput(cur, map[bool]string{true: "1", false: "0"}[mute], "mute"); err != nil {
		return m.AudioInInfo(statePath), err
	}
	return m.AudioInInfo(statePath), nil
}

// mixInput runs pactl (sound server) or amixer (ALSA) on the active input. what is "volume" or "mute".
func (m *Service) mixInput(cur AudioInStatus, val, what string) error {
	if cur.Backend != "alsa" {
		pactl, err := m.Runner.LookPath("pactl")
		if err != nil {
			return ErrNotAvailable
		}
		verb := "set-source-volume"
		if what == "mute" {
			verb = "set-source-mute"
		}
		_, err = m.Runner.Run(2*time.Second, pactl, verb, cur.ActiveID, val)
		return err
	}
	amixer, err := m.Runner.LookPath("amixer")
	if err != nil {
		return ErrNotAvailable
	}
	card, ok := alsaCardOf(cur.ActiveID)
	if !ok {
		return ErrNotAvailable
	}
	arg := val
	if what == "mute" {
		arg = map[string]string{"1": "nocap", "0": "cap"}[val]
	}
	_, err = m.Runner.Run(2*time.Second, amixer, "-c", card, "sset", "Capture", arg)
	return err
}

// MicTest records 3 s in memory and returns the levels. Only one test at a time. The sound is never stored.
func (m *Service) MicTest(statePath string) (MicTestResult, error) {
	cur := m.AudioInInfo(statePath)
	if !cur.Available {
		return MicTestResult{}, ErrNoSource
	}
	if !safeSourceID.MatchString(cur.ActiveID) {
		return MicTestResult{}, ErrUnknownSource
	}
	m.mu.Lock()
	if m.micBusy {
		m.mu.Unlock()
		return MicTestResult{}, ErrMicBusy
	}
	m.micBusy = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.micBusy = false
		m.mu.Unlock()
	}()

	var script string
	if cur.Backend != "alsa" {
		script = "exec timeout 3 parec --device=" + cur.ActiveID + " --format=s16le --rate=16000 --channels=1 --raw 2>/dev/null"
	} else {
		c, d, ok := alsaCardDev(cur.ActiveID)
		if !ok {
			return MicTestResult{}, ErrUnknownSource
		}
		script = fmt.Sprintf("exec arecord -q -D plughw:%s,%s -f S16_LE -r 16000 -c 1 -t raw -d %d 2>/dev/null", c, d, micTestSecs)
	}
	sh, err := m.Runner.LookPath("sh")
	if err != nil {
		return MicTestResult{}, ErrNotAvailable
	}
	out, runErr := m.Runner.Run((micTestSecs+3)*time.Second, sh, "-c", script)
	if len(out) < micWindowBytes && runErr != nil {
		return MicTestResult{}, runErr
	}
	return MicLevels([]byte(out)), nil
}

// MicLevels turns raw 16 kHz mono s16le sound into 30 levels (0 to 100, square-root scale so a quiet voice shows).
func MicLevels(pcm []byte) MicTestResult {
	res := MicTestResult{Levels: make([]int, micWindows)}
	for w := 0; w < micWindows; w++ {
		lo, hi := w*micWindowBytes, (w+1)*micWindowBytes
		if hi > len(pcm) {
			hi = len(pcm) &^ 1
		}
		peak := 0
		for i := lo; i+1 < hi; i += 2 {
			v := int(int16(uint16(pcm[i]) | uint16(pcm[i+1])<<8))
			if v < 0 {
				v = -v
			}
			if v > peak {
				peak = v
			}
		}
		lvl := int(math.Round(100 * math.Sqrt(float64(peak)/32768)))
		if lvl > 100 {
			lvl = 100
		}
		res.Levels[w] = lvl
		if lvl > res.Peak {
			res.Peak = lvl
		}
	}
	res.Heard = res.Peak >= 3
	return res
}

// ParsePactlSources extracts inputs from `pactl list sources`; the ".monitor" sources (what plays) are not microphones.
func ParsePactlSources(raw, defaultSource string) []AudioSource {
	out := []AudioSource{}
	var id, desc string
	vol, mute := -1, false
	flush := func() {
		if id == "" || strings.HasSuffix(id, ".monitor") {
			return
		}
		if desc == "" {
			desc = id
		}
		kind := classifyAudioKind(id, desc)
		label := desc
		if kind == "bt" {
			label = "Bluetooth (voz, baja calidad): " + strings.TrimPrefix(desc, "Bluetooth: ")
		}
		out = append(out, AudioSource{ID: id, Label: label, Kind: kind, Default: defaultSource != "" && id == defaultSource, VolumePct: vol, Muted: mute})
	}
	for _, line := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "Source #"):
			flush()
			id, desc, vol, mute = "", "", -1, false
		case strings.HasPrefix(t, "Name:"):
			id = strings.TrimSpace(strings.TrimPrefix(t, "Name:"))
		case strings.HasPrefix(t, "Description:"):
			desc = strings.TrimSpace(strings.TrimPrefix(t, "Description:"))
		case strings.HasPrefix(t, "Mute:"):
			mute = strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(t, "Mute:")), "yes")
		case strings.HasPrefix(t, "Volume:"):
			vol = parseFirstPercent(t, vol)
		}
	}
	flush()
	return out
}

// ParseArecordSources extracts ALSA capture devices from `arecord -l`.
func ParseArecordSources(raw, savedID string) []AudioSource {
	out := []AudioSource{}
	for _, line := range strings.Split(raw, "\n") {
		g := aplayCardDevRe.FindStringSubmatch(strings.TrimSpace(line))
		if len(g) != 7 {
			continue
		}
		id := fmt.Sprintf("alsa:hw:%s,%s", g[1], g[4])
		cardName, devName := strings.TrimSpace(g[3]), strings.TrimSpace(g[6])
		out = append(out, AudioSource{
			ID: id, Label: devName + " (" + cardName + ")", Kind: classifyAudioKind(id, cardName+" "+devName),
			Default: savedID == id, VolumePct: -1,
		})
	}
	return out
}

// alsaCardDev splits "alsa:hw:1,0" into "1" and "0".
func alsaCardDev(id string) (card, dev string, ok bool) {
	if !strings.HasPrefix(id, "alsa:hw:") {
		return "", "", false
	}
	p := strings.Split(strings.TrimPrefix(id, "alsa:hw:"), ",")
	if len(p) != 2 {
		return "", "", false
	}
	if _, e := strconv.Atoi(p[0]); e != nil {
		return "", "", false
	}
	if _, e := strconv.Atoi(p[1]); e != nil {
		return "", "", false
	}
	return p[0], p[1], true
}

func alsaCardOf(id string) (string, bool) {
	c, _, ok := alsaCardDev(id)
	return c, ok
}

// parseFirstBracketPercent reads the first "[NN%]" of an amixer answer.
func parseFirstBracketPercent(raw string, def int) int {
	i := strings.Index(raw, "[")
	for i >= 0 {
		j := strings.Index(raw[i:], "%]")
		if j > 0 {
			if n, err := strconv.Atoi(raw[i+1 : i+j]); err == nil {
				return n
			}
		}
		k := strings.Index(raw[i+1:], "[")
		if k < 0 {
			break
		}
		i += k + 1
	}
	return def
}
