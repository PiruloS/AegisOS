package hardware

import (
	"bytes"
	"encoding/binary"
	"math"
	"time"
)

const beepPath = "/tmp/aegis_beep.wav"

// SetMute silences or restores the active output: pactl when a sound server runs, else amixer (ALSA).
// Error not_available when neither tool exists. The answer carries Muted.
func (m *Service) SetMute(mute bool, statePath string) (AudioStatus, error) {
	flag, word := "0", "unmute"
	if mute {
		flag, word = "1", "mute"
	}
	if pactl, err := m.Runner.LookPath("pactl"); err == nil {
		target := "@DEFAULT_SINK@"
		if cur := m.AudioInfo(statePath); cur.ActiveID != "" {
			target = cur.ActiveID
		}
		if _, err := m.Runner.Run(2*time.Second, pactl, "set-sink-mute", target, flag); err == nil {
			return m.withMute(statePath, mute), nil
		}
	}
	if amixer, err := m.Runner.LookPath("amixer"); err == nil {
		if _, err := m.Runner.Run(2*time.Second, amixer, append(alsaMixerArgs(statePath), "sset", "Master", word)...); err != nil {
			return m.AudioInfo(statePath), err
		}
		return m.withMute(statePath, mute), nil
	}
	return m.AudioInfo(statePath), ErrNotAvailable
}

// withMute reads the status and trusts the command when the sound server does not report the flag (ALSA only).
func (m *Service) withMute(statePath string, want bool) AudioStatus {
	st := m.AudioInfo(statePath)
	if st.Backend == "alsa" {
		st.Muted = want
	}
	return st
}

// TestSound plays a short beep on the active output. Error not_available when there is no player.
func (m *Service) TestSound(statePath string) (AudioStatus, error) {
	player, args := "", []string{}
	if p, err := m.Runner.LookPath("paplay"); err == nil && m.AudioInfo(statePath).Backend != "alsa" {
		player, args = p, []string{beepPath}
	} else if p, err := m.Runner.LookPath("aplay"); err == nil {
		player, args = p, []string{"-q", beepPath}
	}
	if player == "" {
		return m.AudioInfo(statePath), ErrNotAvailable
	}
	if err := m.Runner.WriteFile(beepPath, BeepWAV(), 0o644); err != nil {
		return m.AudioInfo(statePath), err
	}
	_, err := m.Runner.Run(5*time.Second, player, args...)
	return m.AudioInfo(statePath), err
}

// BeepWAV builds a 0.4 s, 880 Hz mono 16-bit tone at 22050 Hz (about 17 KB) with soft edges.
func BeepWAV() []byte {
	const rate, secs, freq = 22050, 0.4, 880.0
	n := int(rate * secs)
	var pcm bytes.Buffer
	for i := 0; i < n; i++ {
		env := math.Min(1, math.Min(float64(i), float64(n-i))/(rate*0.02)) // 20 ms fade in and out
		v := int16(0.4 * 32767 * env * math.Sin(2*math.Pi*freq*float64(i)/rate))
		_ = binary.Write(&pcm, binary.LittleEndian, v)
	}
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+pcm.Len()))
	b.WriteString("WAVEfmt ")
	_ = binary.Write(&b, binary.LittleEndian, uint32(16))
	_ = binary.Write(&b, binary.LittleEndian, uint16(1))      // PCM
	_ = binary.Write(&b, binary.LittleEndian, uint16(1))      // mono
	_ = binary.Write(&b, binary.LittleEndian, uint32(rate))   // sample rate
	_ = binary.Write(&b, binary.LittleEndian, uint32(rate*2)) // byte rate
	_ = binary.Write(&b, binary.LittleEndian, uint16(2))      // block align
	_ = binary.Write(&b, binary.LittleEndian, uint16(16))     // bits
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(pcm.Len()))
	b.Write(pcm.Bytes())
	return b.Bytes()
}
