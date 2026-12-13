// 0.9.0 TV-1: cached game list (A#1) and console list (A#13). g++ -std=c++17 -Iui/src ui/tests/test_gameview.cpp
#include <cassert>
#include <cstdio>

#include "gameview.hpp"

using namespace aegis;

static ArcadeGameItem game(const std::string& sys, const std::string& title, const std::string& file) {
    ArcadeGameItem g;
    g.system_key = sys;
    g.system_label = sys;
    g.title = title;
    g.file_name = file;
    return g;
}

int main() {
    std::vector<ArcadeGameItem> all;
    for (int i = 0; i < 9000; ++i) all.push_back(game("arcade", "Game " + std::to_string(i), "g" + std::to_string(i) + ".zip"));
    all.push_back(game("snes", "Super Mario World", "smw.sfc"));
    all.push_back(game("snes", "Zelda", "zelda.sfc"));
    all.push_back(game("gba", "Metroid Fusion", "mf.gba"));

    // One computation for many frames
    GameListCache c;
    for (int f = 0; f < 100; ++f) {
        GameView v = c.get(all, "snes", "");
        assert(v.size() == 2 && v[0].title == "Super Mario World" && v[1].title == "Zelda");
    }
    assert(c.rebuilds == 1);
    assert(c.get(all, "all", "").size() == 9003);
    assert(c.rebuilds == 2);

    // Search is case-insensitive, by title, file name and console
    assert(c.get(all, "all", "MARIO").size() == 1);
    assert(c.get(all, "snes", "zelda.SFC").size() == 1);
    assert(c.get(all, "all", "metroid")[0].file_name == "mf.gba");
    assert(c.get(all, "all", "nothing here").empty());
    assert(c.get(all, "", "game 8999").size() == 1);

    // A change in the list is noticed (favourite, new game); a view taken before keeps working
    GameView old = c.get(all, "snes", "");
    int before = c.rebuilds;
    all[9000].favorite = true;
    GameView fresh = c.get(all, "snes", "");
    // review M5: a favourite or a new cover refreshes the snapshot but does not redo the filter
    assert(c.rebuilds == before && fresh[0].favorite && !old[0].favorite);
    all[9000].has_cover = true; all[9000].cover_path = "/x/z.png";
    assert(c.get(all, "snes", "")[0].has_cover && c.rebuilds == before);
    all[9000].file_name = "other.sfc";  // a file rename IS noticed
    assert(c.get(all, "snes", "other")[0].file_name == "other.sfc" && c.rebuilds == before + 1);
    all.push_back(game("snes", "Kirby", "kirby.sfc"));
    assert(c.get(all, "snes", "").size() == 3);
    std::vector<ArcadeGameItem> other;
    assert(c.get(other, "snes", "").empty());
    assert(old.size() == 2 && old[1].title == "Zelda");  // the old view is still valid

    // A#13: empty consoles are hidden, the busiest first, the last played one at the top
    std::vector<RecentItem> rec;
    std::vector<SystemItem> s = build_systems_list(all, rec);
    assert(s[0].key == "all" && s[0].count == int(all.size()));
    assert(s.size() == 4);  // all + arcade + snes + gba
    assert(s[1].key == "arcade" && s[2].key == "snes" && s[3].key == "gba");
    RecentItem r;
    r.system = "gba";
    r.file = "mf.gba";
    rec.push_back(r);
    s = build_systems_list(all, rec);
    assert(s[1].key == "gba" && s[2].key == "arcade");
    assert(find_system_index(s, "snes") == 3 && find_system_index(s, "psp") == -1);
    // no games at all: the usual consoles stay so the screen is not empty
    s = build_systems_list({}, {});
    assert(s.size() > 5 && s[0].key == "all" && s[1].key == "arcade");

    std::puts("test_gameview ok");
    return 0;
}

