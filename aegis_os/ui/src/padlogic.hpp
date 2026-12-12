#pragma once
// Pad screens of the TV (Settings > Connectivity and Audio > "Mandos y jugadores"): players 1 to 4, mapping of an
// unknown pad, swap A/B, and the Bluetooth state texts. This file has no SDL: the logic is tested by
// tests/test_pads.cpp. Drawing is in padscreens.hpp. Every text is Spanish and goes through i18n.hpp when drawn.
// Daemon commands used: pads_report, pad_save_mapping, pad_clear_mapping, pad_swap_ab_global, pad_swap_ab,
// set_player_order, clear_player_order (see docs/handover/w3_ui.md).
// The daemon also has swap_players; the TV does not use it: it saves the whole order with set_player_order (GUIDs).
// Calls go through Env::post (background lane, "Guardando...") so the drawing thread never waits for the daemon (M-3).

#include "status.hpp"

#include <functional>
#include <string>
#include <vector>

namespace aegis {
namespace padui {

struct PadRow {
    int index = 0;
    std::string name;
    std::string guid;
    bool virt = false;  // a phone pad
    int player = 0;     // 1..4 as of the next game, 0 = none
    bool known = true;
    bool custom = false;
    bool swap_ab = false;
    int own_swap = -1;  // -1 follows the global switch, 0 off, 1 on
};

struct Report {
    bool ok = false;
    std::string error;
    std::vector<PadRow> pads;
    std::string order[4];
    bool swap_ab = false;
};

inline Report parse_report(const std::string& json) {
    Report r;
    r.ok = detail::extract_bool(json, "ok", false);
    r.error = detail::extract_str(json, "error", "");
    std::string obj = detail::extract_slice(json, "pads", '{', '}');
    if (obj.empty()) return r;
    for (const auto& o : detail::split_objects(detail::extract_slice(obj, "pads", '[', ']'))) {
        PadRow p;
        p.index = int(detail::extract_int(o, "index", 0));
        p.name = detail::extract_str(o, "name", "");
        p.guid = detail::extract_str(o, "guid", "");
        p.virt = detail::extract_bool(o, "virtual", false);
        p.player = int(detail::extract_int(o, "player", 0));
        p.known = detail::extract_bool(o, "known", true);
        p.custom = detail::extract_bool(o, "custom", false);
        p.swap_ab = detail::extract_bool(o, "swap_ab", false);
        if (o.find("\"own_swap\"") != std::string::npos) p.own_swap = detail::extract_bool(o, "own_swap", false) ? 1 : 0;
        r.pads.push_back(p);
    }
    size_t tail_at = obj.find("\"order\"");
    if (tail_at != std::string::npos) {
        std::string tail = obj.substr(tail_at);
        auto ord = detail::split_strings(detail::extract_slice(tail, "order", '[', ']'));
        for (size_t i = 0; i < ord.size() && i < 4; ++i) r.order[i] = ord[i];
        r.swap_ab = detail::extract_bool(tail, "swap_ab", false);
    }
    return r;
}

inline std::string esc(const std::string& s) {
    std::string o;
    for (char c : s) {
        if (c == '"' || c == '\\') { o.push_back('\\'); o.push_back(c); }
        else if (static_cast<unsigned char>(c) < 0x20) o.push_back(' ');
        else o.push_back(c);
    }
    return o;
}

// ---- Mapping wizard ------------------------------------------------------------------------------------------
enum class StepKind { BUTTON, DPAD, TRIGGER, STICK };
struct WizStep {
    const char* field;     // SDL mapping field
    const char* label;     // Spanish text shown to the user (also an i18n key)
    StepKind kind;
    bool optional;         // may be skipped (after 6 s without a press)
};

inline const std::vector<WizStep>& wiz_steps() {
    static const std::vector<WizStep> s = {
        {"a", "Boton de abajo (A)", StepKind::BUTTON, false},
        {"b", "Boton de la derecha (B)", StepKind::BUTTON, false},
        {"x", "Boton de la izquierda (X)", StepKind::BUTTON, false},
        {"y", "Boton de arriba (Y)", StepKind::BUTTON, false},
        {"start", "Start (menu)", StepKind::BUTTON, false},
        {"back", "Select (atras)", StepKind::BUTTON, true},
        {"leftshoulder", "Gatillo superior izquierdo (LB)", StepKind::BUTTON, true},
        {"rightshoulder", "Gatillo superior derecho (RB)", StepKind::BUTTON, true},
        {"lefttrigger", "Gatillo inferior izquierdo (LT)", StepKind::TRIGGER, true},
        {"righttrigger", "Gatillo inferior derecho (RT)", StepKind::TRIGGER, true},
        {"dpup", "Cruceta arriba", StepKind::DPAD, true},
        {"dpdown", "Cruceta abajo", StepKind::DPAD, true},
        {"dpleft", "Cruceta izquierda", StepKind::DPAD, true},
        {"dpright", "Cruceta derecha", StepKind::DPAD, true},
        {"leftx", "Palanca izquierda: muevela a la derecha", StepKind::STICK, true},
        {"lefty", "Palanca izquierda: muevela hacia abajo", StepKind::STICK, true},
    };
    return s;
}

struct Raw {
    enum Kind { BUTTON, HAT, AXIS } kind = BUTTON;
    int index = 0;      // button number, hat number or axis number
    int value = 0;      // hat mask or axis value
    std::string guid;   // lowercase SDL GUID of the pad that sent it ("" if unknown)
    std::string name;
    long long ms = 0;
};

// The SDL mapping value for an input at a step, or "" when this input does not fit the step.
inline std::string encode_input(const WizStep& st, const Raw& r) {
    auto axis_ok = [&]() { return r.index >= 0 && r.index <= 9 && (r.value > 16000 || r.value < -16000); };
    switch (st.kind) {
        case StepKind::BUTTON:
            if (r.kind == Raw::BUTTON && r.index >= 0 && r.index <= 99) return "b" + std::to_string(r.index);
            return "";
        case StepKind::DPAD:
            if (r.kind == Raw::BUTTON && r.index >= 0 && r.index <= 99) return "b" + std::to_string(r.index);
            if (r.kind == Raw::HAT && r.index >= 0 && r.index <= 9 && (r.value == 1 || r.value == 2 || r.value == 4 || r.value == 8))
                return "h" + std::to_string(r.index) + "." + std::to_string(r.value);
            if (r.kind == Raw::AXIS && axis_ok()) return std::string(r.value > 0 ? "+a" : "-a") + std::to_string(r.index);
            return "";
        case StepKind::TRIGGER:
            if (r.kind == Raw::BUTTON && r.index >= 0 && r.index <= 99) return "b" + std::to_string(r.index);
            if (r.kind == Raw::AXIS && axis_ok()) return std::string(r.value > 0 ? "+a" : "-a") + std::to_string(r.index);
            return "";
        case StepKind::STICK:
            // Both steps ask to push to the positive side (right, down). A negative value means an inverted axis: "~".
            if (r.kind == Raw::AXIS && axis_ok()) return "a" + std::to_string(r.index) + (r.value < 0 ? "~" : "");
            return "";
    }
    return "";
}

// "a:b0,b:b1,..." from the captured values (one per step, "" = skipped).
inline std::string build_mapping(const std::vector<std::string>& got) {
    std::string out;
    const auto& steps = wiz_steps();
    for (size_t i = 0; i < steps.size() && i < got.size(); ++i) {
        if (got[i].empty()) continue;
        if (!out.empty()) out += ",";
        out += std::string(steps[i].field) + ":" + got[i];
    }
    return out;
}

// ---- Bluetooth texts, by the stable code of the daemon (bt.op.code) -----------------------------------------
struct BtText {
    const char* code;
    int level;  // 0 good, 1 working, 2 failed
    const char* head;
    const char* advice;
};

inline const BtText* bt_text(const std::string& code) {
    static const BtText t[] = {
        {"bt_searching", 1, "Buscando dispositivos...", "Pon el mando en modo de emparejar. Espera unos segundos."},
        {"bt_found", 0, "Dispositivo encontrado", "Elige el mando de la lista y pulsa aceptar."},
        {"bt_pairing", 1, "Emparejando...", "No apagues el mando."},
        {"bt_paired", 0, "Emparejado", "Ahora se conecta solo."},
        {"bt_connecting", 1, "Conectando...", "Espera unos segundos."},
        {"bt_connected", 0, "Conectado", "Listo. Ya puedes jugar."},
        {"bt_failed_no_adapter", 2, "Fallo: no hay Bluetooth", "Enchufa un adaptador USB Bluetooth o usa un mando con cable."},
        {"bt_failed_rejected", 2, "Fallo: el mando dijo que no", "Ponlo de nuevo en modo de emparejar y prueba otra vez."},
        {"bt_failed_timeout", 2, "Fallo: tardo demasiado", "Acerca el mando, cargalo y prueba otra vez."},
        {"bt_failed_not_found", 2, "Fallo: no se encontro el mando", "Ponlo en modo de emparejar y pulsa Buscar."},
        {"bt_failed_invalid_mac", 2, "Fallo: direccion no valida", "Busca de nuevo y elige el mando de la lista."},
        {"bt_failed_other", 2, "Fallo: algo salio mal", "Apaga y enciende el mando y prueba otra vez."},
    };
    for (const auto& e : t) {
        if (code == e.code) return &e;
    }
    if (code.rfind("bt_failed", 0) == 0) return &t[11];
    return nullptr;  // bt_idle or unknown: show nothing
}

// ---- The screen -----------------------------------------------------------------------------------------------
struct Env {
    std::function<std::string(const std::string&)> rpc;  // sends one JSON line to the daemon, returns the answer
    std::function<void(const std::string&)> toast;
    // Optional. Sends in the background; the callback runs later on the main thread with the answer ("" = no
    // answer). Returns false when the same request is already running. When empty, rpc is used and waits.
    std::function<bool(const std::string&, std::function<void(const std::string&)>)> post;
    std::function<void(const std::string&)> busy_toast;  // a message that stays until the answer replaces it
};

struct Item {
    std::string label;
    std::string value;
    bool dim = false;
    bool grabbed = false;
};

class Ctl {
public:
    enum class View { MENU, PLAYERS, PADS, PADOPT, WIZARD };

    View view = View::MENU;
    int foc = 0;
    bool grab = false;
    Report rep;
    int pad_sel = -1;  // index in rep.pads of the pad being edited
    // wizard
    size_t wstep = 0;
    std::vector<std::string> got;
    long long wdeadline = 0;
    long long wlast = 0;
    std::string wnote;

    struct Slot {
        bool used = false;
        bool virt = false;
        std::string name, guid;
    };
    Slot slots[4];

    void open(Env& e) {
        view = View::MENU;
        foc = 0;
        grab = false;
        refresh(e);
    }

    bool capturing() const { return view == View::WIZARD; }

    bool busy = false;  // a background call is running: new accepts are ignored

    void refresh(Env& e) {
        const char* cmd = R"({"cmd":"pads_report"})";
        if (e.post) {
            send(e, cmd, nullptr, "Leyendo mandos...", "No se pudo leer los mandos", "");  // "" clears the busy message
            return;
        }
        std::string raw = e.rpc ? e.rpc(cmd) : "";
        Report r = parse_report(raw);
        if (!r.ok && r.pads.empty() && e.toast && raw.empty()) e.toast("No se pudo leer los mandos");
        absorb(r);
    }

    // A second line under the subtitle (drawn by padscreens.hpp).
    std::string note() const {
        return view == View::PLAYERS ? "Solo guarda los mandos que ves ahora" : "";
    }

    // Spanish title and hint of the current view.
    std::string title() const {
        switch (view) {
            case View::MENU: return "Mandos y jugadores";
            case View::PLAYERS: return "Jugadores 1 a 4";
            case View::PADS: return "Mapear mandos";
            case View::PADOPT: return "Mando seleccionado";
            case View::WIZARD: return "Mapear mando";
        }
        return "";
    }
    std::string hint() const {
        switch (view) {
            case View::MENU: return "Arriba/Abajo mover  |  Aceptar elegir  |  Atras cerrar";
            case View::PLAYERS: return grab ? "Arriba/Abajo mover el mando  |  Aceptar soltar  |  Atras cancelar"
                                            : "Aceptar para coger un mando  |  Atras volver";
            case View::PADS: return "Aceptar elegir  |  Atras volver";
            case View::PADOPT: return "Aceptar elegir  |  Atras volver";
            case View::WIZARD: return "Pulsa en el mando. Esc (teclado) cancela, Enter salta.";
        }
        return "";
    }
    std::string subtitle() const {
        if (view == View::PADOPT && pad_sel >= 0 && pad_sel < int(rep.pads.size())) return rep.pads[pad_sel].name;
        if (view == View::WIZARD && pad_sel >= 0 && pad_sel < int(rep.pads.size())) return rep.pads[pad_sel].name;
        if (view == View::PLAYERS) return "Cambia quien es el jugador 1, 2, 3 y 4 en los juegos.";
        if (view == View::MENU) return "Los cambios valen desde el proximo juego que abras.";
        return "";
    }

    std::vector<Item> items() const {
        std::vector<Item> v;
        switch (view) {
            case View::MENU:
                v.push_back({"Jugadores 1 a 4", "", false, false});
                v.push_back({"Mapear mandos", std::to_string(physical().size()) + " mandos", false, false});
                v.push_back({"Intercambiar A/B en todos", rep.swap_ab ? "SI" : "NO", false, false});
                v.push_back({"Volver", "", false, false});
                break;
            case View::PLAYERS: {
                static const char* const kNames[4] = {"Jugador 1", "Jugador 2", "Jugador 3", "Jugador 4"};
                for (int i = 0; i < 4; ++i) {
                    Item it;
                    it.label = kNames[i];
                    if (!slots[i].used) it.value = "Libre";
                    else if (slots[i].virt) { it.value = "Celular (fijo)"; it.dim = true; }
                    else if (slots[i].guid.empty()) { it.value = slots[i].name; it.dim = true; }
                    else it.value = slots[i].name;
                    it.grabbed = grab && foc == i;
                    v.push_back(it);
                }
                v.push_back({"Guardar orden", "", false, false});
                v.push_back({"Orden automatico", "", false, false});
                v.push_back({"Volver", "", false, false});
                break;
            }
            case View::PADS: {
                for (int i : physical()) {
                    const PadRow& p = rep.pads[i];
                    v.push_back({p.name, p.custom ? "Mapeo propio" : (p.known ? "Conocido" : "Desconocido"), false, false});
                }
                if (physical().empty()) v.push_back({"No hay mandos conectados", "", true, false});
                v.push_back({"Volver", "", false, false});
                break;
            }
            case View::PADOPT: {
                const PadRow* p = cur_pad();
                v.push_back({"Mapear este mando", p && !p->known ? "Hace falta" : "", false, false});
                v.push_back({"Intercambiar A/B en este mando", !p ? "" : (p->own_swap < 0 ? "Igual que todos" : (p->own_swap ? "SI" : "NO")), false, false});
                v.push_back({"Olvidar mapeo propio", p && p->custom ? "Hay uno" : "No hay", !(p && p->custom), false});
                v.push_back({"Volver", "", false, false});
                break;
            }
            case View::WIZARD: break;
        }
        return v;
    }

    int item_count() const { return int(items().size()); }

    void set_focus(int i) {
        int n = item_count();
        if (n > 0) foc = std::max(0, std::min(i, n - 1));
    }

    // Returns true when the whole screen must close.
    bool on_dir(const std::string& dir, Env& e) {
        if (view == View::WIZARD) {
            if (dir == "back") { cancel_wizard(e, false); }
            return false;
        }
        if (dir == "back") {
            if (grab) { grab = false; refresh(e); return false; }
            if (view == View::MENU) return true;
            view = (view == View::PADOPT) ? View::PADS : View::MENU;
            foc = 0;
            return false;
        }
        int n = item_count();
        if (n <= 0) return false;
        if (dir == "up" || dir == "down") {
            int d = (dir == "up") ? -1 : 1;
            if (grab && view == View::PLAYERS && foc < 4) {
                int to = foc + d;
                if (to >= 0 && to < 4 && movable_slot(to)) {
                    std::swap(slots[foc], slots[to]);
                    foc = to;
                }
                return false;
            }
            foc = (foc + d + n) % n;
        }
        return false;
    }

    bool on_accept(Env& e) {
        if (busy && view != View::WIZARD) return false;  // wait for the answer of the call in progress
        switch (view) {
            case View::MENU:
                if (foc == 0) { build_slots(); view = View::PLAYERS; foc = 0; grab = false; }
                else if (foc == 1) { view = View::PADS; foc = 0; }
                else if (foc == 2) {
                    send(e, std::string("{\"cmd\":\"pad_swap_ab_global\",\"enabled\":") + (rep.swap_ab ? "false" : "true") + "}", nullptr);
                } else return true;
                return false;
            case View::PLAYERS:
                if (foc < 4) {
                    if (grab) { grab = false; return false; }
                    if (slots[foc].used && movable_slot(foc)) grab = true;
                    else if (e.toast) e.toast("Este jugador no se puede mover");
                } else if (foc == 4) {
                    std::string g = "[";
                    for (int i = 0; i < 4; ++i) {
                        if (i) g += ",";
                        g += "\"" + ((slots[i].used && !slots[i].virt) ? esc(slots[i].guid) : std::string()) + "\"";
                    }
                    g += "]";
                    send(e, "{\"cmd\":\"set_player_order\",\"guids\":" + g + "}", [this, &e](bool ok) {
                        if (ok) { if (e.toast) e.toast("Orden guardado"); build_slots(); }
                    });
                } else if (foc == 5) {
                    send(e, R"({"cmd":"clear_player_order"})", [this, &e](bool ok) {
                        if (ok) { if (e.toast) e.toast("Orden automatico"); build_slots(); }
                    });
                } else { view = View::MENU; foc = 0; grab = false; }
                return false;
            case View::PADS: {
                auto ph = physical();
                if (foc >= 0 && foc < int(ph.size())) { pad_sel = ph[foc]; view = View::PADOPT; foc = 0; }
                else { view = View::MENU; foc = 0; }
                return false;
            }
            case View::PADOPT: {
                const PadRow* p = cur_pad();
                if (!p) { view = View::PADS; foc = 0; return false; }
                if (foc == 0) {
                    if (p->guid.empty()) { if (e.toast) e.toast("Este mando no tiene identificador: no se puede mapear"); }
                    else start_wizard();
                } else if (foc == 1) {
                    if (p->guid.empty()) { if (e.toast) e.toast("Este mando no tiene identificador"); return false; }
                    std::string val = p->own_swap < 0 ? "true" : (p->own_swap == 1 ? "false" : "null");
                    send(e, "{\"cmd\":\"pad_swap_ab\",\"guid\":\"" + esc(p->guid) + "\",\"enabled\":" + val + "}", nullptr);
                } else if (foc == 2) {
                    if (p->custom) {
                        send(e, "{\"cmd\":\"pad_clear_mapping\",\"guid\":\"" + esc(p->guid) + "\"}", [&e](bool ok) {
                            if (ok && e.toast) e.toast("Mapeo propio olvidado");
                        });
                    }
                } else { view = View::PADS; foc = 0; }
                return false;
            }
            case View::WIZARD:
                if (wiz_steps()[wstep].optional) { got[wstep].clear(); advance(0, e); }  // keyboard Enter
                return false;
        }
        return false;
    }

    // A raw pad event while the wizard is open. Returns true when it was used.
    bool on_raw(const Raw& r, Env& e) {
        if (view != View::WIZARD) return false;
        const PadRow* p = cur_pad();
        if (!p) return true;
        if (!p->guid.empty() ? (r.guid != p->guid) : (r.name != p->name)) return true;  // another pad: ignore
        if (r.ms - wlast < 300) return true;  // one press = one answer
        const auto& steps = wiz_steps();
        std::string v = encode_input(steps[wstep], r);
        if (v.empty()) return true;
        for (size_t i = 0; i < got.size(); ++i) {
            if (!got[i].empty() && got[i] == v && i != wstep) {
                wnote = "Ese boton ya se uso. Prueba otro.";
                wlast = r.ms;
                return true;
            }
        }
        got[wstep] = v;
        wnote.clear();
        wlast = r.ms;
        advance(r.ms, e);
        return true;
    }

    // Called every frame: the wizard skips an optional step after 6 s and gives up after 20 s on a needed one.
    void tick(long long now_ms, Env& e) {
        if (view != View::WIZARD) return;
        if (wdeadline == 0) wdeadline = now_ms + budget();
        if (now_ms < wdeadline) return;
        if (wiz_steps()[wstep].optional) { wlast = now_ms; advance(now_ms, e); }
        else cancel_wizard(e, true);
    }

    long long wiz_seconds_left(long long now_ms) const {
        return wdeadline > now_ms ? (wdeadline - now_ms + 999) / 1000 : 0;
    }

private:
    long long budget() const { return wiz_steps()[wstep].optional ? 6000 : 20000; }

    std::vector<int> physical() const {
        std::vector<int> v;
        for (size_t i = 0; i < rep.pads.size(); ++i) if (!rep.pads[i].virt) v.push_back(int(i));
        return v;
    }
public:
    int physical_count() const { return int(physical().size()); }
    // Wave 5 (first-start guide): physical pads that need a mapping (not known and no own mapping yet).
    int unknown_count() const {
        int n = 0;
        for (int i : physical()) if (!rep.pads[i].known && !rep.pads[i].custom) ++n;
        return n;
    }
    // Opens the mapping list (the pads, not the menu) so the guide can lead straight to the pad that needs it.
    void open_pad_list(Env& e) {
        open(e);
        view = View::PADS;
        foc = 0;
    }
private:
    const PadRow* cur_pad() const {
        return (pad_sel >= 0 && pad_sel < int(rep.pads.size())) ? &rep.pads[pad_sel] : nullptr;
    }
    bool movable_slot(int i) const {
        const Slot& s = slots[i];
        return !s.used || (!s.virt && !s.guid.empty());
    }

    void absorb(const Report& r) {
        std::string keep_guid;
        if (const PadRow* p = cur_pad()) keep_guid = p->guid;
        rep = r;
        pad_sel = -1;
        if (!keep_guid.empty()) {
            for (size_t i = 0; i < rep.pads.size(); ++i) if (rep.pads[i].guid == keep_guid) pad_sel = int(i);
        }
        build_slots();
    }

    void build_slots() {
        for (auto& s : slots) s = Slot{};
        for (const auto& p : rep.pads) {
            if (p.player >= 1 && p.player <= 4) {
                Slot& s = slots[p.player - 1];
                s.used = true; s.virt = p.virt; s.name = p.name; s.guid = p.guid;
            }
        }
    }

    // Takes the answer of a command that carries the new pads report. True when the daemon said ok.
    bool take_answer(Env& e, const std::string& raw, const char* fail) {
        bool ok = detail::extract_bool(raw, "ok", false);
        Report r = parse_report(raw);
        if (!r.pads.empty() || r.ok) absorb(r);
        if (!ok && e.toast) {
            std::string why = detail::extract_str(raw, "error", "");
            // The reason (daemon text) is added only to the save failure: "No se pudo guardar: " is an i18n prefix.
            const bool saving = std::string(fail) == "No se pudo guardar";
            e.toast(why.empty() || !saving ? std::string(fail) : "No se pudo guardar: " + why);
        }
        return ok;
    }

    // Sends a command. With Env::post it runs in the background ("Guardando..."), so drawing never waits for the
    // daemon (M-3); `after(ok)` runs on the main thread when the answer is in. Without post (tests) it waits.
    void send(Env& e, const std::string& cmd, std::function<void(bool)> after, const char* busy_msg = "Guardando...",
              const char* fail = "No se pudo guardar", const char* ok_msg = "Guardado") {
        if (!e.post) {
            bool ok = take_answer(e, e.rpc ? e.rpc(cmd) : "", fail);
            if (after) after(ok);
            return;
        }
        busy = true;
        if (e.busy_toast) e.busy_toast(busy_msg);
        bool queued = e.post(cmd, [this, &e, after, fail, ok_msg](const std::string& raw) {
            busy = false;
            bool ok = take_answer(e, raw, fail);
            if (ok && ok_msg && e.toast) e.toast(ok_msg);  // replaces "Guardando..."; `after` may show a better text
            if (after) after(ok);
        });
        if (!queued) busy = false;
    }

    void start_wizard() {
        view = View::WIZARD;
        wstep = 0;
        got.assign(wiz_steps().size(), "");
        wdeadline = 0;
        wlast = 0;
        wnote.clear();
    }

    void advance(long long /*now_ms*/, Env& e) {
        ++wstep;
        wdeadline = 0;  // the next tick sets the time limit of the new step
        if (wstep >= wiz_steps().size()) { wstep = wiz_steps().size() - 1; finish(e); }
    }

    void finish(Env& e) {
        const PadRow* p = cur_pad();
        int n = 0;
        for (const auto& g : got) if (!g.empty()) ++n;
        view = View::PADOPT;
        foc = 0;
        if (!p || n < 4) { if (e.toast) e.toast("Faltan botones: el mapeo no se guardo"); return; }
        std::string cmd = "{\"cmd\":\"pad_save_mapping\",\"guid\":\"" + esc(p->guid) + "\",\"name\":\"" + esc(p->name) +
                          "\",\"mapping\":\"" + esc(build_mapping(got)) + "\"}";
        send(e, cmd, [&e](bool ok) {
            if (ok && e.toast) e.toast("Mapeo guardado. Vale desde el proximo juego.");
        });
    }

    void cancel_wizard(Env& e, bool timeout) {
        view = View::PADOPT;
        foc = 0;
        if (e.toast) e.toast(timeout ? "Mapeo cancelado: no pulsaste nada" : "Mapeo cancelado");
    }
};

}  // namespace padui
}  // namespace aegis
