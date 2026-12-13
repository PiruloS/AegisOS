#pragma once
// 0.9.0 R2 (A#20): the first-start guide, shorter and in a better order:
//   1 Idioma  2 Ajustar a la pantalla  3 Red  4 Mandos  5 QR del celular.
// One "Siguiente" button per step, Back (B / Esc) goes one step back, and "Omitir" only on the last step.
// The old step "Pantalla, tema y teclado" is gone (those live in Ajustes).
// Pure logic, no SDL: tests/test_r2_tv2.cpp.

#include <algorithm>
#include <string>

namespace aegis {
namespace wiz {

constexpr int kSteps = 5;

enum class Kind { LANG, FIT, NET, PADS, QR };
enum class Act { ACTION, NEXT, FINISH, BACK, SKIP };

inline Kind kind_of(int step) {
    switch (std::clamp(step, 0, kSteps - 1)) {
        case 0: return Kind::LANG;
        case 1: return Kind::FIT;
        case 2: return Kind::NET;
        case 3: return Kind::PADS;
        default: return Kind::QR;
    }
}

// Buttons of a step: [the step's own action, Siguiente]; the last step: [Finalizar, Atras, Omitir].
inline int button_count(int step) { return step >= kSteps - 1 ? 3 : 2; }

inline Act act_of(int step, int btn) {
    if (step >= kSteps - 1) return btn == 0 ? Act::FINISH : btn == 1 ? Act::BACK : Act::SKIP;
    return btn == 0 ? Act::ACTION : Act::NEXT;
}

inline int next_step(int step) { return std::clamp(step + 1, 0, kSteps - 1); }
inline int prev_step(int step) { return std::clamp(step - 1, 0, kSteps - 1); }

// The title line of each step ("Paso N: ...").
inline std::string title(int step) {
    switch (kind_of(step)) {
        case Kind::LANG: return "Paso 1: Idioma";
        case Kind::FIT: return "Paso 2: Ajustar a la pantalla";
        case Kind::NET: return "Paso 3: Red Wi-Fi, Ethernet y Audio";
        case Kind::PADS: return "Paso 4: Mandos";
        default: return "Paso 5: Control remoto con el celular";
    }
}

// The first start opens the screen fit test before anything else (a cut screen hides the rest of the guide).
inline bool opens_fit_first(bool setup_done, bool fit_ever_set) { return !setup_done && !fit_ever_set; }

}  // namespace wiz
}  // namespace aegis
