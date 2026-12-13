#pragma once
// Drawing of the pad screens and of the Bluetooth state band. The logic is in padlogic.hpp.

#include "design.hpp"
#include "padlogic.hpp"

#include <functional>

namespace aegis {
namespace padui {

struct Fonts {
    TTF_Font* big = nullptr;
    TTF_Font* mid = nullptr;
    TTF_Font* small = nullptr;
    TTF_Font* tiny = nullptr;
};

// Draws the screen inside the modal rectangle mr. add_zone(rect, row) registers a mouse area for a row.
inline void draw(SDL_Renderer* ren, const Ctl& c, const Fonts& f, SDL_Rect mr, double scale, long long now_ms,
                 const std::function<void(SDL_Rect, int)>& add_zone) {
    auto px = [&](double v) { return std::max(1, int(v * scale + 0.5)); };
    int mx = mr.x + px(28), my = mr.y + px(24);
    int w = mr.w - px(56);
    blit_text(ren, f.big, c.title(), TEXT, mx, my);
    my += px(46);
    std::string sub = c.subtitle();
    if (!sub.empty()) {
        blit_text(ren, f.tiny, sub, MUTED, mx, my, false, {}, w);
        my += px(30);
    }
    std::string note = c.note();
    if (!note.empty()) {
        blit_text(ren, f.tiny, note, GOLD_FAV, mx, my, false, {}, w);
        my += px(30);
    }
    if (c.view == Ctl::View::WIZARD) {
        const auto& steps = wiz_steps();
        size_t k = std::min(c.wstep, steps.size() - 1);
        blit_text(ren, f.small, "Pulsa en el mando el boton:", MUTED, mx, my);
        my += px(36);
        blit_text(ren, f.mid, steps[k].label, ARCADE_BLUE, mx, my, false, {}, w);
        my += px(54);
        blit_text(ren, f.tiny, "Paso: " + std::to_string(k + 1) + "/" + std::to_string(steps.size()), MUTED, mx, my);
        if (steps[k].optional) {
            long long left = c.wiz_seconds_left(now_ms);
            blit_text(ren, f.tiny, "Salta en: " + std::to_string(left) + " s", GOLD_FAV, mx + px(150), my);
        } else {
            blit_text(ren, f.tiny, "Hace falta este boton", MUTED, mx + px(150), my);
        }
        my += px(34);
        if (!c.wnote.empty()) {
            blit_text(ren, f.small, c.wnote, STREAM_RED, mx, my, false, {}, w);
        }
        my += px(34);
        // What was captured so far, in two columns.
        int col_w = w / 2;
        for (size_t i = 0; i < steps.size() && i < c.got.size(); ++i) {
            if (c.got[i].empty()) continue;
            int cx = mx + int(i % 2) * col_w;
            int cy = my + int(i / 2) * px(22);
            blit_text(ren, f.tiny, std::string(steps[i].field) + " = " + c.got[i], OK_GREEN, cx, cy);
        }
    } else {
        auto items = c.items();
        int row_h = px(42), step = px(48);
        int max_vis = std::max(3, (mr.y + mr.h - px(70) - my) / step);
        int first = (c.foc >= max_vis) ? (c.foc - max_vis + 1) : 0;
        for (int i = first; i < int(items.size()) && i < first + max_vis; ++i) {
            const Item& it = items[i];
            bool sel = (i == c.foc);
            SDL_Rect rr{mx, my, w, row_h};
            Color bd = it.grabbed ? GOLD_FAV : (sel ? ARCADE_BLUE : CARD_BORDER);
            blit_rounded_box(ren, rr, px(10), sel ? Color{42, 48, 59, 240} : PILL_BG, bd, sel ? 2 : 1, false);
            if (add_zone) add_zone(rr, i);
            blit_text(ren, f.small, it.label, it.dim ? MUTED : TEXT, rr.x + px(14), rr.y + px(10), false, {}, rr.w / 2);
            if (!it.value.empty()) {
                blit_text(ren, f.tiny, it.value, sel ? TEXT : MUTED, rr.x + rr.w / 2, rr.y + px(12), false, {}, rr.w / 2 - px(14));
            }
            my += step;
        }
    }
    blit_text(ren, f.tiny, c.hint(), MUTED, mx, mr.y + mr.h - px(40), false, {}, w);
}

// One line band for the Bluetooth tab: dot + headline + what to do. t may be nullptr (nothing drawn).
inline void draw_bt_band(SDL_Renderer* ren, const Fonts& f, const BtText* t, SDL_Rect r, double scale) {
    if (!t) return;
    auto px = [&](double v) { return std::max(1, int(v * scale + 0.5)); };
    Color dot = t->level == 0 ? OK_GREEN : (t->level == 1 ? GOLD_FAV : STREAM_RED);
    blit_rounded_box(ren, r, px(10), PILL_BG, dot, 1, false);
    SDL_Rect d{r.x + px(12), r.y + (r.h - px(12)) / 2, px(12), px(12)};
    blit_rounded_box(ren, d, px(6), dot, dot, 1, false);
    blit_text(ren, f.tiny, t->head, TEXT, r.x + px(32), r.y + px(5), false, {}, r.w / 3);
    blit_text(ren, f.tiny, t->advice, MUTED, r.x + px(32) + r.w / 3, r.y + px(5), false, {}, r.w - r.w / 3 - px(44));
}

}  // namespace padui
}  // namespace aegis
