#pragma once
// 0.8.1: the keyboard map of the TV, as pure logic (no SDL, so it is tested in ui/tests/test_keymap.cpp).
// map_key() answers what a key means. main.cpp acts on the answer and keeps the old chain for the keys that
// answer Key::NONE (letters, typing, the on-screen keyboard). The list of keys is in docs/GUIA.md.
//
// Key codes are the SDL2 values; main.cpp checks each of them with a static_assert against SDL_keycode.h.

#include <string>

namespace aegis {
namespace keymap {

constexpr int K_BACKSPACE = 8, K_TAB = 9, K_RETURN = 13, K_ESCAPE = 27, K_SPACE = 32;
constexpr int K_Q = 113;
constexpr int K_F1 = 1073741882, K_F4 = 1073741885;
constexpr int K_HOME = 1073741898, K_PAGEUP = 1073741899, K_END = 1073741901, K_PAGEDOWN = 1073741902;
constexpr int K_RIGHT = 1073741903, K_LEFT = 1073741904, K_DOWN = 1073741905, K_UP = 1073741906;
constexpr int K_KP_ENTER = 1073741912, K_POWER = 1073741926;
constexpr int K_MUTE = 1073741951, K_VOLUMEUP = 1073741952, K_VOLUMEDOWN = 1073741953;
constexpr int K_LGUI = 1073742051, K_RGUI = 1073742055;

constexpr int MOD_SHIFT = 1, MOD_CTRL = 2, MOD_ALT = 4;

enum class Key {
    NONE,        // not handled here: the old chain decides (letters, typing, the on-screen keyboard)
    START,       // Win / Super: the start screen (home), every window closed
    BACK,
    ACCEPT,
    UP, DOWN, LEFT, RIGHT,
    FOCUS_NEXT,  // Tab
    FOCUS_PREV,  // Shift+Tab
    PAGE_UP, PAGE_DOWN,
    FIRST, LAST,
    QUICK_MENU,  // F1
    VOL_UP, VOL_DOWN, VOL_MUTE,
    POWER,       // power key: "Apagar el equipo?"
    CLOSE_APP,   // Alt+F4, Ctrl+Q: close the open app or game, after a question
};

// typing: a text box is open, so letters, space and backspace belong to the text.
inline Key map_key(int sym, int mods, bool typing) {
    const bool shift = (mods & MOD_SHIFT) != 0, ctrl = (mods & MOD_CTRL) != 0, alt = (mods & MOD_ALT) != 0;
    if (sym == K_F4 && alt) return Key::CLOSE_APP;
    if (sym == K_Q && ctrl) return Key::CLOSE_APP;
    switch (sym) {
        case K_LGUI: case K_RGUI: return Key::START;
        case K_POWER: return Key::POWER;
        case K_VOLUMEUP: return Key::VOL_UP;
        case K_VOLUMEDOWN: return Key::VOL_DOWN;
        case K_MUTE: return Key::VOL_MUTE;
        case K_F1: return typing ? Key::NONE : Key::QUICK_MENU;
        case K_ESCAPE: return Key::BACK;
        case K_BACKSPACE: return typing ? Key::NONE : Key::BACK;
        case K_RETURN: case K_KP_ENTER: return Key::ACCEPT;
        case K_SPACE: return typing ? Key::NONE : Key::ACCEPT;
        case K_UP: return Key::UP;
        case K_DOWN: return Key::DOWN;
        case K_LEFT: return Key::LEFT;
        case K_RIGHT: return Key::RIGHT;
        case K_TAB: return typing ? Key::NONE : (shift ? Key::FOCUS_PREV : Key::FOCUS_NEXT);
        case K_PAGEUP: return Key::PAGE_UP;
        case K_PAGEDOWN: return Key::PAGE_DOWN;
        case K_HOME: return typing ? Key::NONE : Key::FIRST;
        case K_END: return typing ? Key::NONE : Key::LAST;
        default: return Key::NONE;
    }
}

// Lines of the help screen and the guide (one source for both).
inline const char* const* help_lines(int* count) {
    static const char* const L[] = {
        "Teclado: Windows = Inicio | Esc o Retroceso = atras | Enter o Espacio = aceptar",
        "Flechas = mover | Tab y Mayus+Tab = siguiente y anterior | Re Pag y Av Pag = saltar 5",
        "Inicio y Fin = primero y ultimo (en Ajustes) | F1 = menu rapido | S = Ajustes",
        "Volumen y silencio = volumen del sistema | Apagar = pregunta | Alt+F4 o Ctrl+Q = cerrar la app",
    };
    *count = int(sizeof(L) / sizeof(L[0]));
    return L;
}

// Next volume (percent) for a volume key: steps of 5, between 0 and 100.
inline int volume_after(int pct, Key k) {
    int v = pct + (k == Key::VOL_UP ? 5 : (k == Key::VOL_DOWN ? -5 : 0));
    return v < 0 ? 0 : (v > 100 ? 100 : v);
}

// The question box ("Apagar el equipo?" or "Cerrar la app?"). Accept = yes, anything else = no.
enum class Ask { NONE, POWER, CLOSE_APP };

struct AskResult { bool yes = false, close = false; };

inline AskResult ask_answer(Key k) {
    AskResult r;
    // 0.8.2: the power key does not answer (aegisd sees the same press and treats a second one as "yes"); a
    // volume key does not answer either. Any other key closes the question.
    const bool ignored = k == Key::NONE || k == Key::POWER || k == Key::VOL_UP || k == Key::VOL_DOWN || k == Key::VOL_MUTE;
    r.close = !ignored;
    r.yes = (k == Key::ACCEPT);
    return r;
}

// The virtual cursor of the TV (the system cursor is off; the mouse, the touchpad and the phone all move it).
// mode: "always", "hidden" or anything else (auto).
//   auto:   shows for 30 s after the mouse moved (was 5 s: the owner thought the cursor stopped working).
//   hidden: hidden, but a real mouse move shows it for 30 s too (a mouse that works and is not seen is worse).
//   confirm: a question or the Apagando screen is on: always shown, so the PC never looks frozen.
constexpr long long kCursorShowMs = 30000;
inline bool cursor_visible(const std::string& mode, bool ever_moved, long long ms_since_move, bool confirm) {
    if (confirm || mode == "always") return true;
    return ever_moved && ms_since_move < kCursorShowMs;
}

}  // namespace keymap
}  // namespace aegis
