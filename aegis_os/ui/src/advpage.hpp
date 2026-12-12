#pragma once
// Wave 7 (item B): the base of the new list screens (game settings, buttons, energy, network, sound, system).
// One screen = one Page. Every Page is a list of rows (Item: label + value) with a title, a short note and a hint.
// The TV keeps ONE object per page for its whole life (a late answer of the daemon never meets a deleted page).
// No SDL here: tests/test_w7_*.cpp test the logic with a fake daemon. Drawing is in advscreens.hpp.
// Every text is Spanish and goes through i18n.hpp when drawn (tests/test_i18n.py checks the table).
// Daemon commands (names are fixed in docs/handover/w7_go.md, w7c_go.md and w7d_update_github.md).

#include "backuplogic.hpp"
#include "choicelist.hpp"

#include <functional>
#include <map>
#include <string>
#include <vector>

namespace aegis {
namespace advui {

using backupui::Env;
using backupui::Item;
using backupui::Line;

// JSON text with the characters that would break a request escaped.
inline std::string esc(const std::string& s) {
    std::string o;
    for (char c : s) {
        if (c == '"' || c == '\\') { o.push_back('\\'); o.push_back(c); }
        else if (static_cast<unsigned char>(c) < 0x20) o.push_back(' ');
        else o.push_back(c);
    }
    return o;
}

inline bool reply_ok(const std::string& raw) { return detail::extract_bool(raw, "ok", false); }
inline std::string reply_error(const std::string& raw) { return detail::extract_str(raw, "error", ""); }

// What a daemon error code means, in plain words. An unknown code gets a general sentence.
inline std::string error_text(const std::string& code) {
    static const struct { const char* code; const char* text; } t[] = {
        {"not_available", "No esta disponible en este equipo"},
        {"unavailable", "No esta disponible para esta consola"},
        {"no_cpufreq", "Este equipo no deja cambiar la velocidad del procesador"},
        {"no_governor", "Este equipo no tiene ese perfil"},
        {"no_wol", "Este equipo no puede encenderse por red"},
        {"busy", "Hay otra tarea en marcha. Espera a que termine"},
        {"invalid_value", "Ese valor no se acepta"},
        {"invalid_key", "Ese ajuste no existe"},
        {"invalid_mapping", "Ese cambio de botones no se acepta"},
        {"too_many_games", "Hay demasiados juegos con ajustes propios"},
        {"no_network", "No hay conexion a internet"},
        {"failed", "No se pudo hacer"},
        {"not_saved", "Esa red ya no esta guardada"},
        {"no_wifi_interface", "Este equipo no tiene Wi-Fi"},
        {"not_found", "No se encontro"},
        {"not_removable", "Ese disco no se puede sacar"},
        {"eject_failed", "No se pudo sacar el disco"},
        {"confirm_required", "Falta confirmar"},
        {"invalid_tz", "Esa zona horaria no se acepta"},
        {"invalid_format", "Ese formato de hora no se acepta"},
    };
    for (const auto& e : t) {
        if (code == e.code) return e.text;
    }
    return "No se pudo hacer. Prueba otra vez";
}

class Page {
public:
    int foc = 0;
    bool busy = false;  // a request is out; answers that arrive later still land on this page
    virtual ~Page() = default;

    virtual std::string title() const = 0;
    virtual std::string subtitle() const { return ""; }
    virtual std::string note() const { return ""; }
    virtual std::string hint() const { return "Arriba/Abajo mover  |  Izq/Der cambiar  |  Aceptar elegir  |  Atras volver"; }
    virtual std::vector<Item> items() const = 0;
    virtual std::vector<Line> body() const { return {}; }
    virtual void open(Env&) {}
    virtual void on_step(int, Env&) {}        // left (-1) / right (+1) on the focused row
    virtual bool on_accept(Env& e) = 0;       // true = close the whole screen
    // 0.8.5: a row with 3 or more values opens a list (pop) instead of turning through them. Pages override this.
    virtual bool open_choices(Env&) { return false; }
    ChoiceList pop;
    virtual bool on_back(Env&) { return true; }  // true = close the whole screen
    virtual void tick(long long, Env&) {}
    virtual bool working() const { return false; }
    // A page that wants text from the user (a hidden network name) returns its buffer here.
    virtual std::string* text_buffer() { return nullptr; }
    virtual void moved() {}  // the focus or a value moved: a pending "are you sure?" goes away

    int item_count() const { return int(items().size()); }

    void set_focus(int i) {
        int n = item_count();
        if (n > 0) foc = std::max(0, std::min(i, n - 1));
    }

    // What the screen calls for Aceptar: the open list takes it, then a row with a list opens it, else the normal action.
    bool accept(Env& e) {
        if (pop.open) { pop.accept(); return false; }
        if (open_choices(e)) return false;
        return on_accept(e);
    }

    // Returns true when the whole screen must close.
    bool on_dir(const std::string& dir, Env& e) {
        if (pop.open) { pop.nav(dir); return false; }
        if (dir == "back") return on_back(e);
        if (dir == "up" || dir == "down" || dir == "left" || dir == "right") moved();
        int n = item_count();
        if (n <= 0) return false;
        if (foc >= n) foc = n - 1;
        if (dir == "up") foc = (foc + n - 1) % n;
        else if (dir == "down") foc = (foc + 1) % n;
        else if (dir == "left") { if (!open_choices(e)) on_step(-1, e); }
        else if (dir == "right") { if (!open_choices(e)) on_step(1, e); }
        return false;
    }

protected:
    void send(Env& e, const std::string& cmd, std::function<void(const std::string&)> after) {
        if (!e.post) {
            after(e.rpc ? e.rpc(cmd) : "");
            return;
        }
        busy = true;
        if (!e.post(cmd, [this, after](const std::string& raw) {
                busy = false;
                after(raw);
            }))
            busy = false;
    }

    static void say(Env& e, const std::string& msg) {
        if (e.toast) e.toast(msg);
    }
};

// Parses a flat JSON object of text values ({"a":"b","x":"none"}) into a map. Anything that is not text is skipped.
inline std::map<std::string, std::string> parse_flat_map(const std::string& obj) {
    std::map<std::string, std::string> m;
    size_t i = 0;
    auto read_str = [&](std::string& out) -> bool {
        if (i >= obj.size() || obj[i] != '"') return false;
        ++i;
        out.clear();
        while (i < obj.size() && obj[i] != '"') {
            if (obj[i] == '\\' && i + 1 < obj.size()) ++i;
            out.push_back(obj[i++]);
        }
        if (i >= obj.size()) return false;
        ++i;
        return true;
    };
    auto skip_ws = [&]() { while (i < obj.size() && (obj[i] == ' ' || obj[i] == '\n' || obj[i] == '\t')) ++i; };
    while (i < obj.size() && obj[i] != '{') ++i;
    if (i >= obj.size()) return m;
    ++i;
    for (;;) {
        skip_ws();
        if (i >= obj.size() || obj[i] == '}') break;
        if (obj[i] == ',') { ++i; continue; }
        std::string k, v;
        if (!read_str(k)) break;
        skip_ws();
        if (i >= obj.size() || obj[i] != ':') break;
        ++i;
        skip_ws();
        if (i < obj.size() && obj[i] == '"') {
            if (!read_str(v)) break;
            m[k] = v;
        } else {  // number, bool, object: skip to the next top-level comma
            int depth = 0;
            while (i < obj.size()) {
                char c = obj[i];
                if (c == '{' || c == '[') ++depth;
                else if (c == '}' || c == ']') { if (depth == 0) break; --depth; }
                else if (c == ',' && depth == 0) break;
                ++i;
            }
        }
    }
    return m;
}

}  // namespace advui
}  // namespace aegis
