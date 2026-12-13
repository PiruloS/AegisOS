// 0.8.7: the 4 themes and the fixed colors read at 4.5:1 or more (WCAG formula of status.hpp color_contrast), have one
// accent, and a background that is not pure black. Also the QR of the last wizard step at 4 screen sizes.
// g++ -std=c++17 -Iui/src ui/tests/test_palette.cpp
#include <cassert>
#include <cstdio>

#include "qrlayout.hpp"
#include "status.hpp"

using aegis::Color;
using aegis::color_contrast;

static Color solid(Color c) { return Color{c.r, c.g, c.b, 255}; }

int main() {
    // fixed palette
    assert(aegis::BG_TOP.r == 0x12 && aegis::BG_TOP.g == 0x14 && aegis::BG_TOP.b == 0x1A);
    assert(aegis::ACCENT.r == 0xE0 && aegis::ACCENT.g == 0x7A && aegis::ACCENT.b == 0x5F);
    assert(aegis::TEXT.r == 0xF2 && aegis::MUTED.r == 0xA8 && aegis::OK_GREEN.r == 0x6B && aegis::WARN_AMBER.r == 0xE3);
    assert(aegis::ERROR_RED.r == 0xD9 && aegis::INFO_BLUE.r == 0x6C && aegis::CARD_BORDER.r == 0x2A);
    for (Color c : {aegis::TEXT, aegis::MUTED, aegis::ACCENT, aegis::OK_GREEN, aegis::WARN_AMBER, aegis::ERROR_RED, aegis::INFO_BLUE}) {
        assert(color_contrast(c, aegis::BG_TOP) >= 4.5);
        assert(color_contrast(c, solid(aegis::CARD_BG)) >= 4.5);
    }
    for (const char* name : {"aegis", "emerald", "amber", "mono"}) {
        aegis::ThemePalette p = aegis::resolve_theme(name);
        std::printf("%-8s text/bg %.1f  muted/surface %.1f  accent/bg %.1f  on-accent %.1f\n", name,
                    color_contrast(aegis::TEXT, p.bg_top), color_contrast(aegis::MUTED, solid(p.card_bg)),
                    color_contrast(p.primary, p.bg_top), color_contrast(aegis::text_on(p.primary), p.primary));
        assert(p.bg_top.r + p.bg_top.g + p.bg_top.b > 30);                         // not pure black
        assert(p.primary.r == p.arcade.r && p.primary.g == p.arcade.g && p.primary.b == p.arcade.b);  // one accent
        assert(color_contrast(aegis::TEXT, p.bg_top) >= 4.5 && color_contrast(aegis::TEXT, p.bg_bot) >= 4.5);
        assert(color_contrast(aegis::TEXT, solid(p.card_bg)) >= 4.5);
        assert(color_contrast(aegis::MUTED, solid(p.card_bg)) >= 4.5);
        assert(color_contrast(p.primary, p.bg_top) >= 4.5);                          // accent as text (values, links)
        assert(color_contrast(p.primary, solid(p.card_bg)) >= 4.5);
        assert(color_contrast(aegis::text_on(p.primary), p.primary) >= 4.5);         // text on an accent button
    }
    // QR of "Paso 5" at the 4 sizes of 0.8.5, with the layout of main.cpp (box as tall as the screen, 2 columns)
    const int sizes[][2] = {{1366, 768}, {1024, 768}, {1920, 1080}, {1280, 720}};
    for (const auto& s : sizes) {
        aegis::LayoutMetrics m = aegis::compute_layout(s[0], s[1], 100, 5);
        auto px = [&](double v) { return std::max(1, int(v * m.scale + 0.5)); };
        const int modal_w = std::min(s[0] - m.margin * 2, px(900));
        const int modal_h = std::min(s[1] - px(76), px(530));
        const int mh = aegis::wizard_qr_box_h(s[1], modal_h, m.scale);
        const int top = (s[1] - mh) / 2;
        assert(top >= 0 && top + mh <= s[1]);
        const int my = top + px(24) + px(46) + px(30) + px(30);  // title, step line, instruction line (as in main.cpp)
        const int qy = my + px(42);
        const int col_w = (modal_w - px(56)) / 2;
        aegis::QrLayout l = aegis::wizard_qr_layout(qy, top + mh, col_w, m.scale, 3);
        const int bottom = l.end_y + px(8) + px(30) + 3 * px(52);
        std::printf("%dx%d: qr %d px, box %d px, ends at %d of %d\n", s[0], s[1], l.qs, mh, bottom, top + mh);
        assert(l.qs >= 180);                // scannable at all 4 sizes
        assert(l.qs <= col_w - px(12));     // inside its column, the second QR does not cover it
        assert(bottom <= top + mh);         // the buttons stay inside the box
    }
    std::puts("test_palette ok");
    return 0;
}
