// 0.8.5: the TV window follows the panel mode (xrandr), never the virtual screen. g++ -std=c++17 -Iui/src ui/tests/test_display.cpp
#include <cassert>
#include <cstdio>

#include "displayfit.hpp"
#include "status.hpp"

using namespace aegis::dfit;

static const char* kPanel =
    "Screen 0: minimum 320 x 200, current 1366 x 768, maximum 16384 x 16384\n"
    "eDP-1 connected primary 1366x768+0+0 (normal left inverted right x axis y axis) 344mm x 193mm\n"
    "   1366x768     60.00*+  40.00\n"
    "   1280x720     60.00\n"
    "HDMI-1 disconnected (normal left inverted right x axis y axis)\n";

// Virtual screen bigger than the panel (the 0.8.4 symptom): only a corner was visible.
static const char* kVirtual =
    "Screen 0: minimum 320 x 200, current 1920 x 1080, maximum 16384 x 16384\n"
    "eDP-1 connected primary 1366x768+0+0 (normal left inverted right x axis y axis) 344mm x 193mm\n"
    "   1366x768     60.00*+\n"
    "   1920x1080    60.00\n";

static const char* kDark =
    "Screen 0: minimum 320 x 200, current 1024 x 768, maximum 16384 x 16384\n"
    "eDP-1 connected (normal left inverted right x axis y axis) 344mm x 193mm\n"
    "   1366x768     60.00 +\n";

int main() {
    {
        XrInfo i = parse_xrandr(kPanel);
        Fit f = choose_fit(i);
        assert(f.ok && f.w == 1366 && f.h == 768 && f.output == "eDP-1" && !f.need_fix);
        assert(i.outs[0].current == "1366x768" && i.outs[0].preferred == "1366x768" && i.outs[0].modes.size() == 2);
        assert(window_fits(1366, 768, f));
    }
    {
        Fit f = choose_fit(parse_xrandr(kVirtual));
        assert(f.ok && f.w == 1366 && f.h == 768 && f.need_fix);
        assert(f.fix_args.find("--fb 1366x768") != std::string::npos && f.fix_args.find("--panning 0x0") != std::string::npos);
    }
    {
        Fit f = choose_fit(parse_xrandr(kDark));
        assert(!f.ok && f.need_fix && f.fix_args == "--output eDP-1 --auto");
    }
    {
        // two screens lit: do not shrink the X screen, use the primary one
        Fit f = choose_fit(parse_xrandr(
            "Screen 0: minimum 320 x 200, current 3286 x 1080, maximum 16384 x 16384\n"
            "eDP-1 connected 1366x768+0+0 (normal) 344mm x 193mm\n   1366x768 60.00*+\n"
            "HDMI-1 connected primary 1920x1080+1366+0 (normal) 600mm x 340mm\n   1920x1080 60.00*+\n"));
        assert(f.ok && f.output == "HDMI-1" && f.w == 1920 && !f.need_fix);
    }
    // layout: on every common panel everything fits and the bottom hint stays inside the screen
    const int res[][2] = {{1366, 768}, {1280, 720}, {1024, 768}, {1920, 1080}, {1280, 800}, {1024, 600}, {800, 480}};
    for (const auto& r : res) {
        for (int pct : {80, 100, 130}) {
            aegis::LayoutMetrics m = aegis::compute_layout(r[0], r[1], pct, 5);
            assert(m.hint_y + m.hint_h <= m.height);
            assert(m.content_y + m.content_h <= m.hint_y);
            assert(m.margin * 2 < m.width);
        }
    }
    std::puts("test_display ok");
    return 0;
}
