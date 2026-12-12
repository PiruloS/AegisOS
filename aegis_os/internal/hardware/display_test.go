package hardware

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"aegis/internal/state"
)

// Two screens: a TV on HDMI-1 (main) and a monitor on DP-1, shown side by side.
const xrandrExtend = `Screen 0: minimum 320 x 200, current 3200 x 1080, maximum 16384 x 16384
HDMI-1 connected primary 1920x1080+0+0 (normal left inverted right x axis y axis) 521mm x 293mm
   1920x1080     60.00*+  50.00    59.94  
   1920x1080i    60.00    50.00  
   1280x720      60.00    50.00    59.94  
   720x480       60.00    59.94  
DP-1 connected 1280x1024+1920+0 (normal left inverted right x axis y axis) 376mm x 301mm
   1280x1024     75.02*+  60.02  
   1280x720      60.00  
   800x600       60.32  
HDMI-2 disconnected (normal left inverted right x axis y axis)
`

const xrandrSingle = `Screen 0: minimum 320 x 200, current 1920 x 1080, maximum 16384 x 16384
HDMI-1 connected primary 1920x1080+0+0 (normal left inverted right x axis y axis) 521mm x 293mm
   1920x1080     60.00*+  50.00  
   1280x720      60.00  
DP-1 disconnected (normal left inverted right x axis y axis)
`

func TestParseXrandrReadsOutputsModesAndCurrent(t *testing.T) {
	outs := ParseXrandr(xrandrExtend)
	if len(outs) != 3 {
		t.Fatalf("expected 3 outputs, got %d: %+v", len(outs), outs)
	}
	hdmi := outs[0]
	if hdmi.Name != "HDMI-1" || !hdmi.Connected || !hdmi.Primary || !hdmi.Active || hdmi.Mode != "1920x1080" || hdmi.Rate != 60 {
		t.Errorf("HDMI-1 wrong: %+v", hdmi)
	}
	if len(hdmi.Modes) != 3 {
		t.Errorf("interlaced modes must be left out, got %d modes: %+v", len(hdmi.Modes), hdmi.Modes)
	}
	if !hdmi.Modes[0].Preferred || !hdmi.Modes[0].Current || len(hdmi.Modes[0].Rates) != 3 {
		t.Errorf("first mode wrong: %+v", hdmi.Modes[0])
	}
	dp := outs[1]
	if dp.Name != "DP-1" || dp.Primary || dp.X != 1920 || dp.Mode != "1280x1024" {
		t.Errorf("DP-1 wrong: %+v", dp)
	}
	if outs[2].Connected || len(outs[2].Modes) != 0 {
		t.Errorf("a disconnected output has no modes: %+v", outs[2])
	}
}

func TestDetectLayout(t *testing.T) {
	if got := DetectLayout(ParseXrandr(xrandrExtend)); got != DisplayExtend {
		t.Errorf("side by side must be extend, got %q", got)
	}
	if got := DetectLayout(ParseXrandr(xrandrSingle)); got != DisplayPrimaryOnly {
		t.Errorf("one screen is primary_only, got %q", got)
	}
	dup := strings.Replace(xrandrExtend, "1280x1024+1920+0", "1280x1024+0+0", 1)
	if got := DetectLayout(ParseXrandr(dup)); got != DisplayDuplicate {
		t.Errorf("same position must be duplicate, got %q", got)
	}
	second := strings.Replace(xrandrExtend, "HDMI-1 connected primary 1920x1080+0+0", "HDMI-1 connected primary", 1)
	second = strings.Replace(second, "1920x1080     60.00*+", "1920x1080     60.00 +", 1)
	second = strings.Replace(second, "1280x1024+1920+0", "1280x1024+0+0", 1)
	if got := DetectLayout(ParseXrandr(second)); got != DisplaySecondaryOnly {
		t.Errorf("only the second screen on must be secondary_only, got %q", got)
	}
}

func TestPlanDisplayModeForTheFourArrangements(t *testing.T) {
	outs := ParseXrandr(xrandrExtend)
	cases := map[string]string{
		DisplayPrimaryOnly:   "--output HDMI-1 --mode 1920x1080 --scale 1x1 --pos 0x0 --primary --output DP-1 --off",
		DisplaySecondaryOnly: "--output DP-1 --mode 1280x1024 --scale 1x1 --pos 0x0 --primary --output HDMI-1 --off",
		// 1280x720 is the largest resolution both screens offer.
		DisplayDuplicate: "--output HDMI-1 --mode 1280x720 --scale 1x1 --pos 0x0 --primary --output DP-1 --mode 1280x720 --scale 1x1 --same-as HDMI-1",
		DisplayExtend:    "--output HDMI-1 --mode 1920x1080 --scale 1x1 --pos 0x0 --primary --output DP-1 --mode 1280x1024 --scale 1x1 --right-of HDMI-1",
	}
	for mode, want := range cases {
		args, err := PlanDisplayMode(mode, outs)
		if err != nil {
			t.Errorf("%s: %v", mode, err)
			continue
		}
		if got := strings.Join(args, " "); got != want {
			t.Errorf("%s:\n got %s\nwant %s", mode, got, want)
		}
	}
}

func TestPlanDisplayModeErrorsAndFallbacks(t *testing.T) {
	single := ParseXrandr(xrandrSingle)
	for _, mode := range []string{DisplayDuplicate, DisplayExtend, DisplaySecondaryOnly} {
		if _, err := PlanDisplayMode(mode, single); err == nil || err.Error() != "needs_second_display" {
			t.Errorf("%s with one screen must say needs_second_display, got %v", mode, err)
		}
	}
	if args, err := PlanDisplayMode(DisplayPrimaryOnly, single); err != nil || strings.Contains(strings.Join(args, " "), "--off") {
		t.Errorf("primary_only with one screen is allowed and turns nothing off: %v %v", args, err)
	}
	if _, err := PlanDisplayMode("sideways", ParseXrandr(xrandrExtend)); err == nil || err.Error() != "unknown_display_mode" {
		t.Errorf("unknown mode: %v", err)
	}
	if _, err := PlanDisplayMode(DisplayExtend, nil); err == nil || err.Error() != "no_display_connected" {
		t.Errorf("no screens: %v", err)
	}

	// No shared resolution: the second screen shows its best mode stretched to the main screen's size.
	odd := strings.NewReplacer("   1280x720      60.00  \n   800x600", "   800x600", "   1280x720      60.00    50.00    59.94  \n", "").Replace(xrandrExtend)
	args, err := PlanDisplayMode(DisplayDuplicate, ParseXrandr(odd))
	if err != nil || !strings.Contains(strings.Join(args, " "), "--scale-from 1920x1080") {
		t.Errorf("expected a scaled duplicate when no mode is shared: %v %v", args, err)
	}
}

func TestRestoreArgsBringBackThePreviousLayout(t *testing.T) {
	got := strings.Join(restoreArgs(ParseXrandr(xrandrExtend)), " ")
	want := "--output HDMI-1 --mode 1920x1080 --pos 0x0 --scale 1x1 --primary --output DP-1 --mode 1280x1024 --pos 1920x0 --scale 1x1"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// dispRunner fakes xrandr: it answers "--query" from cur and records every other call. It is safe for the
// goroutine that reverts a change.
type dispRunner struct {
	mu    sync.Mutex
	cur   string
	calls []string
	fail  bool
}

func (d *dispRunner) LookPath(name string) (string, error) {
	if name == "xrandr" {
		return "/usr/bin/xrandr", nil
	}
	return "", errors.New("missing")
}

func (d *dispRunner) Run(_ time.Duration, name string, args ...string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if name != "env" || len(args) < 3 || args[1] != "/usr/bin/xrandr" {
		return "", errors.New("unexpected call")
	}
	if args[2] == "--query" {
		return d.cur, nil
	}
	if d.fail {
		return "", errors.New("xrandr: cannot find output")
	}
	d.calls = append(d.calls, strings.Join(args[2:], " "))
	return "", nil
}

func (d *dispRunner) RunStdin(t time.Duration, _, name string, args ...string) (string, error) {
	return d.Run(t, name, args...)
}
func (d *dispRunner) ReadFile(string) (string, error)             { return "", errors.New("no") }
func (d *dispRunner) WriteFile(string, []byte, fs.FileMode) error { return nil }
func (d *dispRunner) Glob(string) ([]string, error)               { return nil, nil }
func (d *dispRunner) snapshot() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.calls...)
}

func newDispService(r Runner) *Service { return &Service{Runner: r, StateDir: os.TempDir()} }

func TestSetDisplayModeNeedsConfirmationAndSavesOnlyThen(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.json")
	r := &dispRunner{cur: xrandrExtend}
	m := newDispService(r)
	old := displayRevertAfter
	displayRevertAfter = time.Minute
	defer func() { displayRevertAfter = old }()

	st, err := m.SetDisplayMode(DisplayDuplicate, statePath)
	if err != nil || !st.Pending {
		t.Fatalf("expected a pending change: %+v %v", st, err)
	}
	if len(r.snapshot()) != 1 || !strings.Contains(r.snapshot()[0], "--same-as HDMI-1") {
		t.Fatalf("expected one xrandr call, got %v", r.snapshot())
	}
	if got := state.Load(statePath).DisplayMode; got != "" {
		t.Fatalf("an unconfirmed change must not be saved, got %q", got)
	}
	if _, err := m.ConfirmDisplay(); err != nil {
		t.Fatal(err)
	}
	if got := state.Load(statePath).DisplayMode; got != DisplayDuplicate {
		t.Fatalf("a confirmed change is saved, got %q", got)
	}
	if m.DisplayInfo().Pending {
		t.Fatalf("nothing should be pending after confirming")
	}
	if _, err := m.ConfirmDisplay(); err == nil {
		t.Fatalf("confirming twice must fail")
	}
}

func TestUnconfirmedChangeRevertsByItself(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.json")
	r := &dispRunner{cur: xrandrExtend}
	m := newDispService(r)
	old := displayRevertAfter
	displayRevertAfter = 80 * time.Millisecond
	defer func() { displayRevertAfter = old }()

	if _, err := m.SetDisplayMode(DisplayPrimaryOnly, statePath); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for len(r.snapshot()) < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	calls := r.snapshot()
	if len(calls) != 2 {
		t.Fatalf("expected the change and then the automatic restore, got %v", calls)
	}
	if !strings.Contains(calls[1], "--output DP-1 --mode 1280x1024 --pos 1920x0") {
		t.Fatalf("the restore must bring back the old layout, got %s", calls[1])
	}
	if m.DisplayInfo().Pending {
		t.Fatalf("the revert must clear the pending state")
	}
	if state.Load(statePath).DisplayMode != "" {
		t.Fatalf("a reverted change is never saved")
	}
}

func TestSecondChangeBeforeConfirmingKeepsTheLastConfirmedLayout(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.json")
	r := &dispRunner{cur: xrandrExtend}
	m := newDispService(r)
	old := displayRevertAfter
	displayRevertAfter = time.Minute
	defer func() { displayRevertAfter = old }()

	_, _ = m.SetDisplayMode(DisplayPrimaryOnly, statePath)
	r.mu.Lock()
	r.cur = xrandrSingle // the screen now shows the first change
	r.mu.Unlock()
	_, _ = m.SetDisplayMode(DisplayPrimaryOnly, statePath)
	if err := m.RevertDisplay(); err != nil {
		t.Fatal(err)
	}
	calls := r.snapshot()
	last := calls[len(calls)-1]
	if !strings.Contains(last, "--output DP-1 --mode 1280x1024") {
		t.Fatalf("the revert must go back to the layout before the FIRST change, got %s", last)
	}
}

func TestSetResolutionKeepsLayoutAndRejectsUnknownModes(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.json")
	r := &dispRunner{cur: xrandrExtend}
	m := newDispService(r)
	old := displayRevertAfter
	displayRevertAfter = time.Minute
	defer func() { displayRevertAfter = old }()

	if _, err := m.SetResolution("HDMI-1", "1280x720", 0, statePath); err != nil {
		t.Fatal(err)
	}
	got := r.snapshot()[0]
	if !strings.Contains(got, "--output HDMI-1 --mode 1280x720") || !strings.Contains(got, "--output DP-1 --mode 1280x1024 --scale 1x1 --right-of HDMI-1") {
		t.Fatalf("the arrangement must stay side by side: %s", got)
	}
	if _, err := m.ConfirmDisplay(); err != nil {
		t.Fatal(err)
	}
	if got := state.Load(statePath).DisplayResolutions["HDMI-1"]; got != "1280x720" {
		t.Fatalf("resolution not saved: %q", got)
	}

	if _, err := m.SetResolution("HDMI-1", "3840x2160", 0, statePath); err == nil || !strings.HasPrefix(err.Error(), "mode_not_available") {
		t.Fatalf("an unsupported resolution must be refused: %v", err)
	}
	if _, err := m.SetResolution("VGA-9", "1280x720", 0, statePath); err == nil || err.Error() != "output_not_found" {
		t.Fatalf("unknown output: %v", err)
	}
	if len(r.snapshot()) != 1 {
		t.Fatalf("refused changes must not reach xrandr: %v", r.snapshot())
	}
}

func TestSetResolutionInDuplicateChangesEveryScreenAndAddsRate(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.json")
	dup := strings.Replace(xrandrExtend, "1280x1024+1920+0", "1280x1024+0+0", 1)
	r := &dispRunner{cur: dup}
	m := newDispService(r)
	old := displayRevertAfter
	displayRevertAfter = time.Minute
	defer func() { displayRevertAfter = old }()

	if _, err := m.SetResolution("HDMI-1", "1280x720", 50, statePath); err != nil {
		t.Fatal(err)
	}
	got := r.snapshot()[0]
	if strings.Count(got, "--mode 1280x720") != 2 || strings.Count(got, "--rate 50.00") != 2 || !strings.Contains(got, "--same-as HDMI-1") {
		t.Fatalf("both screens must switch together at the same rate: %s", got)
	}
	// 1920x1080 does not exist on the monitor, so it cannot be shared.
	if _, err := m.SetResolution("HDMI-1", "1920x1080", 0, statePath); err == nil || !strings.HasPrefix(err.Error(), "mode_not_available: DP-1") {
		t.Fatalf("duplicate needs a mode both screens have: %v", err)
	}
}

func TestApplySavedDisplaySkipsWhatNoLongerFits(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.json")
	st := state.Load(statePath)
	st.DisplayMode = DisplayExtend
	st.DisplayResolutions = map[string]string{"HDMI-1": "1280x720@50.00", "DP-1": "9999x9999", "GONE-1": "800x600"}
	_ = state.SaveAtomic(st, statePath)

	r := &dispRunner{cur: xrandrExtend}
	newDispService(r).ApplySavedDisplay(statePath)
	calls := r.snapshot()
	if len(calls) != 1 {
		t.Fatalf("expected one call, got %v", calls)
	}
	if !strings.Contains(calls[0], "--output HDMI-1 --mode 1280x720 --rate 50.00") || !strings.Contains(calls[0], "--output DP-1 --mode 1280x1024") {
		t.Fatalf("saved value applied, impossible one skipped: %s", calls[0])
	}

	// With a single screen an extend request cannot be honored: nothing is touched.
	r2 := &dispRunner{cur: xrandrSingle}
	newDispService(r2).ApplySavedDisplay(statePath)
	if len(r2.snapshot()) != 0 {
		t.Fatalf("an arrangement that needs 2 screens must be skipped with 1: %v", r2.snapshot())
	}
}

func TestDisplayInfoWithoutXrandr(t *testing.T) {
	m := newDispService(&simRunner{})
	st := m.DisplayInfo()
	if st.Available || st.Error != "xrandr_missing" {
		t.Fatalf("expected xrandr_missing, got %+v", st)
	}
}
