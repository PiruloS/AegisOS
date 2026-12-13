#pragma once
// 0.9.0 R2 (A#10, A#11, E6): "Continuar jugando", Recientes and Favoritos as rows above the console wheel, the last
// section used, and the rule for the APK QR on Home.
// The three rows are VIRTUAL consoles: they have a key that starts with "__" and the game list of each one is built here.
// Pure logic: tests/test_r2_tv2.cpp.

#include <algorithm>
#include <fstream>
#include <string>
#include <vector>

#include "gamelist.hpp"

namespace aegis {
namespace hub {

constexpr const char* kContinue = "__continue";
constexpr const char* kRecents = "__recents";
constexpr const char* kFavorites = "__favs";
constexpr size_t kRecentRows = 10;

inline bool is_virtual(const std::string& key) { return key.size() > 2 && key[0] == '_' && key[1] == '_'; }

// The game behind a "recent" entry; -1 when the ROM is not in the list any more.
inline int find_game(const RecentItem& r, const std::vector<ArcadeGameItem>& games) {
    for (size_t i = 0; i < games.size(); ++i) if (glist::is_recent_of(r, games[i])) return int(i);
    return -1;
}

// Recent games that still exist, newest first, at most 10.
inline std::vector<ArcadeGameItem> recent_games(const std::vector<RecentItem>& recents, const std::vector<ArcadeGameItem>& games) {
    std::vector<ArcadeGameItem> out;
    for (const auto& r : recents) {
        const int i = find_game(r, games);
        if (i >= 0) out.push_back(games[size_t(i)]);
        if (out.size() >= kRecentRows) break;
    }
    return out;
}

inline std::vector<ArcadeGameItem> favorite_games(const std::vector<ArcadeGameItem>& games) {
    std::vector<ArcadeGameItem> out;
    for (const auto& g : games) if (g.favorite) out.push_back(g);
    return out;
}

// The last game played that still exists. false when there is none.
inline bool last_game(const std::vector<RecentItem>& recents, const std::vector<ArcadeGameItem>& games, ArcadeGameItem* out) {
    for (const auto& r : recents) {
        const int i = find_game(r, games);
        if (i >= 0) { if (out) *out = games[size_t(i)]; return true; }
    }
    return false;
}

struct Row {
    std::string key;    // kContinue / kRecents / kFavorites
    std::string label;  // Spanish text of the wheel row
    int count = 0;
};

// The rows that go above the consoles. A row without content is not shown.
inline std::vector<Row> virtual_rows(const std::vector<RecentItem>& recents, const std::vector<ArcadeGameItem>& games) {
    std::vector<Row> v;
    ArcadeGameItem g;
    if (last_game(recents, games, &g)) v.push_back({kContinue, "Continuar jugando", 1});
    const int nr = int(recent_games(recents, games).size());
    if (nr > 0) v.push_back({kRecents, "Recientes", nr});
    const int nf = int(favorite_games(games).size());
    if (nf > 0) v.push_back({kFavorites, "Favoritos", nf});
    return v;
}

// The games of one virtual row. Continue shows only the last game.
inline std::vector<ArcadeGameItem> games_of(const std::string& key, const std::vector<RecentItem>& recents, const std::vector<ArcadeGameItem>& games) {
    if (key == kRecents) return recent_games(recents, games);
    if (key == kFavorites) return favorite_games(games);
    std::vector<ArcadeGameItem> v;
    ArcadeGameItem g;
    if (key == kContinue && last_game(recents, games, &g)) v.push_back(g);
    return v;
}

// E6: the APK QR is on Home only while no phone is paired and the owner did not hide it.
inline bool show_apk_qr_home(bool show_qr_home, int paired_phones) { return show_qr_home && paired_phones <= 0; }

// A#11: the last section used (the screen name) is kept in a small file.
inline std::string load_section(const std::string& path) {
    std::ifstream f(path);
    std::string s;
    std::getline(f, s);
    while (!s.empty() && (s.back() == '\r' || s.back() == ' ')) s.pop_back();
    return (s == "streaming" || s == "arcade") ? s : std::string();
}

inline void save_section(const std::string& path, const std::string& section) {
    if (section != "streaming" && section != "arcade") return;
    if (load_section(path) == section) return;  // no write when nothing changed
    std::ofstream f(path, std::ios::trunc);
    f << section << "\n";
}

}  // namespace hub
}  // namespace aegis
