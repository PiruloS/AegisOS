#pragma once
// 0.9.0 R2 (A#12): order, filter and quick jumps of the game list (9,000 ROMs: one step at a time is too slow).
//   jump 10 (L1/R1, PgUp/PgDn), jump by letter (L2/R2), order A-Z / Recent, filter Favorites / Without cover.
// Pure logic: tests/test_r2_tv2.cpp. The item type is ArcadeGameItem (status.hpp).

#include <algorithm>
#include <string>
#include <vector>

#include "status.hpp"

namespace aegis {
namespace glist {

enum class Order { DEFAULT, AZ, RECENT, PLAYERS };          // 0.9.1: PLAYERS = most players first, then A-Z, unknown last
enum class Filter { ALL, FAVORITES, NO_COVER, MULTI };      // 0.9.1: MULTI = known 2 or more players

inline const char* order_label(Order o) { return o == Order::AZ ? "A-Z" : o == Order::RECENT ? "Reciente" : o == Order::PLAYERS ? "Jugadores" : "Original"; }
inline const char* filter_label(Filter f) { return f == Filter::FAVORITES ? "Favoritos" : f == Filter::NO_COVER ? "Sin caratula" : f == Filter::MULTI ? "Solo multijugador" : "Todos"; }
inline Order next_order(Order o) { return o == Order::DEFAULT ? Order::AZ : o == Order::AZ ? Order::RECENT : o == Order::RECENT ? Order::PLAYERS : Order::DEFAULT; }
inline Filter next_filter(Filter f) { return f == Filter::ALL ? Filter::FAVORITES : f == Filter::FAVORITES ? Filter::NO_COVER : f == Filter::NO_COVER ? Filter::MULTI : Filter::ALL; }

// Short badge of a tile: "2 J" (shown only when the count is known). Literals so the i18n test finds them.
inline const char* players_badge(const ArcadeGameItem& g) {
    if (!g.players_known) return "";
    switch (g.players) { case 1: return "1 J"; case 2: return "2 J"; case 3: return "3 J"; default: return "4 J"; }
}
// Line of the game sheet: "Jugadores: 2" or "Jugadores: sin datos".
inline std::string players_line(const ArcadeGameItem& g) {
    return g.players_known ? "Jugadores: " + std::to_string(g.players) : std::string("Jugadores: sin datos");
}

// Lower case, without accents (Latin-1 letters), so "Ñandú" sorts and matches as "nandu".
inline std::string fold(const std::string& s) {
    static const char* from = "aaaaaaaceeeeiiiidnooooo-ouuuuyty";  // for C3 A0..BF (index = byte - 0xA0)
    std::string o;
    for (size_t i = 0; i < s.size(); ++i) {
        const unsigned char c = (unsigned char)s[i];
        if (c == 0xC3 && i + 1 < s.size()) {
            unsigned char b = (unsigned char)s[i + 1];
            if (b >= 0x80 && b < 0xA0) b = (unsigned char)(b + 0x20);  // capital -> small
            if (b >= 0xA0 && b <= 0xBF && b != 0xB7) { o.push_back(from[b - 0xA0]); ++i; continue; }
        }
        o.push_back((c >= 'A' && c <= 'Z') ? char(c - 'A' + 'a') : char(c));
    }
    return o;
}

// First letter of the title for the letter jump: A-Z, or '#' for digits and anything else.
inline char letter_of(const std::string& title) {
    for (char c : fold(title)) {
        if (c >= 'a' && c <= 'z') return char(c - 'a' + 'A');
        if (c >= '0' && c <= '9') return '#';
        if ((unsigned char)c < 0x80 && c != ' ' && c != '.' && c != '-' && c != '\'' && c != '"' && c != '(' && c != '[') return '#';
    }
    return '#';
}

inline std::string game_key(const ArcadeGameItem& g) { return g.system_key + ":" + g.file_name; }

inline bool is_recent_of(const RecentItem& r, const ArcadeGameItem& g) { return r.system == g.system_key && r.file == g.file_name; }

inline std::vector<ArcadeGameItem> apply(const std::vector<ArcadeGameItem>& in, Order o, Filter f, const std::vector<RecentItem>& recents) {
    std::vector<ArcadeGameItem> out;
    for (const auto& g : in) {
        if (f == Filter::FAVORITES && !g.favorite) continue;
        if (f == Filter::NO_COVER && g.has_cover) continue;
        if (f == Filter::MULTI && !(g.players_known && g.players >= 2)) continue;
        out.push_back(g);
    }
    if (o == Order::PLAYERS) {
        std::stable_sort(out.begin(), out.end(), [](const ArcadeGameItem& a, const ArcadeGameItem& b) {
            if (a.players_known != b.players_known) return a.players_known;
            if (a.players != b.players) return a.players > b.players;
            return fold(a.title) < fold(b.title);
        });
        return out;
    }
    if (o == Order::AZ) {
        std::stable_sort(out.begin(), out.end(), [](const ArcadeGameItem& a, const ArcadeGameItem& b) { return fold(a.title) < fold(b.title); });
    } else if (o == Order::RECENT) {
        auto rank = [&](const ArcadeGameItem& g) {
            for (size_t i = 0; i < recents.size(); ++i) if (is_recent_of(recents[i], g)) return int(i);
            return int(recents.size());
        };
        std::stable_sort(out.begin(), out.end(), [&](const ArcadeGameItem& a, const ArcadeGameItem& b) { return rank(a) < rank(b); });
    }
    return out;
}

// delta items from idx, clamped to the list (n items).
inline int jump_by(int idx, int delta, int n) {
    if (n <= 0) return 0;
    return std::clamp(idx + delta, 0, n - 1);
}

// Letter jump: forward = first item of the next letter; backward = start of this letter, or of the previous one if
// already there. At the ends it stays on the first or the last item.
inline int jump_letter(const std::vector<ArcadeGameItem>& l, int idx, bool forward) {
    const int n = int(l.size());
    if (n == 0) return 0;
    idx = std::clamp(idx, 0, n - 1);
    const char cur = letter_of(l[size_t(idx)].title);
    if (forward) {
        for (int i = idx + 1; i < n; ++i) if (letter_of(l[size_t(i)].title) != cur) return i;
        return n - 1;
    }
    int i = idx;
    while (i > 0 && letter_of(l[size_t(i - 1)].title) == cur) --i;
    if (i != idx) return i;  // was in the middle of a letter: go to its start
    if (i == 0) return 0;
    const char prev = letter_of(l[size_t(i - 1)].title);
    while (i > 0 && letter_of(l[size_t(i - 1)].title) == prev) --i;
    return i;
}

}  // namespace glist
}  // namespace aegis
