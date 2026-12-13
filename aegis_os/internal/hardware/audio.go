package hardware

import (
	"fmt"
	"log"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"aegis/internal/state"
)

var aplayCardDevRe = regexp.MustCompile(`^card\s+(\d+):\s+([^\[]+)\[([^\]]+)\],\s+device\s+(\d+):\s+([^\[]+)\[([^\]]+)\]`)

// AudioSink describes one selectable output device (HDMI, Analog Jack, Bluetooth, or ALSA hw).
type AudioSink struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Kind      string `json:"kind"` // hdmi, analog, bt, usb, other
	Default   bool   `json:"default"`
	VolumePct int    `json:"-"`
	Muted     bool   `json:"-"`
}

// AudioStatus exposes active sound server backend, sinks, and volume level.
type AudioStatus struct {
	Backend   string      `json:"backend"` // pipewire, pulseaudio, alsa
	ActiveID  string      `json:"active_id,omitempty"`
	ActiveLbl string      `json:"active_label,omitempty"`
	VolumePct int         `json:"volume_pct"`
	Muted     bool        `json:"muted"`
	Sinks     []AudioSink `json:"sinks,omitempty"`
}

func classifyAudioKind(id, desc string) string {
	low := strings.ToLower(id + " " + desc)
	switch {
	case strings.Contains(low, "bluez"):
		return "bt"
	case strings.Contains(low, "hdmi") || strings.Contains(low, "displayport"):
		return "hdmi"
	case strings.Contains(low, "usb"):
		return "usb"
	case strings.Contains(low, "analog") || strings.Contains(low, "headphone") || strings.Contains(low, "speaker") || strings.Contains(low, "intel-hda") || strings.Contains(low, "alc"):
		return "analog"
	default:
		return "other"
	}
}

func friendlySinkLabel(kind, rawDesc string) string {
	desc := strings.TrimSpace(rawDesc)
	switch kind {
	case "hdmi":
		if strings.Contains(strings.ToLower(desc), "hdmi") {
			return desc
		}
		return "HDMI (" + desc + ")"
	case "bt":
		return "Bluetooth: " + desc
	case "analog":
		if strings.Contains(strings.ToLower(desc), "analog") {
			return "Jack 3.5mm Analogico"
		}
		return desc
	default:
		return desc
	}
}

// AudioInfo inspects PipeWire / PulseAudio sinks via pactl, falling back to ALSA `aplay -l`.
func (m *Service) AudioInfo(statePath string) AudioStatus {
	st := AudioStatus{Backend: "alsa", VolumePct: 100}
	saved := state.Load(statePath).AudioDevice

	if pactl, err := m.Runner.LookPath("pactl"); err == nil {
		if infoOut, err := m.Runner.Run(3*time.Second, pactl, "info"); err == nil {
			if strings.Contains(strings.ToLower(infoOut), "pipewire") {
				st.Backend = "pipewire"
			} else if strings.Contains(strings.ToLower(infoOut), "server name:") {
				st.Backend = "pulseaudio"
			}
			defSink := ""
			for _, line := range strings.Split(infoOut, "\n") {
				if strings.HasPrefix(line, "Default Sink:") {
					defSink = strings.TrimSpace(strings.TrimPrefix(line, "Default Sink:"))
				}
			}
			sinksOut, _ := m.Runner.Run(3*time.Second, pactl, "list", "sinks")
			st.Sinks = ParsePactlSinks(sinksOut, defSink)
			gotVol := false
			for _, s := range st.Sinks {
				if s.Default {
					st.ActiveID = s.ID
					st.ActiveLbl = s.Label
					st.Muted = s.Muted
					if s.VolumePct >= 0 {
						st.VolumePct = s.VolumePct
						gotVol = true
					}
				}
			}
			if !gotVol {
				if volOut, err := m.Runner.Run(2*time.Second, pactl, "get-sink-volume", "@DEFAULT_SINK@"); err == nil {
					st.VolumePct = parseFirstPercent(volOut, 100)
				}
			}
		}
	}

	if len(st.Sinks) == 0 {
		if aplay, err := m.Runner.LookPath("aplay"); err == nil {
			if out, err := m.Runner.Run(3*time.Second, aplay, "-l"); err == nil {
				st.Sinks = ParseAplaySinks(out, saved)
				for _, s := range st.Sinks {
					if s.Default {
						st.ActiveID = s.ID
						st.ActiveLbl = s.Label
					}
				}
			}
		}
	}
	if st.ActiveLbl == "" && len(st.Sinks) > 0 {
		st.Sinks[0].Default = true
		st.ActiveID = st.Sinks[0].ID
		st.ActiveLbl = st.Sinks[0].Label
	}
	return st
}

// SelectAudioSink switches default audio output (PipeWire/Pulse via pactl or ALSA ~/.asoundrc) and persists it.
func (m *Service) SelectAudioSink(sinkID, statePath string) (AudioStatus, error) {
	sinkID = strings.TrimSpace(sinkID)
	alsaOut := false
	if sinkID == "" {
		return m.AudioInfo(statePath), fmt.Errorf("empty_sink_id")
	}
	if strings.HasPrefix(sinkID, "alsa:hw:") {
		parts := strings.Split(strings.TrimPrefix(sinkID, "alsa:hw:"), ",")
		if len(parts) != 2 {
			return m.AudioInfo(statePath), fmt.Errorf("invalid_alsa_id")
		}
		card, err1 := strconv.Atoi(parts[0])
		dev, err2 := strconv.Atoi(parts[1])
		if err1 != nil || err2 != nil || card < 0 || dev < 0 {
			return m.AudioInfo(statePath), fmt.Errorf("invalid_alsa_numbers")
		}
		_, _ = card, dev
		alsaOut = true // ~/.asoundrc is written after the choice is saved (writeAsound reads both directions)
	} else {
		pactl, err := m.Runner.LookPath("pactl")
		if err != nil {
			return m.AudioInfo(statePath), fmt.Errorf("pactl_missing")
		}
		if out, err := m.Runner.Run(3*time.Second, pactl, "set-default-sink", sinkID); err != nil {
			return m.AudioInfo(statePath), fmt.Errorf("set_default_sink_failed: %s", strings.TrimSpace(out))
		}
		if inputs, err := m.Runner.Run(2*time.Second, pactl, "list", "short", "sink-inputs"); err == nil {
			for _, line := range strings.Split(inputs, "\n") {
				f := strings.Fields(line)
				if len(f) > 0 {
					_, _ = m.Runner.Run(2*time.Second, pactl, "move-sink-input", f[0], sinkID)
				}
			}
		}
	}

	st := state.Load(statePath)
	st.AudioDevice = sinkID
	if err := state.SaveAtomic(st, statePath); err != nil {
		log.Printf("hardware: saving audio device: %v", err)
		return m.AudioInfo(statePath), err
	}
	if alsaOut {
		if err := m.writeAsound(statePath); err != nil {
			return m.AudioInfo(statePath), err
		}
	}
	return m.AudioInfo(statePath), nil
}

// writeAsound writes ~/.asoundrc with the saved output AND input apart (type asym), so choosing a speaker (HDMI has
// no capture) never breaks the microphone. A direction that was not chosen takes the first device `aplay -l` or
// `arecord -l` lists. With no capture device at all the old playback-only file is written.
func (m *Service) writeAsound(statePath string) error {
	st := state.Load(statePath)
	pc, pd, pok := alsaCardDev(st.AudioDevice)
	cc, cd, cok := alsaCardDev(st.AudioInDevice)
	if !pok {
		if p, err := m.Runner.LookPath("aplay"); err == nil {
			if out, err := m.Runner.Run(3*time.Second, p, "-l"); err == nil {
				if s := ParseAplaySinks(out, ""); len(s) > 0 {
					pc, pd, pok = alsaCardDev(s[0].ID)
				}
			}
		}
	}
	if !cok {
		if p, err := m.Runner.LookPath("arecord"); err == nil {
			if out, err := m.Runner.Run(3*time.Second, p, "-l"); err == nil {
				if s := ParseArecordSources(out, ""); len(s) > 0 {
					cc, cd, cok = alsaCardDev(s[0].ID)
				}
			}
		}
	}
	var asound string
	switch {
	case pok && cok:
		asound = fmt.Sprintf("pcm.!default {\n  type asym\n  playback.pcm {\n    type plug\n    slave.pcm \"hw:%s,%s\"\n  }\n  capture.pcm {\n    type plug\n    slave.pcm \"hw:%s,%s\"\n  }\n}\nctl.!default {\n  type hw\n  card %s\n}\n", pc, pd, cc, cd, pc)
	case pok:
		asound = fmt.Sprintf("pcm.!default {\n  type plug\n  slave.pcm \"hw:%s,%s\"\n}\nctl.!default {\n  type hw\n  card %s\n}\n", pc, pd, pc)
	case cok:
		asound = fmt.Sprintf("pcm.!default {\n  type asym\n  playback.pcm \"plughw:0,0\"\n  capture.pcm {\n    type plug\n    slave.pcm \"hw:%s,%s\"\n  }\n}\n", cc, cd)
	default:
		return nil
	}
	home := filepath.Dir(filepath.Dir(statePath))
	if statePath == "" || home == "." {
		home = "/home/tc"
	}
	return m.Runner.WriteFile(filepath.Join(home, ".asoundrc"), []byte(asound), 0o644)
}

// alsaMixerArgs gives "-c N" for the card of the saved ALSA output, so amixer does not touch card 0 by mistake.
func alsaMixerArgs(statePath string) []string {
	if c, ok := alsaCardOf(state.Load(statePath).AudioDevice); ok {
		return []string{"-c", c}
	}
	return nil
}

// SetVolume adjusts output volume cleanly between 0% and 100%.
func (m *Service) SetVolume(pct int, statePath string) (AudioStatus, error) {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	if pactl, err := m.Runner.LookPath("pactl"); err == nil {
		target := "@DEFAULT_SINK@"
		if cur := m.AudioInfo(statePath); cur.ActiveID != "" {
			target = cur.ActiveID
		}
		if _, err := m.Runner.Run(2*time.Second, pactl, "set-sink-volume", target, fmt.Sprintf("%d%%", pct)); err == nil {
			return m.AudioInfo(statePath), nil
		}
	}
	if amixer, err := m.Runner.LookPath("amixer"); err == nil {
		_, err = m.Runner.Run(2*time.Second, amixer, append(alsaMixerArgs(statePath), "sset", "Master", fmt.Sprintf("%d%%", pct))...)
		return m.AudioInfo(statePath), err
	}
	return m.AudioInfo(statePath), fmt.Errorf("no_mixer_tool")
}

// ParsePactlSinks extracts output sinks from `pactl list sinks`.
func ParsePactlSinks(raw, defaultSink string) []AudioSink {
	var out []AudioSink
	var curID, curDesc string
	curVol, curMute := -1, false
	flush := func() {
		if curID == "" {
			return
		}
		if curDesc == "" {
			curDesc = curID
		}
		kind := classifyAudioKind(curID, curDesc)
		out = append(out, AudioSink{
			ID:        curID,
			Label:     friendlySinkLabel(kind, curDesc),
			Kind:      kind,
			Default:   defaultSink != "" && curID == defaultSink,
			VolumePct: curVol,
			Muted:     curMute,
		})
	}
	for _, line := range strings.Split(raw, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "Sink #") {
			flush()
			curID, curDesc, curVol, curMute = "", "", -1, false
		} else if strings.HasPrefix(trim, "Name:") {
			curID = strings.TrimSpace(strings.TrimPrefix(trim, "Name:"))
		} else if strings.HasPrefix(trim, "Description:") {
			curDesc = strings.TrimSpace(strings.TrimPrefix(trim, "Description:"))
		} else if strings.HasPrefix(trim, "Mute:") {
			curMute = strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(trim, "Mute:")), "yes")
		} else if strings.HasPrefix(trim, "Volume:") {
			curVol = parseFirstPercent(trim, curVol)
		}
	}
	flush()
	return out
}

// ParseAplaySinks extracts ALSA playback devices from `aplay -l`.
func ParseAplaySinks(raw, savedID string) []AudioSink {
	var out []AudioSink
	for _, line := range strings.Split(raw, "\n") {
		m := aplayCardDevRe.FindStringSubmatch(strings.TrimSpace(line))
		if len(m) != 7 {
			continue
		}
		card, dev := m[1], m[4]
		cardName, devName := strings.TrimSpace(m[3]), strings.TrimSpace(m[6])
		id := fmt.Sprintf("alsa:hw:%s,%s", card, dev)
		kind := classifyAudioKind(id, cardName+" "+devName)
		out = append(out, AudioSink{
			ID:      id,
			Label:   friendlySinkLabel(kind, devName+" ("+cardName+")"),
			Kind:    kind,
			Default: savedID == id,
		})
	}
	return out
}

func parseFirstPercent(raw string, def int) int {
	for _, tok := range strings.Fields(raw) {
		if strings.HasSuffix(tok, "%") {
			if n, err := strconv.Atoi(strings.TrimSuffix(tok, "%")); err == nil {
				return n
			}
		}
	}
	return def
}
