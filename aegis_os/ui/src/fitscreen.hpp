#pragma once
// 0.9.0 R2 (A#7): ONE setting, "Ajustar a la pantalla" (0 to 15 %), with a test screen: a frame on the real edge of the
// screen and a second frame (the safe area) with an arrow in each of the 4 corners. The owner raises the number until
// the whole inner frame and the 4 arrows are visible. It replaces "Margen de la TV" and "Margen seguro".
// The value is kept in state.ui_overscan (the daemon accepts 0 to 15); the old access safe_pct is set to 0 so that the
// two never fight (effective_safe_pct in status.hpp: ui_overscan wins when it is above 0).
// Pure geometry, no SDL: tests/test_r2_tv2.cpp.

#include <algorithm>

namespace aegis {
namespace fit {

constexpr int kMaxPct = 15;

struct Rect {
    int x = 0, y = 0, w = 0, h = 0;
};

// What the screen shows today (the same rule as effective_safe_pct, with the new maximum).
inline int shown_pct(int access_safe_pct, int ui_overscan) { return std::clamp(ui_overscan > 0 ? ui_overscan : access_safe_pct, 0, kMaxPct); }

inline int step_pct(int cur, int delta) { return std::clamp(cur + delta, 0, kMaxPct); }

struct Geometry {
    Rect edge;       // the real edge of the screen (outer frame)
    Rect safe;       // where the interface will stay (inner frame)
    Rect arrow[4];   // top-left, top-right, bottom-right, bottom-left: boxes inside the safe area
};

// Same rule as compute_layout: pct of the width on the sides, pct of the height on top and bottom.
inline Geometry geometry(int w, int h, int pct, int arrow) {
    Geometry g;
    pct = std::clamp(pct, 0, kMaxPct);
    g.edge = {0, 0, w, h};
    const int sx = pct * w / 100, sy = pct * h / 100;
    g.safe = {sx, sy, std::max(1, w - 2 * sx), std::max(1, h - 2 * sy)};
    const int a = std::max(8, arrow);
    const int x0 = g.safe.x, x1 = g.safe.x + g.safe.w - a, y0 = g.safe.y, y1 = g.safe.y + g.safe.h - a;
    g.arrow[0] = {x0, y0, a, a};
    g.arrow[1] = {x1, y0, a, a};
    g.arrow[2] = {x1, y1, a, a};
    g.arrow[3] = {x0, y1, a, a};
    return g;
}

}  // namespace fit
}  // namespace aegis
