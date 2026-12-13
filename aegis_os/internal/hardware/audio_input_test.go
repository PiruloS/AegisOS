package hardware

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"aegis/internal/state"
)

const pactlSourcesFake = `Source #1
	Name: alsa_output.pci-0000_00_1f.3.analog-stereo.monitor
	Description: Monitor of Built-in Audio Analog Stereo
	Mute: no
	Volume: front-left: 65536 / 100% / 0.00 dB
Source #2
	Name: alsa_input.usb-Blue_Mic-00.analog-stereo
	Description: Blue Mic USB Audio
	Mute: no
	Volume: front-left: 52428 /  80% / -5.81 dB
Source #3
	Name: bluez_input.AA_BB.0
	Description: Auris
	Mute: yes
	Volume: mono: 30000 /  46% / -20.00 dB
`

func micRunner(t *testing.T) (*simRunner, *Service, string) {
	t.Helper()
	tmp := t.TempDir()
	sp := filepath.Join(tmp, "aegis", "state.json")
	r := &simRunner{
		bins: map[string]string{"pactl": "/usr/bin/pactl", "sh": "/bin/sh"},
		out: map[string]string{
			"pactl info":         "Server Name: PulseAudio (on PipeWire 1.0)\nDefault Source: alsa_input.usb-Blue_Mic-00.analog-stereo\n",
			"pactl list sources": pactlSourcesFake,
		},
	}
	return r, &Service{Runner: r, StateDir: filepath.Dir(sp)}, sp
}

func TestParsePactlSourcesSkipsMonitors(t *testing.T) {
	s := ParsePactlSources(pactlSourcesFake, "alsa_input.usb-Blue_Mic-00.analog-stereo")
	if len(s) != 2 {
		t.Fatalf("want 2 microphones, got %+v", s)
	}
	if !s[0].Default || s[0].Kind != "usb" || s[0].VolumePct != 80 {
		t.Fatalf("usb mic wrong: %+v", s[0])
	}
	if s[1].Kind != "bt" || !s[1].Muted || !strings.Contains(s[1].Label, "voz, baja calidad") {
		t.Fatalf("bluetooth mic wrong: %+v", s[1])
	}
}

func TestAudioInInfoNeverRecords(t *testing.T) {
	r, svc, sp := micRunner(t)
	st := svc.AudioInInfo(sp)
	if !st.Available || st.Backend != "pipewire" || st.ActiveID != "alsa_input.usb-Blue_Mic-00.analog-stereo" || st.VolumePct != 80 {
		t.Fatalf("bad status %+v", st)
	}
	for _, c := range r.calls {
		if strings.Contains(c, "parec") || strings.Contains(c, "arecord -q") || strings.HasPrefix(c, "sh ") {
			t.Fatalf("listing opened the microphone: %s", c)
		}
	}
}

func TestNoMicrophone(t *testing.T) {
	r, svc, sp := micRunner(t)
	r.out["pactl list sources"] = "Source #1\n\tName: x.monitor\n\tDescription: m\n"
	st := svc.AudioInInfo(sp)
	if st.Available || len(st.Sources) != 0 {
		t.Fatalf("a monitor is not a microphone: %+v", st)
	}
	if _, err := svc.SelectAudioSource("x", sp); !errors.Is(err, ErrNoSource) {
		t.Fatalf("want no_source, got %v", err)
	}
	if _, err := svc.MicTest(sp); !errors.Is(err, ErrNoSource) {
		t.Fatalf("test without mic must fail with no_source, got %v", err)
	}
	for _, c := range r.calls {
		if strings.HasPrefix(c, "sh ") {
			t.Fatalf("recorded without a microphone: %s", c)
		}
	}
}

func TestSelectVolumeMutePulse(t *testing.T) {
	r, svc, sp := micRunner(t)
	r.out["pactl list short source-outputs"] = "7\t1\t2\n"
	if _, err := svc.SelectAudioSource("nope", sp); !errors.Is(err, ErrUnknownSource) {
		t.Fatalf("want unknown_source, got %v", err)
	}
	if _, err := svc.SelectAudioSource("bluez_input.AA_BB.0", sp); err != nil {
		t.Fatal(err)
	}
	if state.Load(sp).AudioInDevice != "bluez_input.AA_BB.0" {
		t.Fatal("choice not saved")
	}
	joined := strings.Join(r.calls, "|")
	for _, want := range []string{"pactl set-default-source bluez_input.AA_BB.0", "pactl move-source-output 7 bluez_input.AA_BB.0"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %s", want, joined)
		}
	}
	if _, err := svc.SetInputVolume(101, sp); !errors.Is(err, ErrBadPercent) {
		t.Fatalf("want bad_percent, got %v", err)
	}
	if _, err := svc.SetInputVolume(55, sp); err != nil || state.Load(sp).AudioInVolume != 55 {
		t.Fatalf("volume: %v %d", err, state.Load(sp).AudioInVolume)
	}
	if _, err := svc.SetInputMute(true, sp); err != nil {
		t.Fatal(err)
	}
	joined = strings.Join(r.calls, "|")
	if !strings.Contains(joined, "set-source-volume alsa_input.usb-Blue_Mic-00.analog-stereo 55%") && !strings.Contains(joined, "set-source-volume bluez_input.AA_BB.0 55%") {
		t.Fatalf("no volume call: %s", joined)
	}
	if !strings.Contains(joined, "set-source-mute") || strings.Contains(string(mustJSON(state.Load(sp))), "mute") {
		t.Fatalf("mute call missing or saved: %s", joined)
	}
}

func mustJSON(s state.State) []byte {
	b, _ := json.Marshal(s)
	return b
}

func TestAlsaOnlyAsymAndMixer(t *testing.T) {
	tmp := t.TempDir()
	sp := filepath.Join(tmp, "aegis", "state.json")
	r := &simRunner{
		bins: map[string]string{"aplay": "/bin/aplay", "arecord": "/bin/arecord", "amixer": "/bin/amixer"},
		out: map[string]string{
			"aplay -l":                 "card 0: PCH [HDA Intel PCH], device 3: HDMI 0 [HDMI 0]\n",
			"arecord -l":               "card 1: Mic [USB Mic], device 0: USB Audio [USB Audio]\n",
			"amixer -c 1 sget Capture": "  Front Left: Capture 40 [62%] [on]\n",
		},
	}
	svc := &Service{Runner: r, StateDir: filepath.Dir(sp)}
	st := svc.AudioInInfo(sp)
	if !st.Available || st.Backend != "alsa" || st.ActiveID != "alsa:hw:1,0" || st.VolumePct != 62 {
		t.Fatalf("alsa status %+v", st)
	}
	if _, err := svc.SelectAudioSink("alsa:hw:0,3", sp); err != nil {
		t.Fatal(err)
	}
	rc := r.files[filepath.Join(tmp, ".asoundrc")]
	if !strings.Contains(rc, "type asym") || !strings.Contains(rc, `"hw:0,3"`) || !strings.Contains(rc, `"hw:1,0"`) {
		t.Fatalf("output choice must keep the capture side: %q", rc)
	}
	if _, err := svc.SetInputMute(true, sp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(r.calls, "|"), "amixer -c 1 sset Capture nocap") {
		t.Fatalf("calls %v", r.calls)
	}
	// Output volume must go to the card of the chosen output, not to card 0 by luck.
	if _, err := svc.SetVolume(40, sp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(r.calls, "|"), "amixer -c 0 sset Master 40%") {
		t.Fatalf("calls %v", r.calls)
	}
}

func pcmTone(n int, amp int16) string {
	b := make([]byte, n*2)
	for i := 0; i < n; i++ {
		binary.LittleEndian.PutUint16(b[i*2:], uint16(amp))
	}
	return string(b)
}

func TestMicTestLevelsInMemory(t *testing.T) {
	r, svc, sp := micRunner(t)
	script := "exec timeout 3 parec --device=alsa_input.usb-Blue_Mic-00.analog-stereo --format=s16le --rate=16000 --channels=1 --raw 2>/dev/null"
	// 1 s of silence, 2 s of loud sound
	r.out["sh -c "+script] = pcmTone(16000, 0) + pcmTone(32000, 16000)
	res, err := svc.MicTest(sp)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Levels) != 30 || res.Levels[0] != 0 || res.Levels[29] < 60 || !res.Heard {
		t.Fatalf("levels %+v", res)
	}
	if svc.micBusy {
		t.Fatal("busy flag left on")
	}
	r.out["sh -c "+script] = pcmTone(48000, 0)
	if res, _ = svc.MicTest(sp); res.Heard || res.Peak != 0 {
		t.Fatalf("silence must not be heard: %+v", res)
	}
	svc.micBusy = true
	if _, err := svc.MicTest(sp); !errors.Is(err, ErrMicBusy) {
		t.Fatalf("second test must be busy, got %v", err)
	}
}
