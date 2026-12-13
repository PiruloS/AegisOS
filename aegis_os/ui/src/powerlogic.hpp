#pragma once
// Wave 7 (item B): energy.
//   PowerPage  Settings > System and Energy > "Energia": turn the PC off after no use, CPU profile, Wake-on-LAN.
//              Rows that the daemon says do not exist (power_caps) are not shown.
//   Countdown  the "the PC turns off in 60 s" notice. The TV measures the idle time and asks the daemon to start
//              the countdown (power_pending action=poweroff); the daemon keeps the clock. Any button cancels it
//              (power_cancel). Never while a game or app runs, an install, an import, a backup or an update works.
// Daemon commands: power_caps, power_set, power_pending, power_cancel (docs/handover/w7_go.md).

#include "advpage.hpp"

namespace aegis {
namespace advui {

inline std::string idle_label(int min) {
    switch (min) {
        case 0: return "Nunca";
        case 60: return "1 hora";
        case 120: return "2 horas";
        case 240: return "4 horas";
        default: return std::to_string(min) + " min";  // 0.9.0: the real value (15, 30, or 45 set by hand), never "Nunca"
    }
}

// 0.9.0: the choices the daemon accepts (state.IdleOffChoices); 0 = never.
inline const std::vector<int>& idle_choices() {
    static const std::vector<int> c{0, 15, 30, 60, 120, 240};
    return c;
}

inline std::string profile_label(const std::string& p) {
    if (p == "saver") return "Ahorro";
    if (p == "balanced") return "Equilibrado";
    if (p == "performance") return "Rendimiento";
    return "Normal";
}

class PowerPage : public Page {
public:
    bool caps_known = false, has_governor = false, has_wol = false;
    std::vector<std::string> governors;
    int idle = 0;
    std::string profile;
    bool wol = false;

    void start(Env& e, int idle_min, const std::string& prof, bool wol_on) {
        idle = idle_min;
        profile = prof;
        wol = wol_on;
        caps_known = has_governor = has_wol = false;
        governors.clear();
        foc = 0;
        send(e, R"({"cmd":"power_caps"})", [this](const std::string& raw) {
            if (!reply_ok(raw)) return;
            std::string c = detail::extract_slice(raw, "caps", '{', '}');
            has_governor = detail::extract_bool(c, "governor", false);
            has_wol = detail::extract_bool(c, "wol", false);
            governors = detail::split_strings(detail::extract_slice(c, "governors", '[', ']'));
            caps_known = true;
        });
    }

    std::string title() const override { return "Energia"; }
    std::string subtitle() const override { return caps_known ? "" : "Mirando que puede hacer este equipo..."; }

    std::string note() const override {
        switch (row_at(foc)) {
            case Row::IDLE: return "Se apaga solo si nadie toca el mando. Antes avisa 60 segundos y se puede cancelar.";
            case Row::PROFILE: return "Ahorro gasta menos luz. Rendimiento va mas rapido.";
            case Row::WOL: return "Pide Wake-on-LAN en la BIOS y usar cable de red, no Wi-Fi.";
            default: return "No se apaga con un juego abierto, ni mientras copia, instala o actualiza.";
        }
    }

    std::vector<Item> items() const override {
        std::vector<Item> v;
        for (Row r : rows()) {
            switch (r) {
                case Row::IDLE: v.push_back({"Apagar el equipo sin uso", idle_label(idle), false}); break;
                case Row::PROFILE: v.push_back({"Perfil de energia", profile_label(profile), false}); break;
                case Row::WOL: v.push_back({"Encender por red (Wake-on-LAN)", wol ? "SI" : "NO", false}); break;
                case Row::BACK: v.push_back({"Volver", "", false}); break;
            }
        }
        return v;
    }

    void on_step(int d, Env& e) override { change(d, e); }

    // 0.8.5: idle time and energy profile have 3 or more values: they open a list.
    bool open_choices(Env& e) override {
        if (busy) return false;
        Row r = row_at(foc);
        if (r == Row::IDLE) {
            const std::vector<int> c = idle_choices();
            std::vector<std::string> l;
            int cur = 0;
            for (size_t k = 0; k < c.size(); ++k) { l.push_back(idle_label(c[k])); if (c[k] == idle) cur = int(k); }
            pop.show("Apagar el equipo sin uso", l, cur, [this, &e, c](int i) { push("idle_off_min", std::to_string(c[size_t(i)]), e); });
            return true;
        }
        if (r == Row::PROFILE && profile_choices().size() >= 3) {
            auto ch = profile_choices();
            std::vector<std::string> l;
            int cur = 0;
            for (size_t k = 0; k < ch.size(); ++k) { l.push_back(profile_label(ch[k])); if (ch[k] == profile) cur = int(k); }
            pop.show("Perfil de energia", l, cur, [this, &e, ch](int i) { push("profile", "\"" + ch[size_t(i)] + "\"", e); });
            return true;
        }
        return false;
    }

    bool on_accept(Env& e) override {
        if (row_at(foc) == Row::BACK) return true;
        change(1, e);
        return false;
    }

private:
    enum class Row { IDLE, PROFILE, WOL, BACK };

    std::vector<Row> rows() const {
        std::vector<Row> r{Row::IDLE};
        if (has_governor) r.push_back(Row::PROFILE);
        if (has_wol) r.push_back(Row::WOL);
        r.push_back(Row::BACK);
        return r;
    }

    Row row_at(int i) const {
        auto r = rows();
        return (i >= 0 && i < int(r.size())) ? r[size_t(i)] : Row::BACK;
    }

    bool has_gov(const char* g) const {
        for (const auto& s : governors) {
            if (s == g) return true;
        }
        return false;
    }

    std::vector<std::string> profile_choices() const {
        std::vector<std::string> v{""};
        if (governors.empty() || has_gov("powersave")) v.push_back("saver");
        if (governors.empty() || has_gov("schedutil") || has_gov("ondemand") || has_gov("conservative")) v.push_back("balanced");
        if (governors.empty() || has_gov("performance")) v.push_back("performance");
        return v;
    }

    void change(int d, Env& e) {
        if (busy) return;
        Row r = row_at(foc);
        std::string key, val;
        if (r == Row::IDLE) {
            const std::vector<int>& c = idle_choices();
            const int n = int(c.size());
            int i = 0;
            for (int k = 0; k < n; ++k) if (c[size_t(k)] == idle) i = k;
            i = ((i + d) % n + n) % n;
            key = "idle_off_min";
            val = std::to_string(c[size_t(i)]);
        } else if (r == Row::PROFILE) {
            auto ch = profile_choices();
            int n = int(ch.size()), i = 0;
            for (int k = 0; k < n; ++k) if (ch[size_t(k)] == profile) i = k;
            i = ((i + d) % n + n) % n;
            key = "profile";
            val = "\"" + ch[size_t(i)] + "\"";
        } else if (r == Row::WOL) {
            key = "wol";
            val = wol ? "false" : "true";
        } else {
            return;
        }
        push(key, val, e);
    }

    void push(const std::string& key, const std::string& val, Env& e) {
        send(e, "{\"cmd\":\"power_set\",\"key\":\"" + key + "\",\"value\":" + val + "}", [this, &e](const std::string& raw) {
            if (raw.empty()) { say(e, "El sistema no responde"); return; }
            if (!reply_ok(raw)) { say(e, error_text(reply_error(raw))); return; }
            std::string p = detail::extract_slice(raw, "power", '{', '}');
            idle = int(detail::extract_int(p, "idle_off_min", idle));
            profile = detail::extract_str(p, "profile", profile);
            wol = detail::extract_bool(p, "wol", wol);
        });
    }
};

// ---------------------------------------------------------------------------------------------------------------
class Countdown {
public:
    bool active = false;
    int seconds_left = 0;
    std::string blocked;  // "busy:backup,import" when something is running (the daemon cancels at zero)
    std::vector<std::string> blocked_by;  // the reasons: game, app, import, scrape, backup, install, download, update, upload, extract, audio

    static constexpr long long kRetryMs = 5 * 60 * 1000;

    // Called every frame. idle_ms: time since the last button. allowed: nothing important is running.
    void watch(long long now_ms, long long idle_ms, int idle_off_min, bool allowed, Env& e) {
        if (cancel_wanted) send_cancel(e);  // the daemon is still counting until it hears the cancel
        if (active) {
            if (polling || now_ms < poll_at) return;
            poll_at = now_ms + 1000;
            ask(e, R"({"cmd":"power_pending"})");
            return;
        }
        if (idle_off_min <= 0 || !allowed || polling || now_ms < retry_at) return;
        if (idle_ms < static_cast<long long>(idle_off_min) * 60 * 1000) return;
        retry_at = now_ms + kRetryMs;  // if the daemon says no, try again in 5 minutes
        poll_at = now_ms + 1000;
        ask(e, R"({"cmd":"power_pending","action":"poweroff","seconds":60})");
    }

    // A button was pressed: stop the countdown.
    void cancel(Env& e) {
        if (!active) return;
        active = false;
        ++epoch;  // an answer of a question asked before the cancel must not bring the notice back
        cancel_wanted = true;
        send_cancel(e);
    }

    // The daemon says something runs (blocked_by): the idle time must not keep counting (review M-1).
    bool blocked_now() const { return active && !blocked_by.empty(); }

    std::string title() const { return "El equipo se va a apagar"; }
    std::string line() const { return "Se apaga en: " + std::to_string(seconds_left) + " s"; }
    std::string hint() const { return "Pulsa cualquier boton para cancelar"; }

    // "No se apaga: importando ROMs" (the first reason). Empty when nothing blocks the shutdown.
    std::string blocked_text() const {
        static const struct { const char* code; const char* text; } t[] = {
            {"game", "No se apaga: hay un juego abierto"},
            {"app", "No se apaga: hay una app abierta"},
            {"import", "No se apaga: importando ROMs"},
            {"scrape", "No se apaga: bajando caratulas"},
            {"backup", "No se apaga: haciendo un respaldo"},
            {"install", "No se apaga: instalando"},
            {"download", "No se apaga: descargando"},
            {"update", "No se apaga: actualizando el sistema"},
            {"upload", "No se apaga: recibiendo archivos"},
            {"extract", "No se apaga: copiando archivos"},
            {"audio", "No se apaga: esta sonando audio"},
        };
        std::string first = blocked_by.empty() ? "" : blocked_by[0];
        if (first.empty() && blocked.rfind("busy:", 0) == 0) first = blocked.substr(5, blocked.find(',', 5) - 5);
        for (const auto& e : t) {
            if (first == e.code) return e.text;
        }
        return blocked.empty() && first.empty() ? "" : "No se apaga ahora: hay una tarea en marcha";
    }

private:
    bool polling = false, cancel_wanted = false;
    unsigned epoch = 0;
    long long poll_at = 0, retry_at = 0;

    void send_cancel(Env& e) {
        std::string cmd = R"({"cmd":"power_cancel"})";
        if (e.post) {
            if (e.post(cmd, [](const std::string&) {})) cancel_wanted = false;
        } else {
            if (e.rpc) e.rpc(cmd);
            cancel_wanted = false;
        }
    }

    void ask(Env& e, const std::string& cmd) {
        const unsigned ep = epoch;
        auto on = [this, ep](const std::string& raw) {
            polling = false;
            if (ep != epoch) return;
            if (raw.empty()) return;  // the daemon did not answer: keep what we know (it may still be counting)
            std::string p = detail::extract_slice(raw, "pending", '{', '}');
            bool pend = reply_ok(raw) && detail::extract_bool(p, "pending", false);
            if (pend) {
                active = true;
                seconds_left = int(detail::extract_int(p, "seconds_left", 0));
                blocked = detail::extract_str(p, "blocked", "");
                blocked_by = detail::split_strings(detail::extract_slice(p, "blocked_by", '[', ']'));
            } else {
                active = false;  // cancelled, refused (busy) or over
            }
        };
        if (!e.post) { on(e.rpc ? e.rpc(cmd) : ""); return; }
        polling = true;
        if (!e.post(cmd, on)) polling = false;
    }
};

}  // namespace advui
}  // namespace aegis
