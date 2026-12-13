#pragma once
// Drawing of the backup / restore / safe-mode screen. The logic is in backuplogic.hpp.

#include "backuplogic.hpp"
#include "design.hpp"

#include <functional>

namespace aegis {
namespace backupui {

struct Fonts {
    TTF_Font* big = nullptr;
    TTF_Font* mid = nullptr;
    TTF_Font* small = nullptr;
    TTF_Font* tiny = nullptr;
};

// Draws the screen inside the modal rectangle mr. add_zone(rect, row) registers a mouse area for a row.
inline void draw(SDL_Renderer* ren, const Ctl& c, const Fonts& f, SDL_Rect mr, double scale,
                 const std::function<void(SDL_Rect, int)>& add_zone) {
    auto px = [&](double v) { return std::max(1, int(v * scale + 0.5)); };
    int mx = mr.x + px(28), my = mr.y + px(24);
    int w = mr.w - px(56);
    blit_text(ren, f.big, c.title(), c.view == Ctl::View::SAFE ? GOLD_FAV : TEXT, mx, my);
    my += px(46);
    std::string sub = c.subtitle();
    if (!sub.empty()) {
        blit_text(ren, f.tiny, sub, MUTED, mx, my, false, {}, w);
        my += px(28);
    }
    std::string note = c.note();
    if (!note.empty()) {
        blit_text(ren, f.tiny, note, GOLD_FAV, mx, my, false, {}, w);
        my += px(30);
    }
    my += px(6);

    // Text lines (progress, what a restore replaces, the result).
    for (const Line& ln : c.body()) {
        Color col = ln.level == 1 ? GOLD_FAV : ln.level == 2 ? STREAM_RED : ln.level == 3 ? OK_GREEN : TEXT;
        blit_text(ren, f.small, ln.text, col, mx, my, false, {}, w);
        my += px(30);
    }
    if (c.view == Ctl::View::WORK) {
        SDL_Rect bar{mx, my + px(6), w, px(18)};
        blit_rounded_box(ren, bar, px(9), PILL_BG, CARD_BORDER, 1, false);
        int fw = std::max(px(18), (bar.w * c.percent()) / 100);
        SDL_Rect fill{bar.x, bar.y, fw, bar.h};
        blit_rounded_box(ren, fill, px(9), ARCADE_BLUE, ARCADE_BLUE, 0, false);
        my += px(40);
    }

    auto items = c.items();
    int row_h = px(42), step = px(48);
    int max_vis = std::max(2, (mr.y + mr.h - px(70) - my) / step);
    int first = (c.foc >= max_vis) ? (c.foc - max_vis + 1) : 0;
    for (int i = first; i < int(items.size()) && i < first + max_vis; ++i) {
        const Item& it = items[i];
        bool sel = (i == c.foc);
        SDL_Rect rr{mx, my, w, row_h};
        blit_rounded_box(ren, rr, px(10), sel ? Color{42, 48, 59, 240} : PILL_BG, sel ? ARCADE_BLUE : CARD_BORDER, sel ? 2 : 1, false);
        if (add_zone) add_zone(rr, i);
        blit_text(ren, f.small, it.label, it.dim ? MUTED : TEXT, rr.x + px(14), rr.y + px(10), false, {}, rr.w / 2);
        if (!it.value.empty()) {
            blit_text(ren, f.tiny, it.value, sel ? TEXT : MUTED, rr.x + rr.w / 2, rr.y + px(12), false, {}, rr.w / 2 - px(14));
        }
        my += step;
    }
    blit_text(ren, f.tiny, c.hint(), MUTED, mx, mr.y + mr.h - px(40), false, {}, w);
}

}  // namespace backupui
}  // namespace aegis
