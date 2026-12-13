// 0.9.0 R4 (TV-4): padnav.hpp. g++ -std=c++17 -Wall -Wextra -Werror -Isrc tests/test_r4_padnav.cpp
#include "../src/padnav.hpp"
#include "../src/r3tv.hpp"
#include "../src/status.hpp"

#include <cstdio>
#include <string>

using namespace aegis::padnav;

static int fails = 0;
#define CHECK(c) do { if (!(c)) { std::printf("FAIL line %d: %s\n", __LINE__, #c); ++fails; } } while (0)

int main() {
    // roles: the chosen buttons win, LB / RB page, Select = help
    CHECK(role_of(0, 0, 1, 3, 6) == Role::ACCEPT);
    CHECK(role_of(1, 0, 1, 3, 6) == Role::BACK);
    CHECK(role_of(3, 0, 1, 3, 6) == Role::MODE);
    CHECK(role_of(6, 0, 1, 3, 6) == Role::MENU);
    CHECK(role_of(9, 0, 1, 3, 6) == Role::PAGE_PREV);
    CHECK(role_of(10, 0, 1, 3, 6) == Role::PAGE_NEXT);
    CHECK(role_of(4, 0, 1, 3, 6) == Role::HELP);
    CHECK(role_of(9, 0, 1, 9, 6) == Role::MODE);  // a remapped pad: LB is "mode", not a page button
    CHECK(role_of(2, 0, 1, 3, 6) == Role::NONE);

    CHECK(shoulder_word(Ctx::GAMES, true) == "jump_next");
    CHECK(shoulder_word(Ctx::SETTINGS, false) == "page_prev");
    CHECK(shoulder_word(Ctx::NONE, true).empty());
    CHECK(std::string(shoulder_label(Ctx::TABS)) == "Pestana");
    CHECK(std::string(shoulder_label(Ctx::NONE)).empty());

    // page_move stops at the ends, cycle wraps
    CHECK(page_move(0, 100, 5, true) == 5);
    CHECK(page_move(98, 100, 5, true) == 99);
    CHECK(page_move(2, 100, 5, false) == 0);
    CHECK(page_move(0, 0, 5, true) == 0);
    CHECK(cycle(0, 5, false) == 4);
    CHECK(cycle(4, 5, true) == 0);
    CHECK(cycle(0, 0, true) == 0);

    // the focus is always inside the visible window, at 3 screen sizes (rows that fit: 8, 12, 18)
    const int vis[3] = {8, 12, 18};  // 1024x768, 1366x768, 1920x1080
    for (int v = 0; v < 3; ++v) {
        for (int count : {1, 5, 40, 300}) {
            int scroll = 0;
            for (int idx = 0; idx < count; ++idx) {  // walk down
                scroll = keep_visible(idx, scroll, vis[v], count);
                CHECK(idx >= scroll && idx < scroll + vis[v]);
                CHECK(scroll >= 0 && (count <= vis[v] ? scroll == 0 : scroll <= count - vis[v]));
            }
            for (int idx = count - 1; idx >= 0; --idx) {  // and back up
                scroll = keep_visible(idx, scroll, vis[v], count);
                CHECK(idx >= scroll && idx < scroll + vis[v]);
            }
            int idx = 0;  // pages
            scroll = 0;
            for (int i = 0; i < 100; ++i) {
                idx = page_move(idx, count, kPageRows, true);
                scroll = keep_visible(idx, scroll, vis[v], count);
                CHECK(idx >= scroll && idx < scroll + vis[v]);
            }
            CHECK(idx == count - 1);
        }
    }

    // repeat: one move at once, nothing before 400 ms, then every 140 ms, then every 70 ms after 1.2 s
    {
        Repeater r;
        CHECK(r.press(1, 1000) == "down");
        CHECK(r.tick(1200).empty());
        CHECK(r.tick(1400) == "down");
        CHECK(r.tick(1500).empty());
        CHECK(r.tick(1540) == "down");
        CHECK(r.tick(2100) == "down");
        CHECK(r.tick(2150).empty());
        CHECK(r.tick(2170).empty());
        CHECK(r.tick(2240) == "down");   // 1240 ms held: from now on every 70 ms
        CHECK(r.tick(2300).empty());
        CHECK(r.tick(2310) == "down");
        r.release(1, 2400);
        CHECK(r.tick(5000).empty());     // released: nothing repeats
    }
    // two directions: the last pressed repeats, and when it is released the other one takes over
    {
        Repeater r;
        CHECK(r.press(3, 0) == "right");
        CHECK(r.press(1, 100) == "down");
        CHECK(r.tick(499).empty());
        CHECK(r.tick(500) == "down");
        r.release(1, 700);
        CHECK(r.tick(800).empty());      // the other one waits its first delay again
        CHECK(r.tick(1100) == "right");
        r.release(3, 1200);
        CHECK(r.tick(9000).empty());
    }
    // hat: UP 1, RIGHT 2, DOWN 4, LEFT 8
    {
        Repeater r;
        CHECK(r.hat(1, 0) == "up");
        CHECK(r.hat(1, 50).empty());     // same value again: no second move
        CHECK(r.tick(400) == "up");
        CHECK(r.hat(0, 450).empty());
        CHECK(r.tick(2000).empty());
        CHECK(r.hat(8, 3000) == "left");
        CHECK(r.hat(2, 3100) == "right");  // left released and right pressed in one event
        CHECK(r.cur == 3 && !r.held[2]);
        r.clear();
        CHECK(r.tick(9000).empty());
        CHECK(r.press(7, 0).empty());    // a bad direction does nothing
    }

    // cursor: nav hides it, a real move brings it back, a question keeps it, OK clicks only when it is visible
    {
        CursorRule c;
        CHECK(c.visible(true, false));
        c.on_nav();
        CHECK(!c.visible(true, false));
        CHECK(c.visible(true, true));        // the shutdown question
        CHECK(!c.visible(false, false));
        c.on_move();
        CHECK(c.visible(true, false));
        CHECK(!c.visible(false, false));     // the 30 s timer still applies
        CHECK(ok_action(true, true) == OkAct::CLICK_CURSOR);
        CHECK(ok_action(true, false) == OkAct::ACCEPT_FOCUS);
        CHECK(ok_action(false, true) == OkAct::ACCEPT_FOCUS);
        CHECK(ok_action(false, false) == OkAct::ACCEPT_FOCUS);
    }

    // R4-b: a held direction stops after 10 s without a new press (a lost "button up" cannot stick)
    {
        Repeater r;
        CHECK(r.press(0, 0) == "up");
        CHECK(r.tick(9000) == "up");
        CHECK(r.tick(10001).empty());
        CHECK(r.cur == -1);
        CHECK(r.tick(11000).empty());
    }
    // R4-b: paste cuts at the first bad UTF-8 byte
    CHECK(utf8_valid_prefix("abc") == 3);
    CHECK(utf8_valid_prefix("a\xC3\xB1" "b") == 4);
    CHECK(utf8_valid_prefix("ab\x80" "cd") == 2);            // stray continuation byte
    CHECK(utf8_valid_prefix("ab\xC3") == 2);                  // cut in the middle of a letter
    CHECK(utf8_valid_prefix("ab\xC0\xAF") == 2);              // overlong
    CHECK(utf8_valid_prefix("ab\xED\xA0\x80") == 2);          // surrogate
    CHECK(utf8_valid_prefix("ab\xF4\x90\x80\x80") == 2);      // above U+10FFFF
    CHECK(utf8_valid_prefix("ab\xFF") == 2);
    CHECK(utf8_valid_prefix("\xE2\x82\xAC") == 3);            // euro sign is fine
    CHECK(paste_text("clave\xFF" "mala", 0, 63, false) == "clave");
    CHECK(paste_text("\x80" "x", 0, 63, true).empty());
    CHECK(paste_text("\xF0\x9F\x98\x80ok", 0, 63, true) == "\xF0\x9F\x98\x80ok");

    // paste
    CHECK(is_paste('v', MOD_CTRL));
    CHECK(!is_paste('v', 0));
    CHECK(!is_paste('v', MOD_CTRL | MOD_SHIFT));
    CHECK(is_paste(K_INSERT, MOD_SHIFT));
    CHECK(!is_paste(K_INSERT, 0));
    CHECK(paste_text("https://a.b/c\r\n", 0, 96, true) == "https://a.b/c");
    CHECK(paste_text("  hola\tmundo \n", 0, 32, true) == "hola mundo");
    CHECK(paste_text("  clave con espacios  ", 0, 63, false) == "  clave con espacios  ");
    CHECK(paste_text("abc\ndef", 0, 32, true) == "abcdef");
    CHECK(paste_text("abcdef", 4, 6, true) == "ab");              // only the room that is left
    CHECK(paste_text("abcdef", 6, 6, true).empty());              // full
    CHECK(paste_text("   \n", 0, 6, true).empty());
    CHECK(paste_text("", 0, 6, true).empty());
    CHECK(paste_text("a\x01\x7f" "b", 0, 10, true) == "ab");      // control characters go
    {
        const std::string clip = "a\xC3\xB1" "b";                  // a n-tilde b: the tilde is 2 bytes
        CHECK(paste_text(clip, 0, 2, true) == "a");               // 2 bytes would cut the tilde: stop before it
        CHECK(paste_text(clip, 0, 3, true) == "a\xC3\xB1");
        CHECK(paste_text(clip, 0, 9, true) == clip);
    }

    // R4 web apps: the notice of Stremio without server (status.apps.launch_error) shows title and msg, no Reintentar
    {
        aegis::DaemonStatus st;
        st.app_err_seq = 7; st.app_err_code = "stremio_no_server"; st.app_err_app_id = "stremio";
        st.app_err_title = "Stremio sin servidor"; st.app_err_msg = "Los torrents no funcionan"; st.app_err_can_retry = false;
        st.connected = true;
        long long seen = 0; bool inited = true;  // an older notice was already seen
        CHECK(aegis::app_launch_error_due(st, seen, inited));
        std::string ti, ms;
        aegis::app_err_text(st, ti, ms);
        CHECK(ti == "Stremio sin servidor" && ms == "Los torrents no funcionan");
        CHECK(!aegis::r3::notice_has_retry(st));
        CHECK(aegis::r3::notice_seconds(st) == 12);
    }

    if (fails == 0) std::printf("test_r4_padnav: all ok\n");
    return fails == 0 ? 0 : 1;
}
