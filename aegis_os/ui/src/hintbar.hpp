#pragma once
// 0.9.0 R2 (A#8): the bottom help bar follows the LAST device the owner used.
//   keyboard -> real key names (Enter, Esc, Tab, F1, /)   pad -> the pad button names   mouse -> nothing.
// Pure logic, no SDL: tests/test_r2_tv2.cpp.

#include <string>
#include <vector>

namespace aegis {
namespace hint {

enum class Dev { KEYBOARD, PAD, MOUSE };

struct Item {
    std::string glyph;  // text of the keycap
    std::string label;  // what it does (Spanish; i18n translates it)
};

struct PadNames {  // glyphs of the pad in the owner's hands (pad_button_glyph of status.hpp)
    std::string accept, back, mode, menu, search;
};

struct Ctx {
    Dev dev = Dev::KEYBOARD;
    bool in_arcade = false;      // the other mode is named in the "mode" hint
    bool in_game_list = false;   // adds the jump hints (PgUp/PgDn, L1/R1)
    bool typing = false;         // an on-screen or text field is open: only the typing keys count
    std::string shoulder;        // 0.9.0 R4: what LB / RB do on this screen (padnav::shoulder_label); empty = nothing
};

inline std::vector<Item> build(const Ctx& c, const PadNames& p) {
    std::vector<Item> v;
    const std::string other = c.in_arcade ? "Streaming" : "Arcade";
    if (c.dev == Dev::MOUSE) return v;  // the mouse needs no help bar
    if (c.typing) {
        if (c.dev == Dev::KEYBOARD) {
            v.push_back({"Enter", "Aceptar"});
            v.push_back({"Esc", "Cerrar"});
        } else {
            v.push_back({p.accept, "Escribir"});
            v.push_back({p.back, "Cerrar"});
        }
        return v;
    }
    if (c.dev == Dev::KEYBOARD) {
        v.push_back({"Enter", "Abrir"});
        v.push_back({"Esc", "Atras"});
        v.push_back({"Tab", other});
        v.push_back({"F1", "Menu"});
        v.push_back({"/", "Buscar"});
        if (c.in_game_list) v.push_back({"PgUp/PgDn", "Saltar 10"});
    } else {
        v.push_back({p.accept, "Abrir"});
        v.push_back({p.back, "Atras"});
        // In Arcade the mode button opens the search (Back returns to Streaming); elsewhere it switches the mode.
        if (c.in_arcade && !p.search.empty()) v.push_back({p.search, "Buscar"});
        else v.push_back({p.mode, other});
        v.push_back({p.menu, "Menu"});
        if (c.in_game_list) v.push_back({"L1/R1", "Saltar 10"});
        else if (!c.shoulder.empty()) v.push_back({"L1/R1", c.shoulder});
    }
    return v;
}

}  // namespace hint
}  // namespace aegis
