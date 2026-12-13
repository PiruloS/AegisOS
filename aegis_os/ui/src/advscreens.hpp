#pragma once
// Drawing of the wave 7 list screens (advpage.hpp and its pages) and of the "the PC turns off" notice.
// The logic is in retrologic.hpp, powerlogic.hpp and syslogic.hpp.

#include "advpage.hpp"
#include "backupscreens.hpp"
#include "choicelist.hpp"
#include "design.hpp"
#include "powerlogic.hpp"

#include <functional>

namespace aegis {
namespace advui {

using Fonts = backupui::Fonts;

// 0.8.5: the drop-down list of ChoiceList (choicelist.hpp). A box over the whole screen: title, the values, the one in
// use marked with "*". It scrolls when the values do not fit, and always stays inside the screen.
// add_zone(rect, i) registers a mouse area for value i.
inline void draw_choice(SDL_Renderer* ren, const ChoiceList& c, const Fonts& f, int width, int height, double scale,
                        const std::function<void(SDL_Rect, int)>& add_zone) {
    if (!c.open) return;
    auto px = [&](double v) { return std::max(1, int(v * scale + 0.5)); };
    SDL_SetRenderDrawBlendMode(ren, SDL_BLENDMODE_BLEND);
    SDL_SetRenderDrawColor(ren, 0, 0, 0, 170);
    SDL_Rect all{0, 0, width, height};
    SDL_RenderFillRect(ren, &all);
    const int n = int(c.labels.size());
    const int row_h = px(38), step = px(42);
    const int head = px(56), foot = px(40);
    int max_vis = std::max(3, (height - px(60) - head - foot) / step);
    max_vis = std::min(max_vis, n);
    int bw = std::min(width - px(40), px(560)), bh = head + max_vis * step + foot;
    SDL_Rect box{(width - bw) / 2, std::max(px(10), (height - bh) / 2), bw, bh};
    blit_rounded_box(ren, box, px(16), Color{42, 48, 59, 250}, ARCADE_BLUE, 2, false);
    blit_text(ren, f.mid, c.title, TEXT, box.x + px(24), box.y + px(14), false, {}, box.w - px(48));
    int first = 0;
    if (c.idx >= max_vis) first = c.idx - max_vis + 1;
    int y = box.y + head;
    for (int i = first; i < n && i < first + max_vis; ++i) {
        const bool sel = (i == c.idx);
        SDL_Rect rr{box.x + px(16), y, box.w - px(32), row_h};
        blit_rounded_box(ren, rr, px(10), sel ? Color{42, 48, 59, 240} : PILL_BG, sel ? ARCADE_BLUE : CARD_BORDER, sel ? 2 : 1, false);
        if (add_zone) add_zone(rr, i);
        blit_text(ren, f.small, std::string(i == c.cur ? "* " : "  ") + c.labels[size_t(i)], sel ? TEXT : MUTED, rr.x + px(14), rr.y + px(8), false, {}, rr.w - px(28));
        y += step;
    }
    blit_text(ren, f.tiny, "Arriba/Abajo elegir  |  Aceptar confirmar  |  Atras cancelar", MUTED, box.x + px(24), box.y + bh - foot + px(8), false, {}, box.w - px(48));
}

// Draws a page inside the modal rectangle mr. add_zone(rect, row) registers a mouse area for a row.
// A row value "x\ty" draws x as the value and y (where the value comes from) small and muted after it.
inline void draw(SDL_Renderer* ren, const Page& pg, const Fonts& f, SDL_Rect mr, double scale,
                 const std::function<void(SDL_Rect, int)>& add_zone) {
    auto px = [&](double v) { return std::max(1, int(v * scale + 0.5)); };
    int mx = mr.x + px(28), my = mr.y + px(24);
    int w = mr.w - px(56);
    blit_text(ren, f.big, pg.title(), TEXT, mx, my, false, {}, w);
    my += px(46);
    std::string sub = pg.subtitle();
    if (!sub.empty()) {
        blit_text(ren, f.tiny, sub, MUTED, mx, my, false, {}, w);
        my += px(28);
    }
    std::string note = pg.note();
    if (!note.empty()) {
        blit_text(ren, f.tiny, note, GOLD_FAV, mx, my, false, {}, w);
        my += px(30);
    }
    my += px(4);
    const auto lines = pg.body();
    const bool many = lines.size() > 8;
    TTF_Font* lf = many ? f.tiny : f.small;
    const int lh = many ? px(24) : px(30);
    for (const Line& ln : lines) {
        Color col = ln.level == 1 ? GOLD_FAV : ln.level == 2 ? STREAM_RED : ln.level == 3 ? OK_GREEN : TEXT;
        blit_text(ren, lf, ln.text, col, mx, my, false, {}, w);
        my += lh;
    }
    if (!lines.empty()) my += px(8);
    auto items = pg.items();
    int row_h = px(40), step = px(46);
    int max_vis = std::max(2, (mr.y + mr.h - px(64) - my) / step);
    int first = (pg.foc >= max_vis) ? (pg.foc - max_vis + 1) : 0;
    for (int i = first; i < int(items.size()) && i < first + max_vis; ++i) {
        const backupui::Item& it = items[size_t(i)];
        bool sel = (i == pg.foc);
        SDL_Rect rr{mx, my, w, row_h};
        blit_rounded_box(ren, rr, px(10), sel ? Color{42, 48, 59, 240} : PILL_BG, sel ? ARCADE_BLUE : CARD_BORDER, sel ? 2 : 1, false);
        if (add_zone) add_zone(rr, i);
        blit_text(ren, f.small, it.label, it.dim ? MUTED : TEXT, rr.x + px(14), rr.y + px(9), false, {}, rr.w * 55 / 100);
        if (!it.value.empty()) {
            std::string val = it.value, org;
            size_t tab = val.find('\t');
            if (tab != std::string::npos) {
                org = val.substr(tab + 1);
                val.erase(tab);
            }
            int vx = rr.x + rr.w * 57 / 100;
            int vw = rr.x + rr.w - px(14) - vx;
            if (!org.empty()) {
                blit_text(ren, f.tiny, org, MUTED, rr.x + rr.w - px(14) - px(86), rr.y + px(12), false, {}, px(86));
                vw -= px(92);
            }
            blit_text(ren, f.tiny, val, sel ? TEXT : MUTED, vx, rr.y + px(11), false, {}, vw);
        }
        my += step;
    }
    blit_text(ren, f.tiny, pg.hint(), MUTED, mx, mr.y + mr.h - px(38), false, {}, w);
}

// "The PC turns off in N s": a box over the whole screen. Any button cancels.
inline void draw_countdown(SDL_Renderer* ren, const Countdown& c, const Fonts& f, int width, int height, double scale) {
    auto px = [&](double v) { return std::max(1, int(v * scale + 0.5)); };
    SDL_SetRenderDrawBlendMode(ren, SDL_BLENDMODE_BLEND);
    SDL_SetRenderDrawColor(ren, 0, 0, 0, 170);
    SDL_Rect all{0, 0, width, height};
    SDL_RenderFillRect(ren, &all);
    int bw = std::min(width - px(40), px(760)), bh = px(250);
    SDL_Rect box{(width - bw) / 2, (height - bh) / 2, bw, bh};
    blit_rounded_box(ren, box, px(18), Color{42, 48, 59, 250}, STREAM_RED, 3, false);
    blit_text(ren, f.big, c.title(), TEXT, 0, 0, true, SDL_Rect{box.x, box.y + px(26), box.w, px(50)});
    blit_text(ren, f.big, c.line(), GOLD_FAV, 0, 0, true, SDL_Rect{box.x, box.y + px(92), box.w, px(60)});
    if (!c.blocked_text().empty()) {
        blit_text(ren, f.tiny, c.blocked_text(), STREAM_RED, 0, 0, true, SDL_Rect{box.x, box.y + px(150), box.w, px(30)});
    }
    blit_text(ren, f.small, c.hint(), TEXT, 0, 0, true, SDL_Rect{box.x, box.y + px(190), box.w, px(36)});
}

}  // namespace advui
}  // namespace aegis
