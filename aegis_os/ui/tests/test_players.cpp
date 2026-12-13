// 0.9.1: players badge, sheet line, filter "Solo multijugador", order by players, JSON parse.
// g++ -std=c++17 -Wall -Wextra -Werror -Iui/src ui/tests/test_players.cpp
#include <cassert>
#include <cstdio>
#include <cstring>

#include "gamelist.hpp"
#include "i18n.hpp"

using namespace aegis;

static ArcadeGameItem game(const std::string& title, int players, bool known) {
    ArcadeGameItem g;
    g.title = title;
    g.system_key = "nes";
    g.file_name = title + ".nes";
    g.players = players;
    g.players_known = known;
    return g;
}

int main() {
    std::vector<ArcadeGameItem> all{game("B", 1, true), game("C", 1, false), game("A", 4, true), game("D", 2, true), game("E", 2, true)};
    auto multi = glist::apply(all, glist::Order::DEFAULT, glist::Filter::MULTI, {});
    assert(multi.size() == 3);  // A, D, E; the unknown C and the 1-player B are out
    auto ord = glist::apply(all, glist::Order::PLAYERS, glist::Filter::ALL, {});
    assert(ord[0].title == "A" && ord[1].title == "D" && ord[2].title == "E" && ord[3].title == "B" && ord[4].title == "C");
    assert(std::strcmp(glist::players_badge(all[2]), "4 J") == 0);
    assert(std::strcmp(glist::players_badge(all[1]), "") == 0);  // unknown: no badge
    assert(glist::players_line(all[3]) == "Jugadores: 2");
    assert(glist::players_line(all[1]) == "Jugadores: sin datos");
    // cycles come back to the start
    glist::Order o = glist::Order::DEFAULT;
    for (int i = 0; i < 4; ++i) o = glist::next_order(o);
    glist::Filter f = glist::Filter::ALL;
    for (int i = 0; i < 4; ++i) f = glist::next_filter(f);
    assert(o == glist::Order::DEFAULT && f == glist::Filter::ALL);
    // English
    std::string b;
    assert(i18n::tr("Solo multijugador", b) == "Solo multijugador");  // default language is Spanish\n    i18n::set_language("en");\n    assert(i18n::tr("Solo multijugador", b) == "Multiplayer only");\n    assert(i18n::tr("2 J", b) == "2 P");\n    assert(i18n::tr("Jugadores: 3", b) == "Players: 3");\n    assert(i18n::tr("Jugadores: sin datos", b) == "Players: unknown");\n    i18n::set_language("es");
    // JSON of the daemon
    const std::string js = R"({"arcade":{"count":2,"games":[{"title":"X","systemKey":"nes","fileName":"x.nes","players":4,"playersKnown":true},
{"title":"Y","systemKey":"nes","fileName":"y.nes","players":1,"playersKnown":false}]}})";
    DaemonStatus st = parse_daemon_status(js);
    assert(st.games.size() == 2);
    assert(st.games[0].players == 4 && st.games[0].players_known);
    assert(!st.games[1].players_known && st.games[1].players == 1);
    std::puts("test_players OK");
    return 0;
}

