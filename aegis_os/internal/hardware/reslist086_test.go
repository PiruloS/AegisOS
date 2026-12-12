package hardware

import "testing"

// 0.8.6: the same fake xrandr texts as ui/tests/test_reslist.cpp (panel eDP-1 + TV HDMI-1). aegisd must report the
// layout the TV uses to pick the resolution list, and the modes of each screen.
func fake086(edp, hdmi string) string {
	cur := func(g string) string {
		if g != "" {
			return "*"
		}
		return " "
	}
	return "Screen 0: minimum 320 x 200, current 3286 x 1080, maximum 16384 x 16384\n" +
		"eDP-1 connected primary " + edp + " (normal left inverted right x axis y axis) 344mm x 193mm\n" +
		"   1366x768      60.00" + cur(edp) + "+\n   1280x720      60.00\n   1024x768      60.00\n" +
		"HDMI-1 connected " + hdmi + " (normal left inverted right x axis y axis) 600mm x 340mm\n" +
		"   1920x1080     60.00" + cur(hdmi) + "+\n   1280x720      60.00\n   1024x768      60.00\n   800x600       60.32\n"
}

func TestResList086Layouts(t *testing.T) {
	cases := []struct{ edp, hdmi, want string }{
		{"1366x768+0+0", "", DisplayPrimaryOnly},
		{"", "1920x1080+0+0", DisplaySecondaryOnly},
		{"1366x768+0+0", "1920x1080+1366+0", DisplayExtend},
		{"1280x720+0+0", "1280x720+0+0", DisplayDuplicate},
	}
	for _, c := range cases {
		outs := ParseXrandr(fake086(c.edp, c.hdmi))
		if len(outs) != 2 || len(outs[0].Modes) != 3 || len(outs[1].Modes) != 4 {
			t.Fatalf("%s: parse %+v", c.want, outs)
		}
		if got := DetectLayout(outs); got != c.want {
			t.Errorf("layout: got %q want %q", got, c.want)
		}
		if outs[1].preferred() != "1920x1080" || outs[0].preferred() != "1366x768" {
			t.Errorf("%s: preferred %q %q", c.want, outs[0].preferred(), outs[1].preferred())
		}
	}
}
