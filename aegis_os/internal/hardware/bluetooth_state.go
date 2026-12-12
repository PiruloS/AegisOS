package hardware

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"
)

// BTState is where the last Bluetooth action stands. The TV draws one screen per state.
type BTState string

const (
	BTStateIdle       BTState = "idle"       // nothing going on
	BTStateSearching  BTState = "searching"  // scanning for pads
	BTStateFound      BTState = "found"      // the scan saw at least one device
	BTStatePairing    BTState = "pairing"    // pairing with one device
	BTStatePaired     BTState = "paired"     // paired, not yet connected
	BTStateConnecting BTState = "connecting" // connecting to a paired device
	BTStateConnected  BTState = "connected"  // done
	BTStateFailed     BTState = "failed"     // see Cause
)

// BTCause says why a BTStateFailed happened.
type BTCause string

const (
	BTCauseNoAdapter BTCause = "no_adapter" // no Bluetooth adapter, or no bluetoothctl
	BTCauseRejected  BTCause = "rejected"   // the pad refused (wrong PIN, not in pairing mode, auth failed)
	BTCauseTimeout   BTCause = "timeout"    // a bluetoothctl call ran out of time
	BTCauseNotFound  BTCause = "not_found"  // the scan saw nothing, or the device is gone
	BTCauseBadMAC    BTCause = "invalid_mac"
	BTCauseOther     BTCause = "other"
)

// BTStep is the state of the last Bluetooth action, as data. Code is stable: the TV may translate by Code and
// ignore MsgES / MsgEN. Msg* is one short sentence that says what happened and what to do.
type BTStep struct {
	State BTState `json:"state"`
	Cause BTCause `json:"cause,omitempty"`
	Code  string  `json:"code"`
	MAC   string  `json:"mac,omitempty"`
	Name  string  `json:"name,omitempty"`
	MsgES string  `json:"msg_es"`
	MsgEN string  `json:"msg_en"`
	// Seq grows on every change, so a poller can tell "same state again" from "nothing new".
	Seq int64 `json:"seq"`
	// Time is when the step was set, in Unix seconds. The daemon reports a step older than btStepMaxAge as idle.
	Time int64 `json:"time,omitempty"`
}

// btStepMaxAge is how long a step is shown. After that it is old news ("connected" after the pad went off).
const btStepMaxAge = 60 * time.Second

// btNow is the clock of the steps (tests replace it).
var btNow = time.Now

// btBudget is the most a connect may take, from the first bluetoothctl call to the last one.
const btBudget = 30 * time.Second

type btText struct{ es, en string }

var btTexts = map[string]btText{
	"bt_idle":               {"", ""},
	"bt_searching":          {"Buscando mandos. Pon el mando en modo de emparejar.", "Searching. Put the pad in pairing mode."},
	"bt_found":              {"Encontrado. Elige tu mando de la lista.", "Found. Pick your pad from the list."},
	"bt_pairing":            {"Emparejando. No apagues el mando.", "Pairing. Keep the pad on."},
	"bt_paired":             {"Emparejado. Ahora se conecta.", "Paired. Connecting next."},
	"bt_connecting":         {"Conectando.", "Connecting."},
	"bt_connected":          {"Conectado. Ya puedes jugar.", "Connected. You can play."},
	"bt_failed_no_adapter":  {"No hay Bluetooth. Pon un adaptador USB y reinicia.", "No Bluetooth. Plug in a USB adapter and restart."},
	"bt_failed_rejected":    {"El mando dijo que no. Ponlo de nuevo en modo de emparejar y prueba otra vez.", "The pad refused. Put it in pairing mode again and retry."},
	"bt_failed_timeout":     {"Tardó mucho. Acerca el mando y prueba otra vez.", "It took too long. Move the pad closer and retry."},
	"bt_failed_not_found":   {"No veo el mando. Ponlo en modo de emparejar y busca otra vez.", "Pad not seen. Put it in pairing mode and search again."},
	"bt_failed_invalid_mac": {"Dirección no válida. Busca otra vez y elige de la lista.", "Invalid address. Search again and pick from the list."},
	"bt_failed_other":       {"No se pudo. Apaga y enciende el mando y prueba otra vez.", "It failed. Turn the pad off and on and retry."},
}

// NewBTStep builds the step for a state (and cause when failed), with its code and both messages.
func NewBTStep(state BTState, cause BTCause) BTStep {
	code := "bt_" + string(state)
	if state == BTStateFailed {
		if cause == "" {
			cause = BTCauseOther
		}
		code += "_" + string(cause)
	}
	t, ok := btTexts[code]
	if !ok {
		t = btTexts["bt_failed_other"]
	}
	return BTStep{State: state, Cause: cause, Code: code, MsgES: t.es, MsgEN: t.en}
}

// btOps keeps the last step; it lives in Service so a poller can read it while a call blocks.
type btOps struct {
	mu   sync.Mutex
	step BTStep
	seq  int64
}

func (m *Service) ops() *btOps { return &m.bt }

func (m *Service) setBT(state BTState, cause BTCause, mac, name string) BTStep {
	o := m.ops()
	o.mu.Lock()
	defer o.mu.Unlock()
	o.seq++
	s := NewBTStep(state, cause)
	s.MAC, s.Name, s.Seq, s.Time = mac, name, o.seq, btNow().Unix()
	o.step = s
	return s
}

// BTStepNow returns the last Bluetooth step. It never blocks on a running bluetoothctl call.
func (m *Service) BTStepNow() BTStep {
	o := m.ops()
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.step.Time != 0 && o.step.State != BTStateIdle && btNow().Sub(time.Unix(o.step.Time, 0)) > btStepMaxAge {
		idle := NewBTStep(BTStateIdle, "")
		idle.Seq, idle.Time = o.seq, o.step.Time
		return idle
	}
	return o.step
}

// btName looks a MAC up in a device list; it falls back to the MAC itself.
func btName(devs []BTDevice, mac string) string {
	for _, d := range devs {
		if d.MAC == mac {
			return d.Name
		}
	}
	return mac
}

// classifyBT turns the text and error of one bluetoothctl call into a failure cause. ok = the call worked.
func classifyBT(out string, err error) (cause BTCause, ok bool) {
	low := strings.ToLower(out)
	switch {
	case strings.Contains(low, "successful"), strings.Contains(low, "alreadyexists"), strings.Contains(low, "already exists"),
		strings.Contains(low, "already paired"):
		return "", true
	case errors.Is(err, context.DeadlineExceeded):
		return BTCauseTimeout, false
	case strings.Contains(low, "not available"), strings.Contains(low, "does not exist"):
		return BTCauseNotFound, false
	case strings.Contains(low, "authentication"), strings.Contains(low, "rejected"), strings.Contains(low, "canceled"),
		strings.Contains(low, "cancelled"), strings.Contains(low, "failed to pair"), strings.Contains(low, "connectionattemptfailed"),
		strings.Contains(low, "failed to connect"):
		return BTCauseRejected, false
	}
	if err != nil {
		return BTCauseOther, false
	}
	return "", true
}

// btReady checks the adapter and powers it on. It records a failed step when there is none.
func (m *Service) btReady() (btctl string, ok bool) { return m.btReadyT(3 * time.Second) }

// btReadyT is btReady with a time limit for each of its two calls.
func (m *Service) btReadyT(per time.Duration) (btctl string, ok bool) {
	btctl, err := m.Runner.LookPath("bluetoothctl")
	if err != nil {
		m.setBT(BTStateFailed, BTCauseNoAdapter, "", "")
		return "", false
	}
	hcis, _ := m.Runner.Glob("/sys/class/bluetooth/hci*")
	show, _ := m.Runner.Run(per, btctl, "show")
	if len(hcis) == 0 && !strings.Contains(show, "Controller ") {
		m.setBT(BTStateFailed, BTCauseNoAdapter, "", "")
		return "", false
	}
	_, _ = m.Runner.Run(per, btctl, "power", "on")
	return btctl, true
}

// ScanBTState is ScanBT with states: searching, then found or failed (no_adapter, not_found, timeout).
func (m *Service) ScanBTState(seconds int) (BTStatus, BTStep) {
	if seconds <= 0 || seconds > 15 {
		seconds = 5
	}
	btctl, ok := m.btReady()
	if !ok {
		return m.BTInfo(), m.BTStepNow()
	}
	m.setBT(BTStateSearching, "", "", "")
	out, err := m.Runner.Run(time.Duration(seconds+3)*time.Second, btctl, "--timeout", strconv.Itoa(seconds), "scan", "on")
	st := m.BTInfo()
	if len(st.Devices) > 0 {
		m.setBT(BTStateFound, "", "", "")
	} else if errors.Is(err, context.DeadlineExceeded) {
		m.setBT(BTStateFailed, BTCauseTimeout, "", "")
	} else if cause, good := classifyBT(out, err); !good && cause == BTCauseOther {
		m.setBT(BTStateFailed, BTCauseOther, "", "")
	} else {
		m.setBT(BTStateFailed, BTCauseNotFound, "", "")
	}
	st.Op = m.BTStepNow()
	return st, st.Op
}

// ConnectBTState is ConnectBT with states: pairing, paired, connecting, connected, or failed with a cause.
// The whole call stays inside btBudget (30 s): every bluetoothctl call gets what is left, and when nothing is
// left the step ends as failed / timeout. Whatever the way out, the last step is final (never "pairing").
func (m *Service) ConnectBTState(mac string) (BTStatus, BTStep) {
	mac = strings.ToUpper(strings.TrimSpace(mac))
	if !macPattern.MatchString(mac) {
		m.setBT(BTStateFailed, BTCauseBadMAC, "", "")
		return m.BTInfo(), m.BTStepNow()
	}
	const reserve = 4 * time.Second // the closing status read: 4 calls of 1 s
	deadline := btNow().Add(btBudget)
	// within gives a call its limit: max, or what is left of the budget minus the reserve. ok=false: no time.
	within := func(max time.Duration) (time.Duration, bool) {
		left := deadline.Sub(btNow()) - reserve
		if left < time.Second {
			return 0, false
		}
		if left < max {
			return left, true
		}
		return max, true
	}
	done := func() (BTStatus, BTStep) {
		st := m.btInfoT(time.Second)
		st.Op = m.BTStepNow()
		return st, st.Op
	}
	btctl, ok := m.btReadyT(2 * time.Second)
	if !ok {
		return done()
	}
	name := mac
	if d, ok := within(2 * time.Second); ok {
		out, _ := m.Runner.Run(d, btctl, "devices")
		name = btName(MergeBTDevices(out, "", ""), mac)
	}
	fail := func(c BTCause) (BTStatus, BTStep) {
		m.setBT(BTStateFailed, c, mac, name)
		return done()
	}
	if d, ok := within(2 * time.Second); ok {
		_, _ = m.Runner.Run(d, btctl, "trust", mac)
	}
	m.setBT(BTStatePairing, "", mac, name)
	d, ok := within(10 * time.Second)
	if !ok {
		return fail(BTCauseTimeout)
	}
	pout, perr := m.Runner.Run(d, btctl, "pair", mac)
	if cause, good := classifyBT(pout, perr); !good && (cause == BTCauseRejected || cause == BTCauseTimeout || cause == BTCauseNotFound) {
		return fail(cause)
	}
	m.setBT(BTStatePaired, "", mac, name)
	m.setBT(BTStateConnecting, "", mac, name)
	d, ok = within(10 * time.Second)
	if !ok {
		return fail(BTCauseTimeout)
	}
	cout, cerr := m.Runner.Run(d, btctl, "connect", mac)
	if cause, good := classifyBT(cout, cerr); !good {
		return fail(cause)
	}
	m.setBT(BTStateConnected, "", mac, name)
	return done()
}
