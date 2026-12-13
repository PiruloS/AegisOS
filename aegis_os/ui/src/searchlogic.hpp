#pragma once
// 0.9.0 R2 (A#14): search in ALL consoles (shortcut "/" or the pad Y) and the last 5 searches.
// Every word of the query must appear in the title, the file name or the console name (no accents, no capitals).
// Pure logic + two tiny file helpers: tests/test_r2_tv2.cpp.

#include <algorithm>
#include <fstream>
#include <sstream>
#include <string>
#include <vector>

#include "gamelist.hpp"

namespace aegis {
namespace search {

constexpr size_t kMaxHistory = 5;
constexpr size_t kMaxResults = 500;

inline std::vector<std::string> words(const std::string& q) {
    std::vector<std::string> w;
    std::istringstream in(glist::fold(q));
    std::string t;
    while (in >> t) w.push_back(t);
    return w;
}

// Results over all consoles. Title starts with the first word: first. Then title contains it. Then the rest.
inline std::vector<ArcadeGameItem> all_consoles(const std::vector<ArcadeGameItem>& games, const std::string& query) {
    const auto w = words(query);
    std::vector<ArcadeGameItem> out;
    if (w.empty()) return out;
    std::vector<int> rank;
    for (const auto& g : games) {
        const std::string t = glist::fold(g.title), f = glist::fold(g.file_name), s = glist::fold(g.system_label);
        bool ok = true;
        for (const auto& x : w) {
            if (t.find(x) == std::string::npos && f.find(x) == std::string::npos && s.find(x) == std::string::npos) { ok = false; break; }
        }
        if (!ok) continue;
        int r = 2;
        if (t.compare(0, w[0].size(), w[0]) == 0) r = 0;
        else if (t.find(w[0]) != std::string::npos) r = 1;
        out.push_back(g);
        rank.push_back(r);
        if (out.size() >= kMaxResults * 4) break;
    }
    std::vector<size_t> idx(out.size());
    for (size_t i = 0; i < idx.size(); ++i) idx[i] = i;
    std::stable_sort(idx.begin(), idx.end(), [&](size_t a, size_t b) { return rank[a] < rank[b]; });
    std::vector<ArcadeGameItem> res;
    for (size_t i : idx) {
        if (res.size() >= kMaxResults) break;
        res.push_back(out[i]);
    }
    return res;
}

// Last searches, newest first, no repeats, at most 5.
inline void remember(std::vector<std::string>& hist, const std::string& q) {
    std::string t = q;
    while (!t.empty() && t.back() == ' ') t.pop_back();
    while (!t.empty() && t.front() == ' ') t.erase(t.begin());
    if (t.size() < 2) return;
    const std::string key = glist::fold(t);
    hist.erase(std::remove_if(hist.begin(), hist.end(), [&](const std::string& h) { return glist::fold(h) == key; }), hist.end());
    hist.insert(hist.begin(), t);
    if (hist.size() > kMaxHistory) hist.resize(kMaxHistory);
}

inline std::vector<std::string> load(const std::string& path) {
    std::vector<std::string> v;
    std::ifstream f(path);
    std::string line;
    while (std::getline(f, line) && v.size() < kMaxHistory) {
        if (!line.empty() && line.back() == '\r') line.pop_back();
        if (!line.empty() && line.size() <= 80) v.push_back(line);
    }
    return v;
}

inline void save(const std::string& path, const std::vector<std::string>& hist) {
    std::ofstream f(path, std::ios::trunc);
    for (const auto& h : hist) f << h << "\n";
}

}  // namespace search
}  // namespace aegis
