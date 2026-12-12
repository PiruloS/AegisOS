package hardware

import (
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"aegis/internal/state"
)

// Display modes, named like the Windows "Project" menu: only the main screen, duplicate, extend, only the second screen.
const (
	DisplayPrimaryOnly   = "primary_only"
	DisplayDuplicate     = "duplicate"
	DisplayExtend        = "extend"
	DisplaySecondaryOnly = "secondary_only"
)

// displayRevertAfter is how long a change waits for the user's confirmation before the old layout comes back.
var displayRevertAfter = 15 * time.Second

// DisplayMode is one resolution of an output with the refresh rates it supports.
type DisplayMode struct {
	Size      string    `json:"size"` // "1920x1080"
	Width     int       `json:"width"`
	Height    int       `json:"height"`
	Rates     []float64 `json:"rates"`
	Current   bool      `json:"current"`
	Preferred bool      `json:"preferred"`
}

// DisplayOutput is one connector (HDMI-1, eDP-1...) as xrandr reports it.
type DisplayOutput struct {
	Name      string        `json:"name"`
	Connected bool          `json:"connected"`
	Primary   bool          `json:"primary"`
	Active    bool          `json:"active"` // currently showing an image
	X         int           `json:"x"`
	Y         int           `json:"y"`
	Mode      string        `json:"mode,omitempty"` // current resolution
	Rate      float64       `json:"rate,omitempty"`
	Modes     []DisplayMode `json:"modes,omitempty"`
}

// DisplayStatus is what the settings screen shows.
type DisplayStatus struct {
	Available   bool            `json:"available"`
	Outputs     []DisplayOutput `json:"outputs"`
	Layout      string          `json:"layout"` // one of the Display* constants, or "" when unknown
	Pending     bool            `json:"pending"`
	RevertInSec int             `json:"revert_in_sec,omitempty"`
	Error       string          `json:"error,omitempty"`
}

var (
	reXrOutput = regexp.MustCompile(`^(\S+) (connected|disconnected)(?: (primary))?(?: (\d+)x(\d+)\+(-?\d+)\+(-?\d+))?`)
	reXrMode   = regexp.MustCompile(`^\s+(\d+)x(\d+)(i?)\s+(.*)$`)
	reXrRate   = regexp.MustCompile(`^(\d+(?:\.\d+)?)([*+]*)$`)
)

// ParseXrandr reads the output of "xrandr --query". Interlaced modes are left out.
func ParseXrandr(raw string) []DisplayOutput {
	var outs []DisplayOutput
	var cur *DisplayOutput
	flush := func() {
		if cur != nil {
			outs = append(outs, *cur)
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r", ""), "\n") {
		if m := reXrOutput.FindStringSubmatch(line); m != nil {
			flush()
			o := DisplayOutput{Name: m[1], Connected: m[2] == "connected", Primary: m[3] == "primary"}
			if m[4] != "" {
				o.Active = true
				o.X, _ = strconv.Atoi(m[6])
				o.Y, _ = strconv.Atoi(m[7])
				o.Mode = m[4] + "x" + m[5]
			}
			cur = &o
			continue
		}
		if cur == nil || !cur.Connected {
			continue
		}
		m := reXrMode.FindStringSubmatch(line)
		if m == nil || m[3] == "i" {
			continue
		}
		w, _ := strconv.Atoi(m[1])
		h, _ := strconv.Atoi(m[2])
		dm := DisplayMode{Size: m[1] + "x" + m[2], Width: w, Height: h}
		for _, tok := range strings.Fields(m[4]) {
			rm := reXrRate.FindStringSubmatch(tok)
			if rm == nil {
				continue
			}
			rate, _ := strconv.ParseFloat(rm[1], 64)
			dm.Rates = append(dm.Rates, rate)
			if strings.Contains(rm[2], "*") {
				dm.Current = true
				cur.Rate = rate
				if cur.Mode == "" {
					cur.Mode = dm.Size
					cur.Active = true
				}
			}
			if strings.Contains(rm[2], "+") {
				dm.Preferred = true
			}
		}
		cur.Modes = append(cur.Modes, dm)
	}
	flush()
	return outs
}

func (o DisplayOutput) hasMode(size string) bool {
	for _, m := range o.Modes {
		if m.Size == size {
			return true
		}
	}
	return false
}

func (o DisplayOutput) preferred() string {
	for _, m := range o.Modes {
		if m.Preferred {
			return m.Size
		}
	}
	if len(o.Modes) > 0 {
		return o.Modes[0].Size
	}
	return ""
}

func connectedOutputs(outs []DisplayOutput) []DisplayOutput {
	var c []DisplayOutput
	for _, o := range outs {
		if o.Connected {
			c = append(c, o)
		}
	}
	return c
}

// mainOutput is the output flagged primary, or the first connected one.
func mainOutput(conn []DisplayOutput) int {
	for i, o := range conn {
		if o.Primary {
			return i
		}
	}
	return 0
}

// DetectLayout names the arrangement the active outputs are in.
func DetectLayout(outs []DisplayOutput) string {
	conn := connectedOutputs(outs)
	if len(conn) == 0 {
		return ""
	}
	var active []DisplayOutput
	for _, o := range conn {
		if o.Active {
			active = append(active, o)
		}
	}
	switch {
	case len(active) == 0:
		return ""
	case len(active) == 1:
		if conn[mainOutput(conn)].Name == active[0].Name {
			return DisplayPrimaryOnly
		}
		return DisplaySecondaryOnly
	}
	for _, o := range active[1:] {
		if o.X != active[0].X || o.Y != active[0].Y {
			return DisplayExtend
		}
	}
	return DisplayDuplicate
}

// commonMode returns the largest resolution every output offers ("" when there is none).
func commonMode(conn []DisplayOutput) string {
	if len(conn) == 0 {
		return ""
	}
	best, bestArea := "", 0
	for _, m := range conn[0].Modes {
		ok := true
		for _, o := range conn[1:] {
			if !o.hasMode(m.Size) {
				ok = false
				break
			}
		}
		if ok && m.Width*m.Height > bestArea {
			best, bestArea = m.Size, m.Width*m.Height
		}
	}
	return best
}

// PlanDisplayMode builds the single xrandr call that puts the connected outputs in mode. One call changes every
// output at once, so the screens never pass through a half-configured state.
func PlanDisplayMode(mode string, outs []DisplayOutput) ([]string, error) {
	return planDisplay(mode, outs, nil)
}

func planDisplay(mode string, outs []DisplayOutput, rates map[string]float64) ([]string, error) {
	conn := connectedOutputs(outs)
	if len(conn) == 0 {
		return nil, errors.New("no_display_connected")
	}
	pi := mainOutput(conn)
	primary := conn[pi]
	var others []DisplayOutput
	for i, o := range conn {
		if i != pi {
			others = append(others, o)
		}
	}
	if mode != DisplayPrimaryOnly && len(others) == 0 {
		return nil, errors.New("needs_second_display")
	}

	var args []string
	add := func(a ...string) { args = append(args, a...) }
	size := func(o DisplayOutput, forced string) {
		switch {
		case forced != "":
			add("--mode", forced)
		case o.Mode != "" && o.hasMode(o.Mode):
			add("--mode", o.Mode)
		default:
			add("--auto")
		}
		if r := rates[o.Name]; r > 0 {
			add("--rate", strconv.FormatFloat(r, 'f', 2, 64))
		}
		add("--scale", "1x1")
	}

	switch mode {
	case DisplayPrimaryOnly:
		add("--output", primary.Name)
		size(primary, "")
		add("--pos", "0x0", "--primary")
		for _, o := range others {
			add("--output", o.Name, "--off")
		}
	case DisplaySecondaryOnly:
		s := others[0]
		add("--output", s.Name)
		size(s, "")
		add("--pos", "0x0", "--primary")
		add("--output", primary.Name, "--off")
		for _, o := range others[1:] {
			add("--output", o.Name, "--off")
		}
	case DisplayDuplicate:
		common := commonMode(conn)
		add("--output", primary.Name)
		size(primary, common)
		add("--pos", "0x0", "--primary")
		for _, o := range others {
			add("--output", o.Name)
			if common != "" {
				size(o, common)
				add("--same-as", primary.Name)
				continue
			}
			// No shared resolution: show the screen's own best mode stretched to the main screen's size.
			target := primary.Mode
			if target == "" {
				target = primary.preferred()
			}
			add("--mode", o.preferred(), "--scale-from", target, "--same-as", primary.Name)
		}
	case DisplayExtend:
		add("--output", primary.Name)
		size(primary, "")
		add("--pos", "0x0", "--primary")
		prev := primary.Name
		for _, o := range others {
			add("--output", o.Name)
			size(o, "")
			add("--right-of", prev)
			prev = o.Name
		}
	default:
		return nil, errors.New("unknown_display_mode")
	}
	return args, nil
}

// restoreArgs rebuilds the xrandr call that brings back the layout in prev.
func restoreArgs(prev []DisplayOutput) []string {
	var args []string
	for _, o := range connectedOutputs(prev) {
		args = append(args, "--output", o.Name)
		if !o.Active || o.Mode == "" {
			args = append(args, "--off")
			continue
		}
		args = append(args, "--mode", o.Mode, "--pos", fmt.Sprintf("%dx%d", o.X, o.Y), "--scale", "1x1")
		if o.Primary {
			args = append(args, "--primary")
		}
	}
	return args
}

func displayName() string {
	if v := os.Getenv("DISPLAY"); v != "" {
		return v
	}
	return ":0"
}

func (m *Service) xrandr(args ...string) (string, error) {
	xr, err := m.Runner.LookPath("xrandr")
	if err != nil {
		return "", errors.New("xrandr_missing")
	}
	return m.Runner.Run(8*time.Second, "env", append([]string{"DISPLAY=" + displayName(), xr}, args...)...)
}

func (m *Service) queryDisplays() ([]DisplayOutput, error) {
	raw, err := m.xrandr("--query")
	if err != nil {
		return nil, err
	}
	outs := ParseXrandr(raw)
	if len(outs) == 0 {
		return nil, errors.New("no_displays_found")
	}
	return outs, nil
}

// DisplayInfo reports the connected screens, their resolutions and the current arrangement.
func (m *Service) DisplayInfo() DisplayStatus {
	outs, err := m.queryDisplays()
	if err != nil {
		return DisplayStatus{Available: false, Error: err.Error()}
	}
	st := DisplayStatus{Available: true, Outputs: outs, Layout: DetectLayout(outs)}
	m.mu.Lock()
	if m.dispTimer != nil {
		st.Pending = true
		if left := time.Until(m.dispDeadline); left > 0 {
			st.RevertInSec = int(left.Seconds()) + 1
		}
	}
	m.mu.Unlock()
	return st
}

// applyDisplay runs the xrandr call and keeps the change on probation: unless ConfirmDisplay is called in time,
// the previous layout comes back by itself, so a mode the screen cannot show never leaves the user with a black TV.
func (m *Service) applyDisplay(prev []DisplayOutput, args []string, commit func()) (DisplayStatus, error) {
	if _, err := m.xrandr(args...); err != nil {
		return m.DisplayInfo(), err
	}
	m.mu.Lock()
	if m.dispTimer != nil {
		// A second change before confirming: the layout to return to stays the last confirmed one.
		m.dispTimer.Stop()
	} else {
		m.dispPrev = prev
	}
	m.dispCommit = commit
	m.dispDeadline = time.Now().Add(displayRevertAfter)
	m.dispTimer = time.AfterFunc(displayRevertAfter, func() { _ = m.RevertDisplay() })
	m.mu.Unlock()
	return m.DisplayInfo(), nil
}

// ConfirmDisplay keeps the new layout and saves it for the next boot.
func (m *Service) ConfirmDisplay() (DisplayStatus, error) {
	m.mu.Lock()
	if m.dispTimer == nil {
		m.mu.Unlock()
		return m.DisplayInfo(), errors.New("nothing_to_confirm")
	}
	m.dispTimer.Stop()
	m.dispTimer = nil
	commit := m.dispCommit
	m.dispCommit, m.dispPrev = nil, nil
	m.mu.Unlock()
	if commit != nil {
		commit()
	}
	return m.DisplayInfo(), nil
}

// RevertDisplay brings back the last confirmed layout.
func (m *Service) RevertDisplay() error {
	m.mu.Lock()
	if m.dispTimer == nil {
		m.mu.Unlock()
		return errors.New("nothing_to_revert")
	}
	m.dispTimer.Stop()
	m.dispTimer = nil
	prev := m.dispPrev
	m.dispCommit, m.dispPrev = nil, nil
	m.mu.Unlock()
	if len(prev) == 0 {
		return nil
	}
	_, err := m.xrandr(restoreArgs(prev)...)
	return err
}

// SetDisplayMode switches between the four arrangements. The change must be confirmed (ConfirmDisplay).
func (m *Service) SetDisplayMode(mode, statePath string) (DisplayStatus, error) {
	outs, err := m.queryDisplays()
	if err != nil {
		return DisplayStatus{Error: err.Error()}, err
	}
	args, err := PlanDisplayMode(mode, outs)
	if err != nil {
		return DisplayStatus{Available: true, Outputs: outs, Layout: DetectLayout(outs), Error: err.Error()}, err
	}
	return m.applyDisplay(outs, args, func() {
		st := state.Load(statePath)
		st.DisplayMode = mode
		if err := state.SaveAtomic(st, statePath); err != nil {
			log.Printf("hardware: saving display settings: %v", err)
		}
	})
}

// SetResolution changes the resolution (and optionally the refresh rate) of one output and keeps the arrangement.
// In duplicate mode every screen gets the same resolution. The change must be confirmed (ConfirmDisplay).
func (m *Service) SetResolution(output, size string, rate float64, statePath string) (DisplayStatus, error) {
	outs, err := m.queryDisplays()
	if err != nil {
		return DisplayStatus{Error: err.Error()}, err
	}
	layout := DetectLayout(outs)
	if layout == "" {
		layout = DisplayPrimaryOnly
	}
	rates := map[string]float64{}
	changed := make([]DisplayOutput, len(outs))
	copy(changed, outs)
	found := false
	var targets []string
	for i, o := range changed {
		isTarget := o.Name == output || (layout == DisplayDuplicate && o.Connected)
		if !isTarget {
			continue
		}
		if o.Name == output {
			found = true
		}
		if !o.Connected {
			return DisplayStatus{}, errors.New("output_not_connected")
		}
		if !o.hasMode(size) {
			return DisplayStatus{Available: true, Outputs: outs, Layout: layout}, fmt.Errorf("mode_not_available: %s no ofrece %s", o.Name, size)
		}
		changed[i].Mode = size
		changed[i].Active = true
		if rate > 0 {
			rates[o.Name] = rate
		}
		targets = append(targets, o.Name)
	}
	if !found {
		return DisplayStatus{Available: true, Outputs: outs, Layout: layout}, errors.New("output_not_found")
	}
	args, err := planDisplay(layout, changed, rates)
	if err != nil {
		return DisplayStatus{Available: true, Outputs: outs, Layout: layout, Error: err.Error()}, err
	}
	saved := size
	if rate > 0 {
		saved = fmt.Sprintf("%s@%.2f", size, rate)
	}
	return m.applyDisplay(outs, args, func() {
		st := state.Load(statePath)
		if st.DisplayResolutions == nil {
			st.DisplayResolutions = map[string]string{}
		}
		for _, name := range targets {
			st.DisplayResolutions[name] = saved
		}
		if err := state.SaveAtomic(st, statePath); err != nil {
			log.Printf("hardware: saving display settings: %v", err)
		}
	})
}

// ApplySavedDisplay restores the confirmed resolutions and arrangement at boot. A saved value that no longer fits
// the connected screens is skipped.
func (m *Service) ApplySavedDisplay(statePath string) {
	st := state.Load(statePath)
	if st.DisplayMode == "" && len(st.DisplayResolutions) == 0 {
		return
	}
	outs, err := m.queryDisplays()
	if err != nil {
		return
	}
	rates := map[string]float64{}
	names := make([]string, 0, len(st.DisplayResolutions))
	for n := range st.DisplayResolutions {
		names = append(names, n)
	}
	sort.Strings(names)
	for i := range outs {
		saved, ok := st.DisplayResolutions[outs[i].Name]
		if !ok || !outs[i].Connected {
			continue
		}
		size, rateText, _ := strings.Cut(saved, "@")
		if !outs[i].hasMode(size) {
			continue
		}
		outs[i].Mode = size
		if r, err := strconv.ParseFloat(rateText, 64); err == nil {
			rates[outs[i].Name] = r
		}
	}
	mode := st.DisplayMode
	if mode == "" {
		if mode = DetectLayout(outs); mode == "" {
			mode = DisplayPrimaryOnly
		}
	}
	args, err := planDisplay(mode, outs, rates)
	if err != nil {
		return
	}
	_, _ = m.xrandr(args...)
}
