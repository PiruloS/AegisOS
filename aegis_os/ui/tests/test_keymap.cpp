// Tests of the keyboard map (keymap.hpp). No SDL.
#include "../src/keymap.hpp"

#include <cassert>
#include <iostream>

using namespace aegis::keymap;

int main() {
    // every key of the list
    assert(map_key(K_LGUI, 0, false) == Key::START && map_key(K_RGUI, 0, true) == Key::START);
    assert(map_key(K_ESCAPE, 0, false) == Key::BACK && map_key(K_BACKSPACE, 0, false) == Key::BACK);
    assert(map_key(K_RETURN, 0, false) == Key::ACCEPT && map_key(K_SPACE, 0, false) == Key::ACCEPT && map_key(K_KP_ENTER, 0, false) == Key::ACCEPT);
    assert(map_key(K_UP, 0, false) == Key::UP && map_key(K_DOWN, 0, false) == Key::DOWN);
    assert(map_key(K_LEFT, 0, false) == Key::LEFT && map_key(K_RIGHT, 0, false) == Key::RIGHT);
    assert(map_key(K_TAB, 0, false) == Key::FOCUS_NEXT && map_key(K_TAB, MOD_SHIFT, false) == Key::FOCUS_PREV);
    assert(map_key(K_PAGEUP, 0, false) == Key::PAGE_UP && map_key(K_PAGEDOWN, 0, false) == Key::PAGE_DOWN);
    assert(map_key(K_HOME, 0, false) == Key::FIRST && map_key(K_END, 0, false) == Key::LAST);
    assert(map_key(K_F1, 0, false) == Key::QUICK_MENU);
    assert(map_key(K_VOLUMEUP, 0, false) == Key::VOL_UP && map_key(K_VOLUMEDOWN, 0, false) == Key::VOL_DOWN && map_key(K_MUTE, 0, false) == Key::VOL_MUTE);
    assert(map_key(K_POWER, 0, false) == Key::POWER);
    assert(map_key(K_F4, MOD_ALT, false) == Key::CLOSE_APP && map_key(K_Q, MOD_CTRL, false) == Key::CLOSE_APP);
    // F4 alone and q alone do nothing here
    assert(map_key(K_F4, 0, false) == Key::NONE && map_key(K_Q, 0, false) == Key::NONE);
    // while typing: space, backspace, tab, home, end, F1 stay with the text; Esc, Enter and arrows still work
    assert(map_key(K_SPACE, 0, true) == Key::NONE && map_key(K_BACKSPACE, 0, true) == Key::NONE);
    assert(map_key(K_TAB, 0, true) == Key::NONE && map_key(K_HOME, 0, true) == Key::NONE && map_key(K_F1, 0, true) == Key::NONE);
    assert(map_key(K_ESCAPE, 0, true) == Key::BACK && map_key(K_RETURN, 0, true) == Key::ACCEPT && map_key(K_LEFT, 0, true) == Key::LEFT);
    // closing keys also work while typing
    assert(map_key(K_Q, MOD_CTRL, true) == Key::CLOSE_APP);
    // volume steps
    assert(volume_after(50, Key::VOL_UP) == 55 && volume_after(50, Key::VOL_DOWN) == 45);
    assert(volume_after(98, Key::VOL_UP) == 100 && volume_after(2, Key::VOL_DOWN) == 0);
    // the question box: Accept = yes, Back or any other key = no, no key leaves it open
    assert(ask_answer(Key::ACCEPT).yes && ask_answer(Key::ACCEPT).close);
    assert(!ask_answer(Key::BACK).yes && ask_answer(Key::BACK).close);
    assert(!ask_answer(Key::NONE).close);
    // 0.8.2: the power key and the volume keys do not answer the question (the same press reaches aegisd)
    assert(!ask_answer(Key::POWER).close && !ask_answer(Key::POWER).yes);
    assert(!ask_answer(Key::VOL_UP).close && !ask_answer(Key::VOL_MUTE).close);
    int n = 0;
    assert(help_lines(&n) != nullptr && n == 4);
    // virtual cursor
    assert(cursor_visible("always", false, 999999, false));
    assert(cursor_visible("auto", false, 999999, true));       // question / Apagando screen: always shown
    assert(cursor_visible("hidden", false, 999999, true));
    assert(!cursor_visible("auto", false, 0, false));          // never moved: hidden
    assert(cursor_visible("auto", true, 100, false));
    assert(cursor_visible("auto", true, 29999, false));        // still shown after 5 s (old rule hid it)
    assert(!cursor_visible("auto", true, 30000, false));       // 30 s still: hidden
    assert(!cursor_visible("hidden", false, 0, false));        // hidden and no mouse: hidden
    assert(cursor_visible("hidden", true, 100, false));        // hidden, but a real mouse moved: shown
    assert(!cursor_visible("hidden", true, 30000, false));
    assert(cursor_visible("", true, 100, false));              // empty mode = auto
    std::cout << "test_keymap ok\n";
    return 0;
}
