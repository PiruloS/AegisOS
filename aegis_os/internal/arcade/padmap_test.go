package arcade

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	gX360  = "030000005e0400008e02000014010000"
	gUnk   = "03000000aaaa0000bbbb000000000000"
	gOther = "03000000cccc0000dddd000000000000"
)

func TestGUIDFromInput(t *testing.T) {
	if got := GUIDFromInput(3, 0x045e, 0x028e, 0x0114); got != gX360 {
		t.Fatalf("got %s", got)
	}
}

func TestParseProcInputGUIDs(t *testing.T) {
	txt := "I: Bus=0003 Vendor=045e Product=028e Version=0114\nN: Name=\"Xbox 360 Controller\"\nH: Handlers=event5 js0 \n\n" +
		"I: Bus=0003 Vendor=046d Product=c31c Version=0110\nN: Name=\"Keyboard\"\nH: Handlers=sysrq kbd event3 \n\n"
	got := ParseProcInputGUIDs(txt)
	if !reflect.DeepEqual(got, map[string]string{"Xbox 360 Controller": gX360}) {
		t.Fatalf("got %v", got)
	}
}

func TestParsePadListGUIDColumn(t *testing.T) {
	got := ParsePadList("0\tPad\t" + strings.ToUpper(gUnk) + "\n1\tOld\n2\tBad\tnothex\n")
	want := []PadInfo{{Index: 0, Name: "Pad", GUID: gUnk}, {Index: 1, Name: "Old"}, {Index: 2, Name: "Bad"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestValidateMapping(t *testing.T) {
	ok, err := ValidateMapping("a:b0,b:b1,x:b2,y:b3,dpup:h0.1,leftx:a0,lefttrigger:+a2,platform:Linux")
	if err != nil || strings.Contains(ok, "platform") {
		t.Fatalf("ok=%q err=%v", ok, err)
	}
	for _, bad := range []string{"", "a:b0", "a:b0,b:b1,x:b2,y:zzz", "a:b0,b:b1,x:b2,evil:b3", "a:b0,b:b1,x:b2,y:b3\nplatform:Windows"} {
		if _, err := ValidateMapping(bad); err == nil {
			t.Errorf("must reject %q", bad)
		}
	}
}

func newPadLauncher(t *testing.T, pads []PadInfo) *Launcher {
	dir := t.TempDir()
	return &Launcher{
		ConfigRoot:       dir,
		ListPads:         func() []PadInfo { return pads },
		PhoneSlots:       func() []int { return nil },
		SystemSDL:        filepath.Join(dir, "no-sdl.so"),
		ReadInputDevices: func() string { return "" },
	}
}

func TestCustomMappingGoesToRetroArchDB(t *testing.T) {
	l := newPadLauncher(t, []PadInfo{{Index: 0, Name: "Mystery Pad", GUID: gUnk}})
	dbf := filepath.Join(l.ConfigRoot, "db.txt")
	_ = os.WriteFile(dbf, []byte(gX360+",X360,a:b0,platform:Linux,"), 0o644)
	l.PadDBFiles = []string{dbf}
	if rep := l.PadsReport(); rep.Pads[0].Known {
		t.Fatal("unknown pad must show known=false")
	}
	if err := l.SaveCustomMapping(gUnk, "Mystery, Pad", "a:b1,b:b0,x:b3,y:b2,start:b9"); err != nil {
		t.Fatal(err)
	}
	if err := l.SaveCustomMapping("xyz", "n", "a:b1,b:b0,x:b3,y:b2"); err == nil {
		t.Fatal("bad guid must fail")
	}
	_, env := l.padSetup()
	if len(env) != 1 {
		t.Fatalf("env %v", env)
	}
	merged, _ := os.ReadFile(strings.TrimPrefix(env[0], "SDL_GAMECONTROLLERCONFIG_FILE="))
	s := string(merged)
	if !strings.Contains(s, gUnk+",Mystery  Pad,a:b1,b:b0,x:b3,y:b2,start:b9,platform:Linux,") || strings.Index(s, "X360") > strings.Index(s, gUnk) {
		t.Fatalf("custom line missing or not last:\n%s", s)
	}
	if rep := l.PadsReport(); !rep.Pads[0].Known || !rep.Pads[0].Custom {
		t.Fatalf("report: %+v", rep.Pads[0])
	}
	// It survives a new Launcher (the file is the state).
	l2 := &Launcher{ConfigRoot: l.ConfigRoot}
	if !strings.Contains(l2.PadStore().Load().MappingLines(), gUnk) {
		t.Fatal("not persisted")
	}
	if err := l.ClearCustomMapping(gUnk); err != nil || l.PadStore().Load().MappingLines() != "" {
		t.Fatalf("clear: %v", err)
	}
}

func TestSwapAB(t *testing.T) {
	pads := []PadInfo{{Index: 0, Name: "Pad A", GUID: gUnk}, {Index: 1, Name: "Pad B", GUID: gOther}, {Index: 2, Name: "Aegis Virtual Pad 1"}}
	l := newPadLauncher(t, pads)
	cfg := func() string {
		args, _ := l.padSetup()
		raw, _ := os.ReadFile(args[1])
		return string(raw)
	}
	if strings.Contains(cfg(), "_b_btn") {
		t.Fatal("no swap by default")
	}
	// Per pad: only pad A (player 1).
	yes := true
	if err := l.SetPadSwapAB(gUnk, &yes); err != nil {
		t.Fatal(err)
	}
	c := cfg()
	if !strings.Contains(c, `input_player1_b_btn = "1"`) || !strings.Contains(c, `input_player1_a_btn = "0"`) || strings.Contains(c, "input_player2_b_btn") {
		t.Fatalf("per pad:\n%s", c)
	}
	// Global on: pad B swaps too, pad A keeps its own value, the phone pad never swaps.
	if err := l.SetGlobalSwapAB(true); err != nil {
		t.Fatal(err)
	}
	no := false
	_ = l.SetPadSwapAB(gUnk, &no)
	c = cfg()
	if strings.Contains(c, "input_player1_b_btn") || !strings.Contains(c, "input_player2_b_btn") || strings.Contains(c, "input_player3_b_btn") {
		t.Fatalf("global:\n%s", c)
	}
	rep := l.PadsReport()
	if rep.Pads[0].SwapAB || !rep.Pads[1].SwapAB || !rep.SwapAB {
		t.Fatalf("report: %+v", rep)
	}
	// nil goes back to the global switch.
	_ = l.SetPadSwapAB(gUnk, nil)
	if !l.PadsReport().Pads[0].SwapAB {
		t.Fatal("nil must follow global")
	}
}

func TestPlayerOrder(t *testing.T) {
	phones := []PadInfo{{Index: 2, Name: "Aegis Virtual Pad 1"}, {Index: 3, Name: "Aegis Virtual Pad 2"}, {Index: 4, Name: "Aegis Virtual Pad 3"}, {Index: 5, Name: "Aegis Virtual Pad 4"}}
	pads := append([]PadInfo{{Index: 0, Name: "Pad A", GUID: gUnk}, {Index: 1, Name: "Pad B", GUID: gOther}}, phones...)
	l := newPadLauncher(t, pads)
	idx := func() string {
		args, _ := l.padSetup()
		raw, _ := os.ReadFile(args[1])
		var got []string
		for _, ln := range strings.Split(string(raw), "\n") {
			if strings.Contains(ln, "_joypad_index") {
				got = append(got, ln[len(ln)-2:len(ln)-1])
			}
		}
		return strings.Join(got, "")
	}
	if got := idx(); got != "0145" {
		t.Fatalf("auto: %s", got)
	}
	// Pad B is player 1, pad A player 2.
	if err := l.SetPlayerOrderByIndex([]int{1, 0}); err != nil {
		t.Fatal(err)
	}
	if got := idx(); got != "1045" {
		t.Fatalf("ordered: %s", got)
	}
	rep := l.PadsReport()
	if rep.Pads[1].Player != 1 || rep.Pads[0].Player != 2 || rep.Order[0] != gOther || len(rep.Order) != 4 {
		t.Fatalf("report: %+v", rep)
	}
	// A phone on player 1 keeps player 1; pad B asks for 1 and gets nothing, so the free pads fill in.
	l.PhoneSlots = func() []int { return []int{1} }
	if got := idx(); got[0] != '2' {
		t.Fatalf("phone must keep player 1: %s", got)
	}
	// Swap two players with the screen's current state, then clear.
	l.PhoneSlots = func() []int { return nil }
	if err := l.SwapPlayersOrder(1, 2); err != nil {
		t.Fatal(err)
	}
	if got := idx(); got != "0145" {
		t.Fatalf("swapped back: %s", got)
	}
	if err := l.SetPlayerOrderByIndex([]int{9}); err == nil {
		t.Fatal("a pad that is not connected must fail")
	}
	if err := l.SetPlayerOrderByIndex([]int{2}); err == nil {
		t.Fatal("a phone pad cannot be saved by order")
	}
	_ = l.ClearPlayerOrder()
	if l.PadStore().Load().Order != nil {
		t.Fatal("cleared")
	}
}

func TestOrderIgnoresMissingGUID(t *testing.T) {
	pads := []PadInfo{{Index: 0, Name: "Pad A", GUID: gUnk}}
	base := []int{0, 1, 2, 3}
	if got := OrderPlayers(base, pads, nil, []string{gOther, gUnk}); !reflect.DeepEqual(got, []int{0, 1, 2, 3}) { // M-1: the saved pad that is gone does not leave player 1 empty
		t.Fatalf("got %v", got)
	}
}
