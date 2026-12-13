#pragma once
// 0.9.0 R4 (TV-4): one rule for the pad and the keyboard on EVERY screen. Pure logic, no SDL (tests/test_r4_padnav.cpp).
//
//   D-pad / stick  = move, and keep moving while held (400 ms, then every 140 ms, faster after 1.2 s)
//   A (accept)     = accept          B (back) = back, always one step
//   LB / RB        = page or tab: games = jump 10, Ajustes = category, Conectividad = tab, other lists = page of 5
//   Y (mode)       = other mode / search     Start (menu) = quick menu     Select = Help
//   Ctrl+V or Shift+Insert = paste into any text field (SDL_GetClipboardText in main.cpp)
//
// The SDL button numbers are the SDL_GameControllerButton ones: Back/Select = 4, LB = 9, RB = 10.

#include <cstddef>
#include <string>

namespace aegis {
namespace padnav {

constexpr int kBtnSelect = 4, kBtnLB = 9, kBtnRB = 10;
constexpr int kPageRows = 5;  // one "page" in a plain list (same as PgUp / PgDn on the keyboard)

// ---- what a pad button means ------------------------------------------------------------------------------
enum class Role { NONE, ACCEPT, BACK, MODE, MENU, PAGE_PREV, PAGE_NEXT, HELP };

// accept / back / mode / menu are the buttons the owner chose (st.pad_*). Those win over the fixed ones, so a
// remapped pad never has one button with two jobs.
inline Role role_of(int b, int accept, int back, int mode, int menu) {
    if (b == accept) return Role::ACCEPT;
    if (b == back) return Role::BACK;
    if (b == mode) return Role::MODE;
    if (b == menu) return Role::MENU;
    if (b == kBtnLB) return Role::PAGE_PREV;
    if (b == kBtnRB) return Role::PAGE_NEXT;
    if (b == kBtnSelect) return Role::HELP;
    return Role::NONE;
}

// Where LB / RB act. The hint bar uses the same value, so the bar never promises what the button does not do.
enum class Ctx { NONE, GAMES, SETTINGS, TABS, LIST };

inline const char* shoulder_label(Ctx c) {
    switch (c) {
        case Ctx::GAMES: return "Saltar 10";
        case Ctx::SETTINGS: return "Categoria";
        case Ctx::TABS: return "Pestana";
        case Ctx::LIST: return "Pagina";
        default: return "";
    }
}

// The word handle_nav understands for LB / RB in this context ("" = the button does nothing here).
inline std::string shoulder_word(Ctx c, bool next) {
    if (c == Ctx::NONE) return "";
    if (c == Ctx::GAMES) return next ? "jump_next" : "jump_prev";
    return next ? "page_next" : "page_prev";
}

// ---- index helpers (the focus never leaves the list, and the list always shows it) ---------------------------
inline int clampi(int v, int lo, int hi) { return v < lo ? lo : (v > hi ? hi : v); }

// A page jump inside a list: moves by `page` rows, stops at both ends (no wrap, so a long list is not lost).
inline int page_move(int idx, int count, int page, bool forward) {
    if (count <= 0) return 0;
    return clampi(idx + (forward ? page : -page), 0, count - 1);
}

// Tabs and categories go round: after the last one comes the first.
inline int cycle(int idx, int count, bool forward) {
    if (count <= 0) return 0;
    return ((idx + (forward ? 1 : -1)) % count + count) % count;
}

// First visible row after a move: the row `idx` is always inside [scroll, scroll + visible).
inline int keep_visible(int idx, int scroll, int visible, int count) {
    if (visible < 1) visible = 1;
    if (idx < scroll) scroll = idx;
    if (idx >= scroll + visible) scroll = idx - visible + 1;
    const int max_scroll = count > visible ? count - visible : 0;
    return clampi(scroll, 0, max_scroll);
}

// ---- hold to repeat for d-pad buttons and hats (the left stick has its own repeat in status.hpp) -------------
// Directions: 0 = up, 1 = down, 2 = left, 3 = right.
struct Repeater {
    static constexpr long long kFirstMs = 400, kEveryMs = 140, kFastAfterMs = 1200, kFastEveryMs = 70;
    bool held[4] = {false, false, false, false};
    int cur = -1;            // the direction that repeats (the last one pressed that is still held)
    long long next_ms = 0, since_ms = 0;
    static constexpr long long kMaxHoldMs = 10000;  // a repeat never runs longer than this without a new press (a lost "up" event cannot stick)

    static const char* name(int d) {
        static const char* const N[] = {"up", "down", "left", "right"};
        return (d >= 0 && d < 4) ? N[d] : "";
    }
    // A d-pad button went down: moves at once.
    std::string press(int d, long long now) {
        if (d < 0 || d > 3) return "";
        held[d] = true;
        cur = d;
        next_ms = now + kFirstMs;
        since_ms = now;
        return name(d);
    }
    // A d-pad button went up. If another direction is still held, that one repeats (after the first delay).
    void release(int d, long long now) {
        if (d < 0 || d > 3) return;
        held[d] = false;
        if (cur != d) return;
        cur = -1;
        for (int i = 3; i >= 0; --i) if (held[i]) { cur = i; next_ms = now + kFirstMs; since_ms = now; break; }
    }
    void clear() { for (bool& h : held) h = false; cur = -1; }
    // A hat (raw joystick d-pad): mask bits UP 1, RIGHT 2, DOWN 4, LEFT 8 (the SDL_HAT values).
    // Returns the direction to move now when a NEW direction went down, else "".
    std::string hat(int mask, long long now) {
        const int bit[4] = {1, 4, 8, 2};
        std::string go;
        for (int d = 0; d < 4; ++d) {
            const bool on = (mask & bit[d]) != 0;
            if (on && !held[d]) { if (go.empty()) go = press(d, now); else { held[d] = true; } }
            else if (!on && held[d]) release(d, now);
        }
        return go;
    }
    // Call every loop turn: the direction to move again while held, else "".
    std::string tick(long long now) {
        if (cur < 0 || now < next_ms) return "";
        if (now - since_ms > kMaxHoldMs) { clear(); return ""; }
        next_ms = now + ((now - since_ms) >= kFastAfterMs ? kFastEveryMs : kEveryMs);
        return name(cur);
    }
};

// ---- the virtual cursor and the OK button ---------------------------------------------------------------------
// Rule of the owner: any navigation press (d-pad, stick, B, LB/RB, arrows, Tab, Esc ...) hides the cursor at once
// and the focus stays on the marked row. The cursor comes back only with a real move (mouse, touchpad, gyro: all
// arrive as mouse motion). OK (A, Enter, OK of the phone app) is also the click: with the cursor visible it clicks
// where the cursor is and does not hide it; with the cursor hidden it accepts the marked row.
// A question box ("Apagar el equipo?") keeps the cursor shown, whatever happened.
struct CursorRule {
    bool nav_hidden = false;
    void on_nav() { nav_hidden = true; }     // a navigation press (anything but OK)
    void on_move() { nav_hidden = false; }   // real mouse / touchpad / gyro motion
    // base = keymap::cursor_visible(...) (mode, 30 s timer); confirm = a question or the shutdown screen is on.
    bool visible(bool base, bool confirm) const { return confirm || (base && !nav_hidden); }
};

enum class OkAct { ACCEPT_FOCUS, CLICK_CURSOR };
// over_zone: something clickable is under the cursor. Visible cursor on nothing: accept the marked row
// (shortcut: a click on empty space would do nothing and OK would look dead).
inline OkAct ok_action(bool cursor_visible, bool over_zone) {
    return (cursor_visible && over_zone) ? OkAct::CLICK_CURSOR : OkAct::ACCEPT_FOCUS;
}

// ---- paste ----------------------------------------------------------------------------------------------------
constexpr int K_V = 118, K_INSERT = 1073741897, MOD_SHIFT = 1, MOD_CTRL = 2;

inline bool is_paste(int sym, int mods) {
    return (sym == K_V && (mods & MOD_CTRL) && !(mods & MOD_SHIFT)) || (sym == K_INSERT && (mods & MOD_SHIFT));
}

// The text to append to a field that holds `cur_len` bytes and takes at most `max_len`. One line only: line
// breaks and other control characters are dropped, tabs become spaces. `trim` removes spaces at both ends
// (for URLs and names; a Wi-Fi password keeps them). The cut never splits a UTF-8 character.
inline size_t utf8_valid_prefix(const std::string& s) {
    size_t i = 0;
    const size_t n = s.size();
    while (i < n) {
        const unsigned char c = static_cast<unsigned char>(s[i]);
        size_t len = 0;
        unsigned cp = 0;
        if (c < 0x80) { ++i; continue; }
        if (c >= 0xC2 && c <= 0xDF) { len = 2; cp = c & 0x1F; }
        else if (c >= 0xE0 && c <= 0xEF) { len = 3; cp = c & 0x0F; }
        else if (c >= 0xF0 && c <= 0xF4) { len = 4; cp = c & 0x07; }
        else return i;  // a stray continuation byte, 0xC0, 0xC1, 0xF5..0xFF
        if (i + len > n) return i;
        for (size_t k = 1; k < len; ++k) {
            const unsigned char cc = static_cast<unsigned char>(s[i + k]);
            if ((cc & 0xC0) != 0x80) return i;
            cp = (cp << 6) | (cc & 0x3F);
        }
        if ((len == 3 && cp < 0x800) || (len == 4 && cp < 0x10000) || cp > 0x10FFFF || (cp >= 0xD800 && cp <= 0xDFFF)) return i;
        i += len;
    }
    return n;
}

inline std::string paste_text(const std::string& raw_clip, size_t cur_len, size_t max_len, bool trim) {
    const std::string clip = raw_clip.substr(0, utf8_valid_prefix(raw_clip));  // text is cut at the first bad byte
    std::string s;
    for (unsigned char c : clip) {
        if (c == '\t') s.push_back(' ');
        else if (c >= 0x20 && c != 0x7f) s.push_back(char(c));
    }
    if (trim) {
        size_t a = s.find_first_not_of(' ');
        if (a == std::string::npos) return "";
        size_t b = s.find_last_not_of(' ');
        s = s.substr(a, b - a + 1);
    }
    if (cur_len >= max_len) return "";
    const size_t room = max_len - cur_len;
    if (s.size() <= room) return s;
    size_t cut = room;
    while (cut > 0 && (static_cast<unsigned char>(s[cut]) & 0xC0) == 0x80) --cut;  // do not stop inside a character
    return s.substr(0, cut);
}

}  // namespace padnav
}  // namespace aegis
