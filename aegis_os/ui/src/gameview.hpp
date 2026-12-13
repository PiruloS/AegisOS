#pragma once
// 0.9.0 TV-1 (A#1, A#13): the filtered game list is computed once (when the console, the search or the list
// changes) and kept as indices. The old code copied up to 9,100 games, with 3 tolower per game, on every frame.
// (Order, filters and letter jumps are in gamelist.hpp, from TV-2.)
#include "status.hpp"

#include <algorithm>
#include <cctype>
#include <memory>
#include <string>
#include <unordered_map>
#include <vector>

namespace aegis {

// A read-only window on the cached list. Copying it is cheap (two shared pointers).
class GameView {
public:
    GameView() = default;
    GameView(std::shared_ptr<const std::vector<ArcadeGameItem>> all, std::shared_ptr<const std::vector<int>> idx)
        : all_(std::move(all)), idx_(std::move(idx)) {}
    size_t size() const { return idx_ ? idx_->size() : 0; }
    bool empty() const { return size() == 0; }
    const ArcadeGameItem& operator[](size_t i) const { return (*all_)[size_t((*idx_)[i])]; }

private:
    std::shared_ptr<const std::vector<ArcadeGameItem>> all_;
    std::shared_ptr<const std::vector<int>> idx_;
};

inline std::string lower_ascii(std::string v) {
    for (char& c : v) c = char(std::tolower(static_cast<unsigned char>(c)));
    return v;
}

class GameListCache {
public:
    // How many times the list was really recomputed (for tests).
    int rebuilds = 0;

    GameView get(const std::vector<ArcadeGameItem>& all, const std::string& sys, const std::string& query) {
        const unsigned long long sig = signature(all);
        if (!snap_ || sig != sig_ || all.size() != snap_->size()) {
            // 0.9.0 review M5: a new cover changes only cover_sig_; then the snapshot is refreshed but the lower-case
            // search keys (the costly part) and the filtered indices stay.
            const unsigned long long ks = key_signature(all);
            const bool same_keys = snap_ && ks == key_sig_ && all.size() == snap_->size();
            snap_ = std::make_shared<const std::vector<ArcadeGameItem>>(all);
            if (!same_keys) {
                lower_.clear();
                lower_.reserve(all.size());
                for (const auto& g : *snap_) {
                    lower_.push_back(lower_ascii(g.title) + '\n' + lower_ascii(g.file_name) + '\n' + lower_ascii(g.system_label));
                }
                key_sig_ = ks;
                idx_.reset();
            }
            sig_ = sig;
        }
        const std::string q = lower_ascii(query);
        if (!idx_ || sys != sys_ || q != q_) {
            auto v = std::make_shared<std::vector<int>>();
            const bool every = sys.empty() || sys == "all";
            for (size_t i = 0; i < snap_->size(); ++i) {
                if (!every && (*snap_)[i].system_key != sys) continue;
                if (!q.empty() && lower_[i].find(q) == std::string::npos) continue;
                v->push_back(int(i));
            }
            idx_ = v;
            sys_ = sys;
            q_ = q;
            ++rebuilds;
        }
        return GameView(snap_, idx_);
    }

private:
    // Fingerprint of what the filter depends on (title, file, console): not the covers.
    static unsigned long long key_signature(const std::vector<ArcadeGameItem>& all) {
        unsigned long long h = 1469598103934665603ULL;
        auto mix = [&h](unsigned long long x) { h = (h ^ x) * 1099511628211ULL; };
        mix(all.size());
        for (const auto& g : all) {
            mix(g.title.size() | (g.file_name.size() << 12) | (g.system_key.size() << 24) | (g.system_label.size() << 32));
            if (!g.title.empty()) mix(static_cast<unsigned char>(g.title.front()) | (static_cast<unsigned char>(g.title.back()) << 8));
            if (!g.file_name.empty()) mix(static_cast<unsigned char>(g.file_name.front()) | (static_cast<unsigned char>(g.file_name.back()) << 8));
        }
        return h;
    }

    // Cheap fingerprint (no string compares): size, favourite flags and the lengths of the fields that change.
    static unsigned long long signature(const std::vector<ArcadeGameItem>& all) {
        unsigned long long h = 1469598103934665603ULL;
        auto mix = [&h](unsigned long long x) { h = (h ^ x) * 1099511628211ULL; };
        mix(all.size());
        for (const auto& g : all) {
            mix(g.title.size() | (g.cover_path.size() << 12) | (g.system_key.size() << 24) | (g.favorite ? 1ULL << 40 : 0ULL) |
                (g.has_cover ? 1ULL << 41 : 0ULL) | (g.file_name.size() << 42) | (g.rom_path.size() << 50));
            mix((g.missing_bios ? 1ULL : 0ULL) | (g.players_known ? 2ULL : 0ULL) | (static_cast<unsigned long long>(g.players) << 2));
            if (!g.cover_path.empty()) mix(static_cast<unsigned char>(g.cover_path.back()));
            if (!g.title.empty()) mix(static_cast<unsigned char>(g.title.front()) | (static_cast<unsigned char>(g.title.back()) << 8));
        }
        return h;
    }

    std::shared_ptr<const std::vector<ArcadeGameItem>> snap_;
    std::vector<std::string> lower_;  // title \n file \n system label, already lower case
    std::shared_ptr<const std::vector<int>> idx_;
    unsigned long long sig_ = 0, key_sig_ = 0;
    std::string sys_, q_;
};

struct SystemDef {
    const char* key;
    const char* label;
    const char* core;
    bool always;
};

inline const std::vector<SystemDef>& system_defs() {
    static const std::vector<SystemDef> kDefs = {
        {"arcade", "Arcade", "FBNeo", true},
        {"neogeo", "Neo Geo", "MAME / FBNeo", true},
        {"snes", "Super Nintendo", "Snes9x", true},
        {"nes", "NES", "FCEUmm", true},
        {"fds", "Famicom Disk", "FCEUmm", false},
        {"n64", "Nintendo 64", "Mupen64Plus", true},
        {"gba", "Game Boy Advance", "mGBA", true},
        {"gb", "Game Boy", "Gambatte", true},
        {"gbc", "Game Boy Color", "Gambatte", true},
        {"virtualboy", "Virtual Boy", "Mednafen VB", false},
        {"genesis", "Mega Drive", "Genesis Plus", true},
        {"sega32x", "Sega 32X", "PicoDrive", false},
        {"segacd", "Sega CD", "Genesis Plus", false},
        {"sms", "Master System", "Genesis Plus", true},
        {"gg", "Game Gear", "Genesis Plus", true},
        {"sg1000", "SG-1000", "Genesis Plus", false},
        {"pce", "PC Engine", "Beetle PCE", true},
        {"supergrafx", "SuperGrafx", "Beetle PCE", false},
        {"ps1", "PlayStation", "PCSX ReARMed", true},
        {"psp", "PSP", "PPSSPP", true},
        {"dreamcast", "Dreamcast", "Flycast", true},
        {"naomi", "NAOMI", "Flycast", false},
        {"atomiswave", "Atomiswave", "Flycast", false},
        {"ngp", "Neo Geo Pocket", "Beetle NGP", false},
        {"ngpc", "NGP Color", "Beetle NGP", false},
        {"wswan", "WonderSwan", "Beetle Cygne", false},
        {"atari2600", "Atari 2600", "Stella", true},
        {"atari5200", "Atari 5200", "Atari800", false},
        {"atari7800", "Atari 7800", "ProSystem", false},
        {"lynx", "Atari Lynx", "Handy", false},
        {"msx", "MSX / MSX2", "blueMSX", false},
        {"colecovision", "ColecoVision", "blueMSX", false},
        {"intellivision", "Intellivision", "FreeIntv", false},
        {"vectrex", "Vectrex", "VecX", false},
    };
    return kDefs;
}

// A#13: "all" first. Consoles with 0 games are hidden (when there are no games at all the old list is kept, so
// the screen is never empty). Order: consoles used lately (most recent first), then the rest by game count
// (ties keep the table order, so the wheel does not jump around on every status refresh).
inline std::vector<SystemItem> build_systems_list(const std::vector<ArcadeGameItem>& games,
                                                  const std::vector<RecentItem>& recents) {
    std::unordered_map<std::string, int> counts;
    for (const auto& g : games) ++counts[g.system_key];
    const bool none = games.empty();
    struct Row { SystemItem item; int recent; size_t order; };
    std::vector<Row> rows;
    size_t order = 0;
    for (const auto& d : system_defs()) {
        auto it = counts.find(d.key);
        int cnt = it == counts.end() ? 0 : it->second;
        ++order;
        if (cnt == 0 && !(none && d.always)) continue;
        int rec = 1 << 20;  // not in the recents
        for (size_t r = 0; r < recents.size() && r < 5; ++r) {
            if (recents[r].system == d.key) { rec = int(r); break; }
        }
        rows.push_back({SystemItem{d.key, d.label, d.core, cnt}, rec, order});
    }
    std::stable_sort(rows.begin(), rows.end(), [](const Row& a, const Row& b) {
        if (a.recent != b.recent) return a.recent < b.recent;
        if (a.item.count != b.item.count) return a.item.count > b.item.count;
        return a.order < b.order;
    });
    std::vector<SystemItem> out;
    out.push_back(SystemItem{"all", "Todas las ROMs", "Multi-Sistema", int(games.size())});
    for (auto& r : rows) out.push_back(std::move(r.item));
    return out;
}

// After the list was rebuilt, find where the console the user was on went (-1 when it is gone).
inline int find_system_index(const std::vector<SystemItem>& systems, const std::string& key) {
    for (size_t i = 0; i < systems.size(); ++i) {
        if (systems[i].key == key) return int(i);
    }
    return -1;
}

}  // namespace aegis
