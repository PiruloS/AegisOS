#pragma once
// 0.8.5: which screen the resolution list talks about, when there are several (display_info of aegisd).
//   one screen lit (or secondary_only)        -> the modes of THAT screen, not of a primary that is off
//   duplicate with 2+ lit                     -> only the modes every lit screen has, set on all of them
//   extend / primary_only with 2+ connected   -> first "Pantalla 1 (name) / Pantalla 2 (name)", then its modes
// No SDL here: tests/test_reslist.cpp checks it with fake display_info answers.

#include "status.hpp"

#include <algorithm>
#include <string>
#include <vector>

namespace aegis {

struct ResPlan {
    enum class Kind { NONE, SINGLE, CHOOSE, DUPLICATE };
    Kind kind = Kind::NONE;
    std::vector<int> outs;           // output indexes: the one (SINGLE), the choices (CHOOSE), the lit ones (DUPLICATE)
    std::vector<std::string> modes;  // DUPLICATE: the modes all lit screens share, in the order of the first one
};

inline ResPlan plan_resolution(const DisplayState& d) {
    ResPlan p;
    std::vector<int> conn, lit;
    for (size_t i = 0; i < d.outputs.size(); ++i) {
        const auto& o = d.outputs[i];
        if (!o.connected || o.modes.empty()) continue;
        conn.push_back(int(i));
        if (o.active) lit.push_back(int(i));
    }
    if (conn.empty()) return p;
    if (d.layout == "duplicate" && lit.size() >= 2) {
        p.kind = ResPlan::Kind::DUPLICATE;
        p.outs = lit;
        for (const auto& m : d.outputs[size_t(lit[0])].modes) {
            bool all = true;
            for (size_t k = 1; k < lit.size() && all; ++k) {
                const auto& mm = d.outputs[size_t(lit[k])].modes;
                all = std::find(mm.begin(), mm.end(), m) != mm.end();
            }
            if (all) p.modes.push_back(m);
        }
        return p;
    }
    if (conn.size() >= 2 && d.layout != "secondary_only" && (lit.size() >= 2 || d.layout == "primary_only")) {
        p.kind = ResPlan::Kind::CHOOSE;
        p.outs = conn;
        return p;
    }
    p.kind = ResPlan::Kind::SINGLE;
    if (lit.size() == 1) {
        p.outs = lit;
    } else {
        int pick = conn[0];
        for (int i : conn) if (d.outputs[size_t(i)].primary) { pick = i; break; }
        p.outs = {pick};
    }
    return p;
}

// The values of the mode list of one screen: "Automatico (recomendado...)" first, then its modes ("(nativa)" on the
// preferred one). modes_out gets the mode of each row (row 0 = "" = automatic). Returns the row in use.
inline int mode_list(const DisplayOutputItem& o, const std::vector<std::string>& modes, std::vector<std::string>* labels,
                     std::vector<std::string>* modes_out) {
    labels->clear();
    modes_out->clear();
    labels->push_back(o.preferred.empty() ? std::string("Automatico (recomendado)") : "Automatico (recomendado: " + o.preferred + ")");
    modes_out->push_back("");
    int cur = (o.preferred.empty() || o.mode == o.preferred) ? 0 : -1;
    for (const auto& m : modes) {
        labels->push_back(m + (m == o.preferred ? " (nativa)" : ""));
        modes_out->push_back(m);
        if (cur < 0 && m == o.mode) cur = int(modes_out->size()) - 1;
    }
    return cur < 0 ? 0 : cur;
}

// 1, 2... in the order aegisd lists the connected screens.
inline int screen_number(const DisplayState& d, int out) {
    int n = 1;
    for (size_t i = 0; i < d.outputs.size() && int(i) < out; ++i) if (d.outputs[i].connected) ++n;
    return n;
}

// Title of the mode list: "Resolucion de Pantalla 2 (HDMI-1)" (or "Resolucion (Duplicado)").
inline std::string mode_list_title(const DisplayState& d, const ResPlan& p, int out) {
    if (p.kind == ResPlan::Kind::DUPLICATE) return "Resolucion (Duplicado)";
    return "Resolucion de Pantalla " + std::to_string(screen_number(d, out)) + " (" + d.outputs[size_t(out)].name + ")";
}

// "Pantalla 1 (eDP-1): 1366x768" for the screen chooser.
inline std::string screen_choice_label(const DisplayState& d, int out) {
    const auto& o = d.outputs[size_t(out)];
    return "Pantalla " + std::to_string(screen_number(d, out)) + " (" + o.name + ")" + (o.active ? ": " + o.mode : std::string(": apagada"));
}

}  // namespace aegis
