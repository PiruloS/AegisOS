#pragma once

#include "status.hpp"

#include <SDL2/SDL.h>
#include <SDL2/SDL_image.h>
#include <SDL2/SDL_ttf.h>

#include <algorithm>
#include <cmath>
#include <list>
#include <map>
#include <string>
#include <tuple>

namespace aegis {

inline SDL_Texture* make_gradient_tex(SDL_Renderer* ren, int w, int h, Color bg_top = BG_TOP, Color bg_bot = BG_BOTTOM) {
    SDL_Surface* surf = SDL_CreateRGBSurfaceWithFormat(0, w, h, 32, SDL_PIXELFORMAT_RGBA32);
    if (!surf) return nullptr;
    SDL_LockSurface(surf);
    for (int y = 0; y < h; ++y) {
        double t = (h > 1) ? double(y) / double(h - 1) : 0.0;
        Uint8 r = Uint8(bg_top.r + (bg_bot.r - bg_top.r) * t);
        Uint8 g = Uint8(bg_top.g + (bg_bot.g - bg_top.g) * t);
        Uint8 b = Uint8(bg_top.b + (bg_bot.b - bg_top.b) * t);
        Uint32 col = SDL_MapRGBA(surf->format, r, g, b, 255);
        Uint32* row = reinterpret_cast<Uint32*>(static_cast<Uint8*>(surf->pixels) + y * surf->pitch);
        for (int x = 0; x < w; ++x) row[x] = col;
    }
    SDL_UnlockSurface(surf);
    SDL_Texture* tex = SDL_CreateTextureFromSurface(ren, surf);
    SDL_FreeSurface(surf);
    return tex;
}

// Pre-composites a moody backdrop image (or solid OLED / theme gradient preset) with directional vignette.
// glow is how much of tint shines from the top-right corner (0.16 = the usual soft glow; per-console backgrounds
// use more so each console has its own color). On a plain gradient a strong glow also tints the top color.
inline SDL_Texture* make_backdrop_tex(SDL_Renderer* ren, const std::string& img_path, int w, int h, Color tint,
                                      Color bg_top = BG_TOP, Color bg_bot = BG_BOTTOM, double glow_amt = 0.16) {
    if (img_path == "solid:black") {
        return make_gradient_tex(ren, w, h, Color{0, 0, 0, 255}, Color{0, 0, 0, 255});
    }
    if (img_path == "solid:gradient" || img_path.empty()) {
        if (glow_amt > 0.2) {
            auto mix = [](unsigned char a, unsigned char b) { return (unsigned char)(a * 0.78 + b * 0.22); };
            bg_top = Color{mix(bg_top.r, tint.r), mix(bg_top.g, tint.g), mix(bg_top.b, tint.b), 255};
        }
        return make_gradient_tex(ren, w, h, bg_top, bg_bot);
    }
    SDL_Surface* raw = IMG_Load(img_path.c_str());
    if (!raw) return make_gradient_tex(ren, w, h, bg_top, bg_bot);
    SDL_Surface* rgba = SDL_ConvertSurfaceFormat(raw, SDL_PIXELFORMAT_RGBA32, 0);
    SDL_FreeSurface(raw);
    if (!rgba) return make_gradient_tex(ren, w, h, bg_top, bg_bot);

    SDL_Surface* dst = SDL_CreateRGBSurfaceWithFormat(0, w, h, 32, SDL_PIXELFORMAT_RGBA32);
    if (!dst) { SDL_FreeSurface(rgba); return nullptr; }
    SDL_BlitScaled(rgba, nullptr, dst, nullptr);
    SDL_FreeSurface(rgba);

    // Strong glow (per-console backgrounds): also wash the whole picture with the color, so each console is told
    // apart at a glance and not only in one corner.
    const double wash = glow_amt > 0.2 ? glow_amt * 0.5 : 0.0;
    SDL_LockSurface(dst);
    for (int y = 0; y < h; ++y) {
        double ny = (h > 1) ? double(y) / double(h - 1) : 0.0;
        Uint32* row = reinterpret_cast<Uint32*>(static_cast<Uint8*>(dst->pixels) + y * dst->pitch);
        for (int x = 0; x < w; ++x) {
            double nx = (w > 1) ? double(x) / double(w - 1) : 0.0;
            Uint8 sr = 0, sg = 0, sb = 0, sa = 0;
            SDL_GetRGBA(row[x], dst->format, &sr, &sg, &sb, &sa);

            // Stronger scrim on the left hero & bottom dock, subtle tint bleed from top-right
            double scrim = 0.56 + 0.28 * (1.0 - nx) + 0.14 * ny;
            if (scrim > 0.90) scrim = 0.90;
            double glow = std::max(0.0, 1.0 - std::hypot(nx - 0.85, ny - 0.18) * 1.45) * glow_amt;

            double r = sr * (1.0 - scrim) + bg_bot.r * scrim + tint.r * glow;
            double g = sg * (1.0 - scrim) + bg_bot.g * scrim + tint.g * glow;
            double b = sb * (1.0 - scrim) + bg_bot.b * scrim + tint.b * glow;
            if (wash > 0.0) {
                r = r * (1.0 - wash) + tint.r * wash * 0.55;
                g = g * (1.0 - wash) + tint.g * wash * 0.55;
                b = b * (1.0 - wash) + tint.b * wash * 0.55;
            }
            row[x] = SDL_MapRGBA(
                dst->format,
                Uint8(std::clamp(int(r), 0, 255)),
                Uint8(std::clamp(int(g), 0, 255)),
                Uint8(std::clamp(int(b), 0, 255)),
                255
            );
        }
    }
    SDL_UnlockSurface(dst);
    SDL_Texture* tex = SDL_CreateTextureFromSurface(ren, dst);
    SDL_FreeSurface(dst);
    return tex;
}

// Signed-distance anti-aliased rounded rectangle with subtle glass top sheen.
inline SDL_Texture* make_rounded_box(SDL_Renderer* ren, int w, int h, int radius,
                                     Color fill, Color border, int border_px, bool glass_sheen = false) {
    if (w <= 0 || h <= 0) return nullptr;
    border_px = focus_border_px(border_px, thick_focus());  // wave 5: a border of 2 px or more marks the focus
    SDL_Surface* surf = SDL_CreateRGBSurfaceWithFormat(0, w, h, 32, SDL_PIXELFORMAT_RGBA32);
    if (!surf) return nullptr;
    SDL_SetSurfaceBlendMode(surf, SDL_BLENDMODE_BLEND);
    SDL_LockSurface(surf);
    double r = std::min<double>(radius, std::min(w, h) * 0.5);
    double hw = w * 0.5;
    double hh = h * 0.5;
    for (int y = 0; y < h; ++y) {
        Uint32* row = reinterpret_cast<Uint32*>(static_cast<Uint8*>(surf->pixels) + y * surf->pitch);
        double dy = std::abs(y + 0.5 - hh) - (hh - r);
        double vy = (h > 1) ? double(y) / double(h - 1) : 0.0;
        for (int x = 0; x < w; ++x) {
            double dx = std::abs(x + 0.5 - hw) - (hw - r);
            double ox = std::max(dx, 0.0);
            double oy = std::max(dy, 0.0);
            double dist = std::sqrt(ox * ox + oy * oy) + std::min(std::max(dx, dy), 0.0) - r;
            if (dist >= 0.75) {
                row[x] = SDL_MapRGBA(surf->format, 0, 0, 0, 0);
                continue;
            }
            double cov = std::clamp(0.75 - dist, 0.0, 1.0);
            bool on_border = (border_px > 0) && (dist > -double(border_px));
            Color c = on_border ? border : fill;
            int rr = c.r, gg = c.g, bb = c.b;
            if (!on_border && glass_sheen && vy < 0.35) {
                double lift = (0.35 - vy) * 28.0;
                rr = std::min(255, int(rr + lift));
                gg = std::min(255, int(gg + lift));
                bb = std::min(255, int(bb + lift));
            }
            row[x] = SDL_MapRGBA(surf->format, Uint8(rr), Uint8(gg), Uint8(bb), Uint8(c.a * cov));
        }
    }
    SDL_UnlockSurface(surf);
    SDL_Texture* tex = SDL_CreateTextureFromSurface(ren, surf);
    if (tex) SDL_SetTextureBlendMode(tex, SDL_BLENDMODE_BLEND);
    SDL_FreeSurface(surf);
    return tex;
}

inline SDL_Texture* make_qr_texture(SDL_Renderer* ren, int qr_size, const std::string& bits, int px_size) {
    if (qr_size < 21 || int(bits.size()) != qr_size * qr_size || px_size <= 0) return nullptr;
    SDL_Surface* surf = SDL_CreateRGBSurfaceWithFormat(0, px_size, px_size, 32, SDL_PIXELFORMAT_RGBA32);
    if (!surf) return nullptr;
    SDL_LockSurface(surf);
    Uint32 white = SDL_MapRGBA(surf->format, 255, 255, 255, 255);
    Uint32 dark = SDL_MapRGBA(surf->format, 10, 14, 23, 255);
    int mods = qr_size + 4; // 2-module quiet zone around QR matrix
    for (int py = 0; py < px_size; ++py) {
        int my = (py * mods) / px_size - 2;
        Uint32* row = reinterpret_cast<Uint32*>(static_cast<Uint8*>(surf->pixels) + py * surf->pitch);
        for (int px = 0; px < px_size; ++px) {
            int mx = (px * mods) / px_size - 2;
            bool on = (mx >= 0 && mx < qr_size && my >= 0 && my < qr_size && bits[my * qr_size + mx] == '1');
            row[px] = on ? dark : white;
        }
    }
    SDL_UnlockSurface(surf);
    SDL_Texture* tex = SDL_CreateTextureFromSurface(ren, surf);
    SDL_FreeSurface(surf);
    return tex;
}

inline uint32_t color_u32(Color c) {
    return (uint32_t(c.r) << 24) | (uint32_t(c.g) << 16) | (uint32_t(c.b) << 8) | uint32_t(c.a);
}

inline SDL_Texture* make_top_scrim_tex(SDL_Renderer* ren, int h) {
    if (!ren || h <= 0) return nullptr;
    SDL_Surface* surf = SDL_CreateRGBSurfaceWithFormat(0, 1, h, 32, SDL_PIXELFORMAT_RGBA32);
    if (!surf) return nullptr;
    SDL_SetSurfaceBlendMode(surf, SDL_BLENDMODE_BLEND);
    SDL_LockSurface(surf);
    for (int y = 0; y < h; ++y) {
        Uint8 a = Uint8(165 * (1.0 - double(y) / double(h)));
        Uint32* row = reinterpret_cast<Uint32*>(static_cast<Uint8*>(surf->pixels) + y * surf->pitch);
        row[0] = SDL_MapRGBA(surf->format, 6, 9, 16, a);
    }
    SDL_UnlockSurface(surf);
    SDL_Texture* tex = SDL_CreateTextureFromSurface(ren, surf);
    if (tex) SDL_SetTextureBlendMode(tex, SDL_BLENDMODE_BLEND);
    SDL_FreeSurface(surf);
    return tex;
}

class BoxCache {
public:
    static constexpr size_t kMaxBoxes = 160;
    using Key = std::tuple<int, int, int, uint32_t, uint32_t, int, bool>;

    SDL_Texture* get(SDL_Renderer* ren, int w, int h, int radius,
                     Color fill, Color border, int border_px, bool glass_sheen = false) {
        if (!ren || w <= 0 || h <= 0) return nullptr;
        if (ren != last_ren_) {
            clear();
            last_ren_ = ren;
        }
        Key k{w, h, radius, color_u32(fill), color_u32(border), border_px, glass_sheen};
        auto it = map_.find(k);
        if (it != map_.end()) {
            lru_.splice(lru_.begin(), lru_, it->second.second);
            return it->second.first;
        }
        SDL_Texture* tex = make_rounded_box(ren, w, h, radius, fill, border, border_px, glass_sheen);
        if (!tex) return nullptr;
        lru_.push_front(k);
        map_[k] = {tex, lru_.begin()};
        while (lru_.size() > kMaxBoxes) {
            Key old = lru_.back();
            lru_.pop_back();
            auto oit = map_.find(old);
            if (oit != map_.end()) {
                if (oit->second.first) SDL_DestroyTexture(oit->second.first);
                map_.erase(oit);
            }
        }
        return tex;
    }

    void clear() {
        for (auto& kv : map_) {
            if (kv.second.first) SDL_DestroyTexture(kv.second.first);
        }
        map_.clear();
        lru_.clear();
    }

private:
    SDL_Renderer* last_ren_ = nullptr;
    std::list<Key> lru_;
    std::map<Key, std::pair<SDL_Texture*, std::list<Key>::iterator>> map_;
};

class TextCache {
public:
    static constexpr size_t kMaxTexts = 256;
    using Key = std::tuple<uintptr_t, uint32_t, std::string>;
    struct Entry {
        SDL_Texture* tex = nullptr;
        int w = 0;
        int h = 0;
        std::list<Key>::iterator it;
    };

    SDL_Texture* get(SDL_Renderer* ren, TTF_Font* font, const std::string& txt_in, Color c, int* out_w, int* out_h) {
        // Every drawn text passes here, so the interface language is applied in this one place.
        std::string tr_buf;
        const std::string& txt = i18n::tr(txt_in, tr_buf);
        if (!ren || !font || txt.empty()) return nullptr;
        if (ren != last_ren_) {
            clear();
            last_ren_ = ren;
        }
        Key k{reinterpret_cast<uintptr_t>(font), color_u32(c), txt};
        auto it = map_.find(k);
        if (it != map_.end()) {
            lru_.splice(lru_.begin(), lru_, it->second.it);
            if (out_w) *out_w = it->second.w;
            if (out_h) *out_h = it->second.h;
            return it->second.tex;
        }
        int tw = 0, th = 0;
        SDL_Surface* surf = TTF_RenderUTF8_Blended(font, txt.c_str(), SDL_Color{c.r, c.g, c.b, c.a});
        if (!surf) return nullptr;
        tw = surf->w;
        th = surf->h;
        SDL_Texture* tex = SDL_CreateTextureFromSurface(ren, surf);
        SDL_FreeSurface(surf);
        if (!tex) return nullptr;
        lru_.push_front(k);
        map_[k] = Entry{tex, tw, th, lru_.begin()};
        while (lru_.size() > kMaxTexts) {
            Key old = lru_.back();
            lru_.pop_back();
            auto oit = map_.find(old);
            if (oit != map_.end()) {
                if (oit->second.tex) SDL_DestroyTexture(oit->second.tex);
                map_.erase(oit);
            }
        }
        if (out_w) *out_w = tw;
        if (out_h) *out_h = th;
        return tex;
    }

    void clear() {
        for (auto& kv : map_) {
            if (kv.second.tex) SDL_DestroyTexture(kv.second.tex);
        }
        map_.clear();
        lru_.clear();
    }

private:
    SDL_Renderer* last_ren_ = nullptr;
    std::list<Key> lru_;
    std::map<Key, Entry> map_;
};

namespace cache_inst {
inline BoxCache& boxes() {
    static BoxCache b;
    return b;
}
inline TextCache& texts() {
    static TextCache t;
    return t;
}
}  // namespace cache_inst

inline void clear_ui_caches() {
    cache_inst::boxes().clear();
    cache_inst::texts().clear();
}

inline void blit_rounded_box(SDL_Renderer* ren, SDL_Rect dst, int radius,
                             Color fill, Color border, int border_px, bool glass_sheen = false) {
    if (SDL_Texture* t = cache_inst::boxes().get(ren, dst.w, dst.h, radius, fill, border, border_px, glass_sheen)) {
        SDL_RenderCopy(ren, t, nullptr, &dst);
    }
}

inline SDL_Texture* render_text(SDL_Renderer* ren, TTF_Font* font, const std::string& txt, Color c, int* out_w = nullptr, int* out_h = nullptr) {
    if (!font || txt.empty()) return nullptr;
    SDL_Color sc{c.r, c.g, c.b, c.a};
    SDL_Surface* surf = TTF_RenderUTF8_Blended(font, txt.c_str(), sc);
    if (!surf) return nullptr;
    if (out_w) *out_w = surf->w;
    if (out_h) *out_h = surf->h;
    SDL_Texture* tex = SDL_CreateTextureFromSurface(ren, surf);
    SDL_FreeSurface(surf);
    return tex;
}

inline void blit_text(SDL_Renderer* ren, TTF_Font* font, const std::string& txt, Color c, int x, int y,
                      bool center_in_rect = false, SDL_Rect rect = {}, int max_w = 0) {
    int tw = 0, th = 0;
    SDL_Texture* tex = cache_inst::texts().get(ren, font, txt, c, &tw, &th);
    if (!tex) return;
    SDL_Rect src{0, 0, tw, th};
    if (max_w > 0 && tw > max_w) {
        src.w = max_w;
        tw = max_w;
    }
    SDL_Rect dst{x, y, tw, th};
    if (center_in_rect) {
        dst.x = rect.x + (rect.w - tw) / 2;
        dst.y = rect.y + (rect.h - th) / 2;
    }
    SDL_RenderCopy(ren, tex, &src, &dst);
}

// Draws crisp icon badge primitives (arrows, button rings, wifi arcs, grid dots, cog) without emoji fonts.
inline void draw_keycap_glyph(SDL_Renderer* ren, TTF_Font* font, const std::string& cap,
                              Color ring_col, const std::string& label, int x, int y, double scale, int* next_x) {
    int bh = std::max(20, int(24 * scale));
    int bw = std::max(bh, int((14 + cap.size() * 9) * scale));
    SDL_Rect pill{x, y, bw, bh};
    blit_rounded_box(ren, pill, bh / 2, Color{20, 28, 44, 230}, ring_col, 2, false);
    blit_text(ren, font, cap, TEXT, 0, 0, true, pill);
    int lw = 0, lh = 0;
    if (SDL_Texture* ltex = cache_inst::texts().get(ren, font, label, MUTED, &lw, &lh)) {
        SDL_Rect ldst{x + bw + int(8 * scale), y + (bh - lh) / 2, lw, lh};
        SDL_RenderCopy(ren, ltex, nullptr, &ldst);
    }
    if (next_x) *next_x = x + bw + int(8 * scale) + lw + int(22 * scale);
}

// Renders a crisp high-contrast virtual pointer for Air Mouse / gyro / mouse input.
inline void draw_virtual_cursor(SDL_Renderer* ren, int x, int y, Color accent, bool pressed = false) {
    if (!ren) return;
    static const int kOutlineW[] = {2, 3, 5, 7, 9, 11, 13, 15, 16, 16, 11, 11, 8, 8, 5, 4};
    static const int kFillX[] =    {0, 1, 1, 1, 1, 1,  1,  1,  1,  1,  1,  5, 6, 7, 0, 0};
    static const int kFillW[] =    {0, 0, 2, 4, 6, 8,  10, 12, 13, 8,  7,  4, 3, 2, 0, 0};
    SDL_SetRenderDrawBlendMode(ren, SDL_BLENDMODE_BLEND);
    // Subtle translucent ring around pointer tip
    SDL_Rect halo{x - 7, y - 7, 15, 15};
    blit_rounded_box(ren, halo, 7, Color{accent.r, accent.g, accent.b, Uint8(pressed ? 95 : 42)}, Color{accent.r, accent.g, accent.b, Uint8(pressed ? 235 : 150)}, 1, false);
    // Dark outline
    SDL_SetRenderDrawColor(ren, 8, 12, 20, 245);
    for (int r = 0; r < 16; ++r) {
        SDL_Rect line{x, y + r, kOutlineW[r], 1};
        SDL_RenderFillRect(ren, &line);
    }
    // Crisp white pointer core
    SDL_SetRenderDrawColor(ren, 248, 250, 252, 255);
    for (int r = 1; r < 14; ++r) {
        if (kFillW[r] > 0) {
            SDL_Rect line{x + kFillX[r], y + r, kFillW[r], 1};
            SDL_RenderFillRect(ren, &line);
        }
    }
}

}  // namespace aegis
