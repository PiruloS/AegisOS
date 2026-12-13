// 0.9.0 R2 TV-2: hint bar, on-screen keyboard, game list jumps, search, home hub, fit screen, wizard.
// g++ -std=c++17 -Iui/src ui/tests/test_r2_tv2.cpp -o t && t
#include <cassert>
#include <cstdio>
#include <cstdlib>

#include "fitscreen.hpp"
#include "gamelist.hpp"
#include "hintbar.hpp"
#include "homehub.hpp"
#include "osk.hpp"
#include "qrlayout.hpp"
#include "searchlogic.hpp"
#include "status.hpp"
#include "wizard.hpp"

using namespace aegis;

static ArcadeGameItem G(const char* title, const char* sys, const char* file, bool fav = false, bool cover = true) {
    ArcadeGameItem g;
    g.title = title; g.system_key = sys; g.system_label = sys; g.file_name = file; g.favorite = fav; g.has_cover = cover;
    return g;
}

static void test_hint() {
    hint::PadNames p{"A", "B", "Y", "Menu", "Y"};
    hint::Ctx c;
    c.dev = hint::Dev::KEYBOARD;
    auto v = hint::build(c, p);
    assert(v.size() == 5 && v[0].glyph == "Enter" && v[1].glyph == "Esc" && v[2].glyph == "Tab" && v[3].glyph == "F1" && v[4].glyph == "/");
    assert(v[2].label == "Arcade");
    c.in_arcade = true;
    assert(hint::build(c, p)[2].label == "Streaming");
    c.in_game_list = true;
    assert(hint::build(c, p).back().glyph == "PgUp/PgDn");
    c.dev = hint::Dev::PAD;
    c.in_arcade = false;
    v = hint::build(c, p);
    assert(v[0].glyph == "A" && v.back().glyph == "L1/R1" && v[2].glyph == "Y" && v[2].label == "Arcade");  // outside Arcade: Y switches
    c.in_arcade = true;
    v = hint::build(c, p);
    assert(v[2].glyph == "Y" && v[2].label == "Buscar");  // in Arcade: Y searches
    c.dev = hint::Dev::MOUSE;
    assert(hint::build(c, p).empty());
    c.dev = hint::Dev::KEYBOARD; c.typing = true;
    assert(hint::build(c, p).size() == 2);
}

static void test_osk() {
    for (int pg = 0; pg < osk::kPages; ++pg) {
        assert(int(osk::rows(pg).size()) == osk::kRows);
        for (int r = 0; r < osk::kRows; ++r) { assert(osk::row_count(pg, r) >= 1 && osk::row_count(pg, r) <= 12); }
    }
    osk::Board b;
    std::string buf;
    osk::press("a", b, buf, 10);
    b.caps = true;
    osk::press("b", b, buf, 10);
    assert(buf == "aB");
    osk::press("#+=", b, buf, 10);
    assert(b.page == osk::SYMBOLS && osk::key_at(b.page, 0, 0) == "!");
    osk::press("\xC3\xA1\xC3\xA9", b, buf, 10);  // the accents page
    assert(b.page == osk::ACCENTS);
    osk::press("\xC3\xB1", b, buf, 10);  // n with tilde, capitals on
    assert(buf == "aB\xC3\x91");
    osk::press("Borrar", b, buf, 10);  // removes the whole letter, not one byte
    assert(buf == "aB");
    b.caps = false;
    osk::press("\xC3\xBC", b, buf, 10);
    osk::press("\xC2\xBF", b, buf, 10);
    assert(buf == "aB\xC3\xBC\xC2\xBF");
    osk::press("x", b, buf, 5);  // 1 byte: 6 bytes now... stays at the limit
    assert(buf.size() <= 6);
    std::string full = "12345";
    osk::press("\xC3\xA1", b, full, 5);  // 2 bytes do not fit
    assert(full == "12345");
    assert(osk::press("Aceptar", b, buf, 9) == osk::Act::ACCEPT && osk::press("Ocultar", b, buf, 9) == osk::Act::CLOSE);
    osk::press("ABC", b, buf, 9);
    assert(b.page == osk::LETTERS);
    assert(osk::label("MAY", true) == "MAY*" && osk::label("e", true) == "E");
    assert(osk::upper("\xC3\xB7") == "\xC3\xB7");  // the division sign has no capital
    // every symbol of the audit can be typed
    std::string all;
    for (int pg = 0; pg < osk::kPages; ++pg)
        for (const auto& r : osk::rows(pg)) for (const auto& k : r) all += k;
    for (const char* s : {"!", "#", "$", "%", "&", "*", "+", "=", "(", ")", "?", "\xC2\xBF", "\xC2\xA1", "\xC3\xB1", "\xC3\xA1", "\xC3\xA9", "\xC3\xAD", "\xC3\xB3", "\xC3\xBA", "\xC3\xBC"})
        assert(all.find(s) != std::string::npos);
}

static void test_gamelist() {
    assert(glist::fold("\xC3\x91" "and\xC3\xBA") == "nandu");
    assert(glist::letter_of("  Zelda") == 'Z' && glist::letter_of("007 Nightfire") == '#' && glist::letter_of("\xC3\x81rbol") == 'A');
    std::vector<ArcadeGameItem> v = {G("Zelda", "nes", "z.nes", true, false), G("alpha", "nes", "a.nes"), G("Beta", "snes", "b.sfc"), G("Apple", "snes", "ap.sfc", true), G("1942", "nes", "1.nes")};
    auto az = glist::apply(v, glist::Order::AZ, glist::Filter::ALL, {});
    assert(az.size() == 5 && az[0].title == "1942" && az[1].title == "alpha" && az[2].title == "Apple" && az[4].title == "Zelda");
    assert(glist::apply(v, glist::Order::DEFAULT, glist::Filter::FAVORITES, {}).size() == 2);
    auto nc = glist::apply(v, glist::Order::DEFAULT, glist::Filter::NO_COVER, {});
    assert(nc.size() == 1 && nc[0].title == "Zelda");
    std::vector<RecentItem> rec = {{"snes", "b.sfc", "Beta"}, {"nes", "z.nes", "Zelda"}};
    auto rc = glist::apply(v, glist::Order::RECENT, glist::Filter::ALL, rec);
    assert(rc[0].title == "Beta" && rc[1].title == "Zelda" && rc[2].title == "alpha");
    assert(glist::jump_by(3, 10, 5) == 4 && glist::jump_by(3, -10, 5) == 0 && glist::jump_by(0, 5, 0) == 0);
    // letters: 1942(#) alpha Apple Beta Zelda -> groups: #, A, B, Z
    assert(glist::jump_letter(az, 0, true) == 1);
    assert(glist::jump_letter(az, 1, true) == 3);
    assert(glist::jump_letter(az, 3, true) == 4);
    assert(glist::jump_letter(az, 4, true) == 4);
    assert(glist::jump_letter(az, 2, false) == 1);  // middle of A: start of A
    assert(glist::jump_letter(az, 1, false) == 0);  // at start of A: previous group (#)
    assert(glist::jump_letter(az, 4, false) == 3);
    assert(glist::jump_letter({}, 0, true) == 0);
}

static void test_search() {
    std::vector<ArcadeGameItem> v = {G("Super Mario Bros", "nes", "smb.nes"), G("Mario Kart", "snes", "mk.sfc"), G("Dr. Mario", "nes", "dm.nes"),
                                     G("Zelda", "nes", "z.nes"), G("Pok\xC3\xA9mon Rojo", "gb", "pr.gb")};
    auto r = search::all_consoles(v, "mario");
    assert(r.size() == 3 && r[0].title == "Mario Kart");  // title starts with the word: first
    assert(search::all_consoles(v, "mario snes").size() == 1);
    assert(search::all_consoles(v, "pokemon").size() == 1);  // no accents needed
    assert(search::all_consoles(v, "   ").empty());
    std::vector<std::string> h;
    for (const char* q : {"mario", "zelda", "sonic", "metroid", "kirby", "Mario", "donkey"}) search::remember(h, q);
    assert(h.size() == 5 && h[0] == "donkey" && h[1] == "Mario");  // newest first, the repeat moved up
    search::remember(h, "a");  // too short
    assert(h[0] == "donkey");
    const std::string path = std::string(std::getenv("TEMP") ? std::getenv("TEMP") : ".") + "/r2_search_test.txt";
    search::save(path, h);
    assert(search::load(path) == h);
    std::remove(path.c_str());
}

static void test_hub() {
    std::vector<ArcadeGameItem> v = {G("A", "nes", "a.nes", true), G("B", "nes", "b.nes"), G("C", "snes", "c.sfc", true)};
    assert(hub::virtual_rows({}, {}).empty());
    assert(hub::virtual_rows({}, v).size() == 1 && hub::virtual_rows({}, v)[0].key == hub::kFavorites);
    std::vector<RecentItem> rec = {{"nes", "gone.nes", "Gone"}, {"snes", "c.sfc", "C"}, {"nes", "b.nes", "B"}};
    auto rows = hub::virtual_rows(rec, v);
    assert(rows.size() == 3 && rows[0].key == hub::kContinue && rows[1].count == 2 && rows[2].count == 2);
    ArcadeGameItem g;
    assert(hub::last_game(rec, v, &g) && g.title == "C");  // the missing ROM is skipped
    assert(hub::games_of(hub::kContinue, rec, v).size() == 1 && hub::games_of(hub::kRecents, rec, v)[1].title == "B");
    assert(hub::is_virtual("__favs") && !hub::is_virtual("nes"));
    assert(hub::show_apk_qr_home(true, 0) && !hub::show_apk_qr_home(true, 1) && !hub::show_apk_qr_home(false, 0));
    const std::string path = std::string(std::getenv("TEMP") ? std::getenv("TEMP") : ".") + "/r2_home_test.txt";
    hub::save_section(path, "arcade");
    assert(hub::load_section(path) == "arcade");
    hub::save_section(path, "bogus");
    assert(hub::load_section(path) == "arcade");
    std::remove(path.c_str());
    assert(hub::load_section(path).empty());
}

static void test_fit() {
    assert(fit::shown_pct(5, 0) == 5 && fit::shown_pct(5, 12) == 12 && fit::shown_pct(0, 99) == 15);
    assert(fit::step_pct(15, 1) == 15 && fit::step_pct(0, -1) == 0 && fit::step_pct(4, 1) == 5);
    const int sizes[4][2] = {{1024, 600}, {1366, 768}, {1920, 1080}, {3840, 2160}};
    for (auto& s : sizes) {
        for (int pct : {0, 5, 15}) {
            auto g = fit::geometry(s[0], s[1], pct, 40);
            assert(g.edge.w == s[0] && g.safe.x == pct * s[0] / 100 && g.safe.y == pct * s[1] / 100);
            for (int i = 0; i < 4; ++i) {  // each arrow box stays inside the safe area, on screen
                assert(g.arrow[i].x >= g.safe.x && g.arrow[i].y >= g.safe.y);
                assert(g.arrow[i].x + g.arrow[i].w <= g.safe.x + g.safe.w && g.arrow[i].y + g.arrow[i].h <= g.safe.y + g.safe.h);
            }
            // the interface layout leaves at least the same margin
            auto m = compute_layout(s[0], s[1], 100, fit::shown_pct(0, pct));
            assert(m.margin >= g.safe.x || pct > 10);
        }
    }
}

static void test_wizard() {
    assert(wiz::kSteps == 5);
    assert(wiz::kind_of(0) == wiz::Kind::LANG && wiz::kind_of(1) == wiz::Kind::FIT && wiz::kind_of(2) == wiz::Kind::NET &&
           wiz::kind_of(3) == wiz::Kind::PADS && wiz::kind_of(4) == wiz::Kind::QR);
    for (int s = 0; s < 4; ++s) {
        assert(wiz::button_count(s) == 2 && wiz::act_of(s, 1) == wiz::Act::NEXT && wiz::act_of(s, 0) == wiz::Act::ACTION);
        // "Omitir" does not exist before the last step
        for (int b = 0; b < wiz::button_count(s); ++b) assert(wiz::act_of(s, b) != wiz::Act::SKIP);
    }
    assert(wiz::button_count(4) == 3 && wiz::act_of(4, 2) == wiz::Act::SKIP && wiz::act_of(4, 0) == wiz::Act::FINISH);
    assert(wiz::next_step(4) == 4 && wiz::prev_step(0) == 0 && wiz::next_step(1) == 2);
    assert(wiz::opens_fit_first(false, false) && !wiz::opens_fit_first(true, false) && !wiz::opens_fit_first(false, true));
    // E7: the QR of the last step fits in a 1024x600 screen (box as tall as the screen, QR from about y=170)
    auto m = compute_layout(1024, 600, 100, 5);
    const int box_h = wizard_qr_box_h(600, 400, m.scale);
    const int top = 600 - box_h > 0 ? (600 - box_h) / 2 : 0;
    const int bottom = top + box_h;
    const int qy = top + int(190 * m.scale);
    const QrLayout ql = wizard_qr_layout(qy, bottom, (1024 - 2 * m.margin) / 2, m.scale, 3);
    assert(ql.qs >= 21 * 4);                       // at least 4 px per module for a 21-module QR
    assert(ql.end_y + 3 * int(52 * m.scale) <= bottom + 4);  // texts and the 3 buttons end inside the box
    std::printf("E7 1024x600: qr=%d end_y=%d bottom=%d\n", ql.qs, ql.end_y, bottom);
}

int main() {
    test_hint();
    test_osk();
    test_gamelist();
    test_search();
    test_hub();
    test_fit();
    test_wizard();
    std::printf("test_r2_tv2: OK\n");
    return 0;
}
