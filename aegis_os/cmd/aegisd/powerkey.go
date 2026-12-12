package main

// Power button of the keyboard / PC (0.8.1). aegisd reads KEY_POWER from /dev/input/event* (internal/powerkey).
//
// CONTRACT WITH THE TV
//
//	{"cmd":"power_key"}          -> {"ok":true,"power_key":{"seq":N,"asking":bool,"acked":bool,"seconds_left":S,"devices":D}}
//	{"cmd":"power_key_ack"}      -> same answer. The TV sends it once it shows "Â¿Apagar?".
//	{"cmd":"power_key_cancel"}   -> same answer. The TV sends it when the user says no. Closes the question.
//
// How it works:
//  1. The button is pressed: seq grows by 1 and asking=true (the TV polls power_key about every 500 ms and shows
//     "Â¿Apagar el equipo?" when asking is true and it has not shown this seq yet).
//  2. The TV answers power_key_ack at once. If aegisd gets NO ack in 4 s (old TV, game on screen) it powers off
//     by itself. So the button always works.
//  3. With the ack the question stays open 20 s (seconds_left). Then:
//     - yes in the TV: the TV sends {"cmd":"power_action","action":"poweroff"} (no change),
//     - the button pressed again: aegisd powers off by itself,
//     - no in the TV: power_key_cancel,
//     - 20 s without answer: aegisd powers off by itself (0.8.2: the button must always turn the PC off).
//  4. Presses closer than 1 s are one press.
// devices = how many power-key devices aegisd reads (0 = the button cannot be seen: do not offer anything).

import (
	"encoding/json"
	"log"
	"strings"
	"sync"
	"time"

	"aegis/internal/powerkey"
)

const (
	powerKeyAckWait  = 4 * time.Second
	powerKeyAskWait  = 20 * time.Second
	powerKeyDebounce = time.Second
)

type powerKeyState struct {
	mu       sync.Mutex
	seq      int
	asking   bool
	acked    bool
	deadline time.Time
	lastKey  time.Time
	gen      int
	now      func() time.Time
	poweroff func()
	watcher  *powerkey.Watcher
	ackWait  time.Duration
	askWait  time.Duration
}

var powerKeyCur *powerKeyState

func newPowerKeyState(poweroff func()) *powerKeyState {
	return &powerKeyState{now: time.Now, poweroff: poweroff, ackWait: powerKeyAckWait, askWait: powerKeyAskWait}
}

// initPowerKey starts the reader of the power button.
func initPowerKey() {
	k := newPowerKeyState(func() { systemPowerAction("poweroff") })
	k.watcher = &powerkey.Watcher{OnPress: k.press}
	powerKeyCur = k
	go k.watcher.Run(make(chan struct{}))
	log.Printf("aegisd: power button reader started")
}

// press is called for every KEY_POWER press.
func (k *powerKeyState) press() {
	k.mu.Lock()
	t := k.now()
	if !k.lastKey.IsZero() && t.Sub(k.lastKey) < powerKeyDebounce {
		k.mu.Unlock()
		return
	}
	k.lastKey = t
	if k.asking {
		// second press while asking: yes
		k.asking, k.gen = false, k.gen+1
		k.mu.Unlock()
		log.Printf("aegisd: power button: pressed again while asking, powering off")
		k.poweroff()
		return
	}
	k.seq++
	log.Printf("aegisd: power button: press %d, asking the TV", k.seq)
	k.asking, k.acked = true, false
	k.gen++
	gen := k.gen
	k.deadline = t.Add(k.ackWait)
	k.mu.Unlock()
	time.AfterFunc(k.ackWait, func() { k.expire(gen) })
}

// expire runs ackWait after a press (no ack: power off) or askWait after the ack (nobody answered: close).
func (k *powerKeyState) expire(gen int) {
	k.mu.Lock()
	if !k.asking || k.gen != gen {
		k.mu.Unlock()
		return
	}
	acked := k.acked
	k.asking, k.gen = false, k.gen+1
	k.mu.Unlock()
	// 0.8.2: no answer always powers off. Without ack (old TV, game on screen) after 4 s; with ack after 20 s.
	log.Printf("aegisd: power button: no answer (acked=%v), powering off", acked)
	k.poweroff()
}

func (k *powerKeyState) ack() {
	k.mu.Lock()
	if !k.asking || k.acked {
		k.mu.Unlock()
		return
	}
	k.acked = true
	log.Printf("aegisd: power button: the TV shows the question")
	k.gen++
	gen := k.gen
	k.deadline = k.now().Add(k.askWait)
	k.mu.Unlock()
	time.AfterFunc(k.askWait, func() { k.expire(gen) })
}

func (k *powerKeyState) cancel() {
	k.mu.Lock()
	was := k.asking
	k.asking, k.acked, k.gen = false, false, k.gen+1
	k.mu.Unlock()
	if was {
		log.Printf("aegisd: power button: the user said no")
	}
}

// PowerKeyView is the "power_key" object of the answer.
type PowerKeyView struct {
	Seq         int  `json:"seq"`
	Asking      bool `json:"asking"`
	Acked       bool `json:"acked"`
	SecondsLeft int  `json:"seconds_left"`
	Devices     int  `json:"devices"`
}

func (k *powerKeyState) view() PowerKeyView {
	k.mu.Lock()
	defer k.mu.Unlock()
	v := PowerKeyView{Seq: k.seq, Asking: k.asking, Acked: k.acked}
	if k.asking {
		if left := k.deadline.Sub(k.now()); left > 0 {
			v.SecondsLeft = int((left + time.Second - 1) / time.Second)
		}
	}
	if k.watcher != nil {
		v.Devices = k.watcher.Count()
	}
	return v
}

func powerKeyCommand(line string) []byte {
	var req struct {
		Cmd string `json:"cmd"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &req); err != nil {
		return marshalLine(map[string]any{"ok": false, "error": "invalid json"})
	}
	k := powerKeyCur
	if k == nil {
		k = newPowerKeyState(func() {})
	}
	switch req.Cmd {
	case "power_key_ack":
		k.ack()
	case "power_key_cancel":
		k.cancel()
	}
	return marshalLine(map[string]any{"ok": true, "cmd": req.Cmd, "version": Version, "phase": Phase, "power_key": k.view()})
}
