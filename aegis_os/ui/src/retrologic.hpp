#pragma once
// Wave 7 (item B): "Ajustes de este juego" and "Controles de este juego" (also for a console and for all games).
// Two pages, one pad, no typing:
//   GamePrefsPage  video / save settings by layers (retro_caps, retro_prefs_get, retro_pref_set, retro_prefs_reset)
//   RemapPage      button remap by layers (retro_prefs_get, remap_save, remap_clear), player 1
// The first row is the "Aplicar a" bar: This game | This console | All games (left / right). Every row shows its value
// and where the value comes from (Game, Console, All, Normal). Left / right changes a row; the first choice of a
// row is "Normal" = take the value of the layer above (the setting is erased in this layer).
// Texts: Spanish, translated at draw time (i18n.hpp). A row value may carry "\t" + origin: the screen draws the
// origin small and muted next to the value.

#include "advpage.hpp"

namespace aegis {
namespace advui {

struct ScopeBar {
    std::vector<std::string> scopes;  // "game", "system", "global" (the narrowest first)
    int cur = 0;

    void setup(const std::string& sys, const std::string& file) {
        scopes.clear();
        if (!file.empty() && !sys.empty()) scopes.push_back("game");
        if (!sys.empty()) scopes.push_back("system");
        scopes.push_back("global");
        cur = 0;
    }
    bool present() const { return scopes.size() > 1; }
    const std::string& scope() const { return scopes[size_t(cur)]; }
    void step(int d) {
        int n = int(scopes.size());
        cur = ((cur + d) % n + n) % n;
    }
    static std::string name_of(const std::string& s) {
        if (s == "game") return "Este juego";
        if (s == "system") return "Esta consola";
        return "Todos los juegos";
    }
    std::string label() const { return name_of(scope()); }
    std::string note() const {
        const std::string& s = scope();
        if (s == "game") return "Lo que cambies vale solo para este juego.";
        if (s == "system") return "Lo que cambies vale para todos los juegos de esta consola.";
        return "Lo que cambies vale para todos los juegos.";
    }
    // The request fields of the current layer: ,"scope":"..","system":"..","file":".."
    std::string fields(const std::string& sys, const std::string& file) const {
        std::string f = ",\"scope\":\"" + scope() + "\"";
        if (scope() != "global") f += ",\"system\":\"" + esc(sys) + "\"";
        if (scope() == "game") f += ",\"file\":\"" + esc(file) + "\"";
        return f;
    }
};

inline std::string origin_label(const std::string& source) {
    if (source == "game") return "Juego";
    if (source == "system") return "Consola";
    if (source == "global") return "Todos";
    return "Normal";
}

// ---------------------------------------------------------------------------------------------------------------
struct Cap {
    std::string key, kind, def, warn;
    std::vector<std::string> values, scopes;
    bool allows(const std::string& scope) const {
        if (scopes.empty()) return true;
        for (const auto& s : scopes) {
            if (s == scope) return true;
        }
        return false;
    }
};

struct Eff {
    std::string value, source;
};

inline std::vector<Cap> parse_caps(const std::string& raw) {
    std::vector<Cap> out;
    for (const auto& o : detail::split_objects(detail::extract_slice(raw, "caps", '[', ']'))) {
        Cap c;
        c.key = detail::extract_str(o, "key", "");
        c.kind = detail::extract_str(o, "kind", "enum");
        c.def = detail::extract_str(o, "default", "");
        c.warn = detail::extract_str(o, "warn", "");
        c.values = detail::split_strings(detail::extract_slice(o, "values", '[', ']'));
        c.scopes = detail::split_strings(detail::extract_slice(o, "scopes", '[', ']'));
        if (c.kind == "bool" && c.values.empty()) c.values = {"false", "true"};
        if (!c.key.empty() && !c.values.empty()) out.push_back(c);
    }
    return out;
}

inline std::string key_label(const std::string& key) {
    static const struct { const char* key; const char* text; } t[] = {
        {"aspect", "Forma de la imagen"},
        {"integer_scale", "Pixeles nitidos (escala entera)"},
        {"rewind", "Rebobinar"},
        {"autosave_state", "Guardar y seguir donde quedaste"},
        {"vsync", "Sincronia de video"},
        {"frame_delay", "Retardo de cuadro"},
        {"frameskip", "Saltar cuadros"},
        {"smooth", "Imagen suave"},
        {"show_fps", "Mostrar cuadros por segundo"},
        {"runahead", "Menos retardo del mando"},
        {"shader", "Filtro de pantalla"},
    };
    for (const auto& e : t) {
        if (key == e.key) return e.text;
    }
    return key;
}

inline std::string value_label(const std::string& key, const std::string& v) {
    if (v == "true") return "SI";
    if (v == "false") return "NO";
    if (key == "aspect") {
        if (v == "core") return "Del juego";
        if (v == "4_3") return "4:3";
        if (v == "16_9") return "16:9";
        if (v == "full") return "Pantalla completa";
    } else if (key == "vsync") {
        if (v == "auto") return "Automatico";
        if (v == "on") return "Si";
        if (v == "off") return "No";
    } else if (key == "frameskip") {
        if (v == "auto") return "Automatico";
        if (v == "off") return "No";
    } else if (key == "runahead") {
        if (v == "0") return "No";
        if (v == "1") return "1 cuadro";
        if (v == "2") return "2 cuadros";
    } else if (key == "frame_delay") {
        return v + " ms";
    } else if (key == "shader") {
        if (v == "none") return "Ninguno";
    }
    return v;
}

class GamePrefsPage : public Page {
public:
    ScopeBar bar;
    std::string sys, file, name;
    std::vector<Cap> caps;
    std::map<std::string, std::string> layer[3];  // 0 game, 1 system, 2 global
    std::map<std::string, Eff> eff;
    bool loaded = false, failed = false;

    // sys / file empty: "all games" (Settings > Arcade). Otherwise the game card of this game.
    void start(Env& e, const std::string& system_key, const std::string& file_name, const std::string& game_name) {
        sys = system_key;
        file = file_name;
        name = game_name;
        bar.setup(sys, file);
        caps.clear();
        for (auto& l : layer) l.clear();
        eff.clear();
        loaded = failed = false;
        foc = 0;
        std::string cmd = std::string("{\"cmd\":\"retro_caps\"") + (sys.empty() ? "" : ",\"system\":\"" + esc(sys) + "\"") + "}";
        send(e, cmd, [this, &e](const std::string& raw) {
            if (!reply_ok(raw)) { failed = true; say(e, error_text(reply_error(raw))); return; }
            caps = parse_caps(raw);
            std::string get = "{\"cmd\":\"retro_prefs_get\"";
            if (!sys.empty()) get += ",\"system\":\"" + esc(sys) + "\"";
            if (!file.empty()) get += ",\"file\":\"" + esc(file) + "\"";
            send(e, get + "}", [this, &e](const std::string& raw2) {
                if (!reply_ok(raw2)) { failed = true; say(e, error_text(reply_error(raw2))); return; }
                take(raw2);
                loaded = true;
            });
        });
    }

    void take(const std::string& raw) {
        std::string pr = detail::extract_slice(raw, "prefs", '{', '}');
        if (pr.empty()) return;
        layer[2] = parse_flat_map(detail::extract_slice(pr, "global", '{', '}'));
        layer[1] = parse_flat_map(detail::extract_slice(pr, "system", '{', '}'));
        layer[0] = parse_flat_map(detail::extract_slice(pr, "game", '{', '}'));
        eff.clear();
        std::string ef = detail::extract_slice(pr, "effective", '{', '}');
        for (const auto& c : caps) {
            std::string o = detail::extract_slice(ef, c.key, '{', '}');
            if (o.empty()) continue;
            eff[c.key] = {detail::extract_str(o, "value", c.def), detail::extract_str(o, "source", "default")};
        }
    }

    std::string title() const override { return file.empty() ? "Ajustes de todos los juegos" : "Ajustes de este juego"; }
    std::string subtitle() const override { return file.empty() ? "" : name; }
    std::string note() const override {
        if (!loaded) return failed ? "No se pudieron leer los ajustes." : "Leyendo los ajustes...";
        const Cap* c = cap_at(foc);
        if (c && c->warn == "heavy") return "En esta consola gasta velocidad: puede ir a tirones.";
        return bar.note();
    }

    std::vector<Item> items() const override {
        std::vector<Item> v;
        if (bar.present()) v.push_back({"Aplicar a", bar.label(), false});
        for (const Cap* c : visible()) {
            auto it = eff.find(c->key);
            std::string val = it == eff.end() ? c->def : it->second.value;
            std::string src = it == eff.end() ? "default" : it->second.source;
            v.push_back({key_label(c->key), value_label(c->key, val) + "\t" + origin_label(src), false});
        }
        v.push_back({"Borrar los cambios de este nivel", confirm_reset ? "SEGURO? ACEPTAR OTRA VEZ" : "", !loaded});
        v.push_back({"Volver", "", false});
        return v;
    }

    void on_step(int d, Env& e) override { act(d, e); }
    void moved() override { confirm_reset = false; }

    // 0.8.5: every setting row (Normal + 2 or more values) and the "Aplicar a" row (3 layers) open a list.
    bool open_choices(Env& e) override {
        if (bar.present() && foc == 0) {
            if (bar.scopes.size() < 3) return false;
            std::vector<std::string> l;
            for (const auto& s : bar.scopes) l.push_back(ScopeBar::name_of(s));
            pop.show("Aplicar a", l, bar.cur, [this](int i) { bar.cur = i; });
            return true;
        }
        const Cap* c = cap_at(foc);
        if (!c || !loaded || busy) return false;
        std::vector<std::string> l{"Normal"};
        for (const auto& v : c->values) l.push_back(value_label(c->key, v));
        const auto& lay = layer[layer_index()];
        auto cur = lay.find(c->key);
        int ci = 0;
        if (cur != lay.end()) {
            for (size_t i = 0; i < c->values.size(); ++i) {
                if (c->values[i] == cur->second) { ci = int(i) + 1; break; }
            }
        }
        const Cap cap = *c;
        pop.show(key_label(c->key), l, ci, [this, &e, cap](int i) { set_choice(cap, i, e); });
        return true;
    }

    bool on_accept(Env& e) override {
        int n = item_count();
        if (foc == n - 1) return true;  // Volver
        if (foc == n - 2) {
            // Review M-5: erasing a layer asks twice (any move of the focus takes the question back).
            if (!confirm_reset) { confirm_reset = true; say(e, "Aceptar otra vez para borrar los cambios de este nivel"); return false; }
            confirm_reset = false;
            reset_layer(e);
            return false;
        }
        act(1, e);
        return false;
    }

private:
    bool confirm_reset = false;
    int bar_rows() const { return bar.present() ? 1 : 0; }

    std::vector<const Cap*> visible() const {
        std::vector<const Cap*> v;
        for (const auto& c : caps) {
            if (c.allows(bar.scope())) v.push_back(&c);
        }
        return v;
    }

    const Cap* cap_at(int row) const {
        int i = row - bar_rows();
        auto v = visible();
        return (i >= 0 && i < int(v.size())) ? v[size_t(i)] : nullptr;
    }

    int layer_index() const { return bar.scope() == "game" ? 0 : bar.scope() == "system" ? 1 : 2; }

    void act(int d, Env& e) {
        if (bar.present() && foc == 0) { bar.step(d); return; }
        const Cap* c = cap_at(foc);
        if (!c || !loaded || busy) return;
        // choices: 0 = Normal (erase in this layer), then the allowed values
        const auto& lay = layer[layer_index()];
        auto cur = lay.find(c->key);
        int idx = 0;
        if (cur != lay.end()) {
            for (size_t i = 0; i < c->values.size(); ++i) {
                if (c->values[i] == cur->second) { idx = int(i) + 1; break; }
            }
        }
        int n = int(c->values.size()) + 1;
        idx = ((idx + d) % n + n) % n;
        set_choice(*c, idx, e);
    }

    // idx: 0 = Normal (erase in this layer), then the allowed values.
    void set_choice(const Cap& cc, int idx, Env& e) {
        const Cap* c = &cc;
        std::string val;
        if (idx == 0) val = "null";
        else if (c->kind == "bool") val = c->values[size_t(idx - 1)] == "true" ? "true" : "false";
        else val = "\"" + esc(c->values[size_t(idx - 1)]) + "\"";
        std::string cmd = "{\"cmd\":\"retro_pref_set\"" + bar.fields(sys, file) + ",\"key\":\"" + esc(c->key) + "\",\"value\":" + val + "}";
        send(e, cmd, [this, &e](const std::string& raw) { after(raw, e); });
    }

    void reset_layer(Env& e) {
        if (!loaded || busy) return;
        std::string cmd = "{\"cmd\":\"retro_prefs_reset\"" + bar.fields(sys, file) + "}";
        send(e, cmd, [this, &e](const std::string& raw) {
            after(raw, e);
            if (reply_ok(raw)) say(e, "Cambios borrados");
        });
    }

    void after(const std::string& raw, Env& e) {
        if (raw.empty()) { say(e, "El sistema no responde"); return; }
        if (!reply_ok(raw)) { say(e, error_text(reply_error(raw))); return; }
        take(raw);
    }
};

// ---------------------------------------------------------------------------------------------------------------
inline const char* const* remap_buttons() {
    static const char* const b[16] = {"b", "a", "y", "x", "l", "r", "l2", "r2", "select", "start", "l3", "r3",
                                      "up", "down", "left", "right"};
    return b;
}

inline std::string button_name(const std::string& b) {
    static const struct { const char* key; const char* text; } t[] = {
        {"b", "B"}, {"a", "A"}, {"y", "Y"}, {"x", "X"}, {"l", "L"}, {"r", "R"}, {"l2", "L2"}, {"r2", "R2"},
        {"select", "Select"}, {"start", "Start"}, {"l3", "L3"}, {"r3", "R3"},
        {"up", "Arriba"}, {"down", "Abajo"}, {"left", "Izquierda"}, {"right", "Derecha"},
    };
    for (const auto& e : t) {
        if (b == e.key) return e.text;
    }
    return b;
}

class RemapPage : public Page {
public:
    ScopeBar bar;
    std::string sys, file, name;
    std::map<std::string, std::string> layer[3];  // player 1: 0 game, 1 system, 2 global
    bool loaded = false, failed = false;

    void start(Env& e, const std::string& system_key, const std::string& file_name, const std::string& game_name) {
        sys = system_key;
        file = file_name;
        name = game_name;
        bar.setup(sys, file);
        for (auto& l : layer) l.clear();
        loaded = failed = false;
        foc = 0;
        std::string get = "{\"cmd\":\"retro_prefs_get\"";
        if (!sys.empty()) get += ",\"system\":\"" + esc(sys) + "\"";
        if (!file.empty()) get += ",\"file\":\"" + esc(file) + "\"";
        send(e, get + "}", [this, &e](const std::string& raw) {
            if (!reply_ok(raw)) { failed = true; say(e, error_text(reply_error(raw))); return; }
            take(raw);
            loaded = true;
        });
    }

    void take(const std::string& raw) {
        std::string rm = detail::extract_slice(raw, "remap", '{', '}');
        if (rm.empty()) return;
        const char* names[3] = {"game", "system", "global"};
        for (int i = 0; i < 3; ++i) {
            std::string lo = detail::extract_slice(rm, names[i], '{', '}');
            std::string pl = detail::extract_slice(lo, "players", '{', '}');
            layer[i] = parse_flat_map(detail::extract_slice(pl, "1", '{', '}'));
        }
    }

    std::string title() const override { return file.empty() ? "Controles de todos los juegos" : "Controles de este juego"; }
    std::string subtitle() const override { return file.empty() ? "Jugador 1: que boton hace cada cosa" : name; }
    std::string note() const override {
        if (!loaded) return failed ? "No se pudieron leer los controles." : "Leyendo los controles...";
        if (foc >= bar_rows() && foc < bar_rows() + 16) {
            std::string b = remap_buttons()[foc - bar_rows()];
            std::string to = effective(b).first;
            if (to.empty()) return "Sin cambios: este boton hace lo normal.";
        }
        return bar.note();
    }

    std::vector<Item> items() const override {
        std::vector<Item> v;
        if (bar.present()) v.push_back({"Aplicar a", bar.label(), false});
        for (int i = 0; i < 16; ++i) {
            std::string b = remap_buttons()[i];
            auto ef = effective(b);
            std::string val = ef.first.empty() ? "Normal" : (ef.first == "none" ? "Sin funcion" : button_name(ef.first));
            v.push_back({"Boton " + button_name(b), val + (ef.second.empty() ? "" : "\t" + origin_label(ef.second)), !loaded});
        }
        v.push_back({"Borrar los cambios de este nivel", confirm_clear ? "SEGURO? ACEPTAR OTRA VEZ" : "", !loaded});
        v.push_back({"Volver", "", false});
        return v;
    }

    void on_step(int d, Env& e) override { act(d, e); }
    void moved() override { confirm_clear = false; }

    // 0.8.5: each button row (Normal, 15 buttons, Sin funcion) and the "Aplicar a" row (3 layers) open a list.
    bool open_choices(Env& e) override {
        if (bar.present() && foc == 0) {
            if (bar.scopes.size() < 3) return false;
            std::vector<std::string> l;
            for (const auto& s : bar.scopes) l.push_back(ScopeBar::name_of(s));
            pop.show("Aplicar a", l, bar.cur, [this](int i) { bar.cur = i; });
            return true;
        }
        int bi = foc - bar_rows();
        if (bi < 0 || bi >= 16 || !loaded || busy) return false;
        const std::string b = remap_buttons()[bi];
        std::vector<std::string> opts{""}, labels{"Normal"};
        for (int i = 0; i < 16; ++i) {
            if (b != remap_buttons()[i]) { opts.push_back(remap_buttons()[i]); labels.push_back(button_name(remap_buttons()[i])); }
        }
        opts.push_back("none");
        labels.push_back("Sin funcion");
        const auto& lay = layer[layer_index()];
        auto cur = lay.find(b);
        int ci = 0;
        if (cur != lay.end()) {
            for (size_t i = 1; i < opts.size(); ++i) {
                if (opts[i] == cur->second) { ci = int(i); break; }
            }
        }
        pop.show("Boton " + button_name(b), labels, ci, [this, &e, b, opts](int i) { set_dest(b, opts, i, e); });
        return true;
    }

    bool on_accept(Env& e) override {
        int n = item_count();
        if (foc == n - 1) return true;
        if (foc == n - 2) {
            if (!confirm_clear) { confirm_clear = true; say(e, "Aceptar otra vez para borrar los cambios de este nivel"); return false; }
            confirm_clear = false;
            clear_layer(e);
            return false;
        }
        act(1, e);
        return false;
    }

    // The destination of a button for the asked layers: (destination or "", source layer).
    std::pair<std::string, std::string> effective(const std::string& b) const {
        const char* src[3] = {"game", "system", "global"};
        for (int i = 0; i < 3; ++i) {
            auto it = layer[i].find(b);
            if (it != layer[i].end() && it->second != b) return {it->second, src[i]};
        }
        return {"", ""};
    }

private:
    bool confirm_clear = false;
    int bar_rows() const { return bar.present() ? 1 : 0; }
    int layer_index() const { return bar.scope() == "game" ? 0 : bar.scope() == "system" ? 1 : 2; }

    void act(int d, Env& e) {
        if (bar.present() && foc == 0) { bar.step(d); return; }
        int bi = foc - bar_rows();
        if (bi < 0 || bi >= 16 || !loaded || busy) return;
        std::string b = remap_buttons()[bi];
        // choices: 0 = Normal, 1..15 = the other buttons, 16 = none
        std::vector<std::string> opts{""};
        for (int i = 0; i < 16; ++i) {
            if (b != remap_buttons()[i]) opts.push_back(remap_buttons()[i]);
        }
        opts.push_back("none");
        auto& lay = layer[layer_index()];
        auto cur = lay.find(b);
        int idx = 0;
        if (cur != lay.end()) {
            for (size_t i = 1; i < opts.size(); ++i) {
                if (opts[i] == cur->second) { idx = int(i); break; }
            }
        }
        int n = int(opts.size());
        idx = ((idx + d) % n + n) % n;
        set_dest(b, opts, idx, e);
    }

    void set_dest(const std::string& b, const std::vector<std::string>& opts, int idx, Env& e) {
        std::map<std::string, std::string> next = layer[layer_index()];
        if (idx == 0) next.erase(b);
        else next[b] = opts[size_t(idx)];
        save(next, e);
    }

    void save(const std::map<std::string, std::string>& next, Env& e) {
        std::string cmd;
        if (next.empty()) {
            cmd = "{\"cmd\":\"remap_clear\"" + bar.fields(sys, file) + ",\"player\":1}";
        } else {
            std::string mp;
            for (const auto& kv : next) {
                if (!mp.empty()) mp += ",";
                mp += "\"" + esc(kv.first) + "\":\"" + esc(kv.second) + "\"";
            }
            cmd = "{\"cmd\":\"remap_save\"" + bar.fields(sys, file) + ",\"player\":1,\"mapping\":{" + mp + "}}";
        }
        send(e, cmd, [this, &e](const std::string& raw) { after(raw, e); });
    }

    void clear_layer(Env& e) {
        if (!loaded || busy) return;
        std::string cmd = "{\"cmd\":\"remap_clear\"" + bar.fields(sys, file) + ",\"player\":1}";
        send(e, cmd, [this, &e](const std::string& raw) {
            after(raw, e);
            if (reply_ok(raw)) say(e, "Cambios borrados");
        });
    }

    void after(const std::string& raw, Env& e) {
        if (raw.empty()) { say(e, "El sistema no responde"); return; }
        if (!reply_ok(raw)) { say(e, error_text(reply_error(raw))); return; }
        take(raw);
    }
};

}  // namespace advui
}  // namespace aegis
