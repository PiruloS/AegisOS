#pragma once
// Wave 7 (item B), the part of wave 7C: network, Bluetooth, sound, system and time.
//   NetPage     "Red avanzada": network data, connection test, saved Wi-Fi networks (forget), a hidden network,
//               forget a Bluetooth device.
//   SoundPage   mute and test sound.
//   SystemPage  about this PC, storage and eject a USB, logs, reset the settings (twice confirmed).
//   TimeCtl     the category "Hora e idioma": time zone, 12 / 24 hours, set the time from the internet.
// A command the PC cannot do (a program is missing) answers not_available: the page says "No esta disponible".
// Daemon commands: hw_net_info, hw_net_test, hw_wifi_saved, hw_wifi_forget, hw_bt_forget, hw_audio_mute,
// hw_audio_test, sys_about, sys_storage, sys_usb_eject, sys_logs, sys_reset_settings, sys_time_get, sys_time_set,
// sys_time_sync (docs/handover/w7c_go.md).

#include "advpage.hpp"

#include <cstdio>

namespace aegis {
namespace advui {

// ---------------------------------------------------------------------------------------------------------------
// Clock text: 24 hours "19:05" or 12 hours "7:05 PM" (00:05 is "12:05 AM", 12:00 is "12:00 PM").
inline std::string format_clock(int hour, int minute, bool h12) {
    char buf[24];
    if (!h12) {
        std::snprintf(buf, sizeof(buf), "%02d:%02d", hour, minute);
    } else {
        int h = hour % 12;
        if (h == 0) h = 12;
        std::snprintf(buf, sizeof(buf), "%d:%02d %s", h, minute, hour >= 12 ? "PM" : "AM");
    }
    return buf;
}

inline std::string uptime_text(long long secs) {
    long long m = std::max(0LL, secs) / 60;
    long long h = m / 60;
    if (h >= 24) return std::to_string(h / 24) + " d " + std::to_string(h % 24) + " h";
    if (h >= 1) return std::to_string(h) + " h " + std::to_string(m % 60) + " min";
    return std::to_string(m) + " min";
}

inline std::string mb_text(long long mb) {
    if (mb >= 10240) return std::to_string((mb + 512) / 1024) + " GB";
    if (mb >= 1024) {
        long long t = (mb * 10 + 512) / 1024;  // one decimal
        return std::to_string(t / 10) + "." + std::to_string(t % 10) + " GB";
    }
    return std::to_string(mb) + " MB";
}

// The verdict of the connection test, by the stable code of the daemon.
inline Line verdict_line(const std::string& v) {
    if (v == "ok") return {"Todo funciona bien.", 3};
    if (v == "no_link") return {"No hay cable ni Wi-Fi conectado.", 2};
    if (v == "no_gateway") return {"El router no responde.", 2};
    if (v == "no_dns") return {"Hay conexion, pero fallan los nombres de internet (DNS).", 2};
    if (v == "no_internet") return {"El router responde, pero no hay internet.", 2};
    return {"No se pudo probar la conexion.", 1};
}

// ---------------------------------------------------------------------------------------------------------------
class NetPage : public Page {
public:
    enum class View { MENU, INFO, TEST, SAVED, BT, CONFIRM };
    enum class Action { NONE, HIDDEN };  // what the screen must do after it closes

    struct Dev { std::string mac, name; };

    View view = View::MENU;
    Action action = Action::NONE;
    std::vector<Line> lines;
    std::vector<std::string> saved;      // saved Wi-Fi networks
    std::string saved_now;               // the one in use
    std::vector<Dev> devs;               // paired Bluetooth devices (the TV gives them)
    std::string pick;                    // ssid or mac waiting for the "forget?" answer
    std::string pick_name;
    bool pick_bt = false;

    void start(Env&, const std::vector<Dev>& paired) {
        view = View::MENU;
        action = Action::NONE;
        devs = paired;
        foc = 0;
        lines.clear();
    }

    Action take_action() {
        Action a = action;
        action = Action::NONE;
        return a;
    }

    std::string title() const override {
        switch (view) {
            case View::MENU: return "Red avanzada";
            case View::INFO: return "Datos de la red";
            case View::TEST: return "Probar la conexion";
            case View::SAVED: return "Redes Wi-Fi guardadas";
            case View::BT: return "Olvidar un dispositivo Bluetooth";
            case View::CONFIRM: return pick_bt ? "Olvidar este dispositivo?" : "Olvidar esta red?";
        }
        return "";
    }
    std::string subtitle() const override {
        if (view == View::CONFIRM) return pick_name;
        if (busy) return view == View::TEST ? "Probando... puede tardar unos segundos" : "Mirando...";
        return "";
    }
    std::string note() const override {
        if (view == View::SAVED && saved.empty() && !busy) return "No hay redes guardadas.";
        if (view == View::BT && devs.empty()) return "No hay dispositivos Bluetooth emparejados.";
        if (view == View::CONFIRM) return pick_bt ? "Tendras que emparejarlo otra vez." : "Tendras que poner la clave otra vez.";
        return "";
    }
    std::string hint() const override { return "Arriba/Abajo mover  |  Aceptar elegir  |  Atras volver"; }
    std::vector<Line> body() const override { return (view == View::INFO || view == View::TEST) ? lines : std::vector<Line>{}; }

    std::vector<Item> items() const override {
        std::vector<Item> v;
        switch (view) {
            case View::MENU:
                v.push_back({"Datos de la red", "", false});
                v.push_back({"Probar la conexion", "", false});
                v.push_back({"Redes Wi-Fi guardadas", "", false});
                v.push_back({"Conectar a una red oculta", "", false});
                v.push_back({"Olvidar un dispositivo Bluetooth", "", false});
                v.push_back({"Volver", "", false});
                break;
            case View::INFO: case View::TEST:
                v.push_back({"Volver", "", false});
                break;
            case View::SAVED:
                for (const auto& s : saved) v.push_back({s, s == saved_now ? "En uso" : "", false});
                v.push_back({"Volver", "", false});
                break;
            case View::BT:
                for (const auto& d : devs) v.push_back({d.name.empty() ? d.mac : d.name, "", false});
                v.push_back({"Volver", "", false});
                break;
            case View::CONFIRM:
                v.push_back({"Si, olvidar", "", false});
                v.push_back({"No, volver", "", false});
                break;
        }
        return v;
    }

    bool on_back(Env&) override {
        if (view == View::MENU) return true;
        if (view == View::CONFIRM) { view = pick_bt ? View::BT : View::SAVED; foc = 0; return false; }
        view = View::MENU;
        foc = 0;
        return false;
    }

    bool on_accept(Env& e) override {
        auto its = items();
        if (foc < 0 || foc >= int(its.size())) return false;
        const std::string l = its[size_t(foc)].label;
        switch (view) {
            case View::MENU:
                if (l == "Datos de la red") { info(e); return false; }
                if (l == "Probar la conexion") { test(e); return false; }
                if (l == "Redes Wi-Fi guardadas") { list_saved(e); return false; }
                if (l == "Conectar a una red oculta") { action = Action::HIDDEN; return true; }
                if (l == "Olvidar un dispositivo Bluetooth") { view = View::BT; foc = 0; return false; }
                return true;
            case View::INFO: case View::TEST:
                view = View::MENU; foc = 0; return false;
            case View::SAVED:
                if (foc >= int(saved.size())) { view = View::MENU; foc = 0; return false; }
                pick = pick_name = saved[size_t(foc)];
                pick_bt = false; view = View::CONFIRM; foc = 1;  // "No" is the safe default
                return false;
            case View::BT:
                if (foc >= int(devs.size())) { view = View::MENU; foc = 0; return false; }
                pick = devs[size_t(foc)].mac;
                pick_name = devs[size_t(foc)].name.empty() ? pick : devs[size_t(foc)].name;
                pick_bt = true; view = View::CONFIRM; foc = 1;
                return false;
            case View::CONFIRM:
                if (foc == 0) forget(e);
                else { view = pick_bt ? View::BT : View::SAVED; foc = 0; }
                return false;
        }
        return false;
    }

private:
    void info(Env& e) {
        lines.clear();
        view = View::INFO;
        foc = 0;
        send(e, R"({"cmd":"hw_net_info"})", [this](const std::string& raw) {
            lines.clear();
            if (raw.empty()) { lines.push_back({"El sistema no responde", 2}); return; }
            if (!reply_ok(raw)) { lines.push_back({error_text(reply_error(raw)), 2}); return; }
            std::string kind = detail::extract_str(raw, "kind", "none");
            if (kind == "none") { lines.push_back({"No hay conexion de red.", 1}); return; }
            lines.push_back({kind == "wifi" ? "Tipo: Wi-Fi" : "Tipo: Cable", 0});
            lines.push_back({"Direccion IP: " + detail::extract_str(raw, "ip", "-"), 0});
            lines.push_back({"Mascara: " + detail::extract_str(raw, "mask", "-"), 0});
            lines.push_back({"Puerta de enlace: " + detail::extract_str(raw, "gateway", "-"), 0});
            std::string dns;
            for (const auto& d : detail::split_strings(detail::extract_slice(raw, "dns", '[', ']'))) dns += (dns.empty() ? "" : "  ") + d;
            lines.push_back({"DNS: " + (dns.empty() ? std::string("-") : dns), 0});
            lines.push_back({"MAC: " + detail::extract_str(raw, "mac", "-"), 0});
        });
    }

    void test(Env& e) {
        lines.clear();
        view = View::TEST;
        foc = 0;
        send(e, R"({"cmd":"hw_net_test"})", [this](const std::string& raw) {
            lines.clear();
            if (raw.empty()) { lines.push_back({"El sistema no responde", 2}); return; }
            if (!reply_ok(raw)) { lines.push_back({error_text(reply_error(raw)), 2}); return; }
            for (const auto& s : detail::split_objects(detail::extract_slice(raw, "steps", '[', ']'))) {
                std::string n = detail::extract_str(s, "name", "");
                bool ok = detail::extract_bool(s, "ok", false);
                std::string lab = n == "gateway" ? "Router: " : n == "dns" ? "Nombres de internet: " : "Internet: ";
                lines.push_back({lab + (ok ? "Bien" : "Falla"), ok ? 3 : 2});
            }
            lines.push_back(verdict_line(detail::extract_str(raw, "verdict", "")));
        });
    }

    void list_saved(Env& e) {
        saved.clear();
        saved_now.clear();
        view = View::SAVED;
        foc = 0;
        send(e, R"({"cmd":"hw_wifi_saved"})", [this, &e](const std::string& raw) {
            if (!reply_ok(raw)) { say(e, error_text(reply_error(raw))); return; }
            for (const auto& o : detail::split_objects(detail::extract_slice(raw, "networks", '[', ']'))) {
                std::string s = detail::extract_str(o, "ssid", "");
                if (s.empty()) continue;
                saved.push_back(s);
                if (detail::extract_bool(o, "current", false)) saved_now = s;
            }
        });
    }

    void forget(Env& e) {
        std::string cmd = pick_bt ? "{\"cmd\":\"hw_bt_forget\",\"mac\":\"" + esc(pick) + "\"}"
                                  : "{\"cmd\":\"hw_wifi_forget\",\"ssid\":\"" + esc(pick) + "\"}";
        bool was_bt = pick_bt;
        std::string gone = pick;
        send(e, cmd, [this, &e, was_bt, gone](const std::string& raw) {
            if (!reply_ok(raw)) { say(e, error_text(reply_error(raw))); return; }
            say(e, "Olvidado");
            if (was_bt) {
                for (size_t i = 0; i < devs.size(); ++i) {
                    if (devs[i].mac == gone) { devs.erase(devs.begin() + long(i)); break; }
                }
            } else {
                for (size_t i = 0; i < saved.size(); ++i) {
                    if (saved[i] == gone) { saved.erase(saved.begin() + long(i)); break; }
                }
            }
            view = was_bt ? View::BT : View::SAVED;
            foc = 0;
        });
    }
};

// ---------------------------------------------------------------------------------------------------------------
class SoundPage : public Page {
public:
    bool muted = false;

    void start(Env&, bool is_muted) {
        muted = is_muted;
        foc = 0;
    }

    std::string title() const override { return "Sonido"; }
    std::string note() const override { return foc == 1 ? "Suena un pitido corto por la salida elegida." : ""; }
    std::vector<Item> items() const override {
        return {{"Silenciar", muted ? "SI" : "NO", false}, {"Probar sonido", "", false}, {"Volver", "", false}};
    }
    void on_step(int, Env& e) override {
        if (foc == 0) toggle(e);
    }
    bool on_accept(Env& e) override {
        if (foc == 0) toggle(e);
        else if (foc == 1) {
            send(e, R"({"cmd":"hw_audio_test"})", [&e](const std::string& raw) {
                if (!reply_ok(raw)) say(e, error_text(reply_error(raw)));
            });
        } else return true;
        return false;
    }

private:
    void toggle(Env& e) {
        if (busy) return;
        send(e, std::string("{\"cmd\":\"hw_audio_mute\",\"mute\":") + (muted ? "false" : "true") + "}", [this, &e](const std::string& raw) {
            if (!reply_ok(raw)) { say(e, error_text(reply_error(raw))); return; }
            std::string au = detail::extract_slice(raw, "audio", '{', '}');
            std::string sk = detail::extract_slice(au, "sinks", '[', ']');
            size_t at = sk.empty() ? std::string::npos : au.find(sk);
            if (at != std::string::npos) au.erase(at, sk.size());
            muted = detail::extract_bool(au, "muted", !muted);
        });
    }
};

// ---------------------------------------------------------------------------------------------------------------
class SystemPage : public Page {
public:
    enum class View { MENU, ABOUT, STORAGE, LOG_PICK, LOGS, RESET1, RESET2, RESET_DONE };
    struct Vol { std::string mount, label; long long total_mb = 0, free_mb = 0; bool removable = false; };

    View view = View::MENU;
    std::vector<Line> lines;
    std::vector<Vol> vols;
    bool restart_asked = false;

    void start(Env&) {
        view = View::MENU;
        foc = 0;
        lines.clear();
    }

    std::string title() const override {
        switch (view) {
            case View::MENU: return "Informacion y mantenimiento";
            case View::ABOUT: return "Acerca de este equipo";
            case View::STORAGE: return "Almacenamiento";
            case View::LOG_PICK: return "Registros";
            case View::LOGS: return "Ultimas lineas del registro";
            case View::RESET1: return "Restablecer los ajustes?";
            case View::RESET2: return "Seguro?";
            case View::RESET_DONE: return "Ajustes restablecidos";
        }
        return "";
    }
    std::string subtitle() const override {
        if (busy) return "Mirando...";
        if (view == View::RESET1) return "Vuelven a como vienen de fabrica. Se guarda una copia antes.";
        if (view == View::RESET2) return "El control desde el celular queda sin PIN. Puedes activarlo otra vez en Sistema y Energia.";
        return "";
    }
    std::string note() const override {
        if (view == View::STORAGE) return "Aceptar sobre un USB lo expulsa con seguridad.";
        if (view == View::RESET1) return "No se borran juegos, partidas, favoritos ni redes Wi-Fi.";
        if (view == View::RESET2) return "Se cambian el tema, el idioma, los mandos y los ajustes de juegos. Tambien se apaga el PIN del celular.";
        return "";
    }
    std::string hint() const override { return "Arriba/Abajo mover  |  Aceptar elegir  |  Atras volver"; }
    std::vector<Line> body() const override {
        return (view == View::ABOUT || view == View::LOGS || view == View::RESET_DONE || view == View::STORAGE) ? lines : std::vector<Line>{};
    }

    std::vector<Item> items() const override {
        std::vector<Item> v;
        switch (view) {
            case View::MENU:
                v.push_back({"Acerca de este equipo", "", false});
                v.push_back({"Almacenamiento y USB", "", false});
                v.push_back({"Registros", "", false});
                v.push_back({"Restablecer ajustes", "", false});
                v.push_back({"Volver", "", false});
                break;
            case View::STORAGE:
                for (const auto& d : vols) v.push_back({d.label.empty() ? d.mount : d.label, mb_text(d.free_mb) + " libres", false});
                v.push_back({"Volver", "", false});
                break;
            case View::LOG_PICK:
                v.push_back({"Registro del sistema", "", false});
                v.push_back({"Registro de la pantalla", "", false});
                v.push_back({"Registro del nucleo", "", false});
                v.push_back({"Volver", "", false});
                break;
            case View::RESET1:
                v.push_back({"No, volver", "", false});
                v.push_back({"Seguir", "", false});
                break;
            case View::RESET2:
                v.push_back({"No, volver", "", false});
                v.push_back({"Si, restablecer ahora", "", false});
                break;
            case View::RESET_DONE:
                v.push_back({"Reiniciar la interfaz ahora", "", false});
                v.push_back({"Mas tarde", "", false});
                break;
            default:
                v.push_back({"Volver", "", false});
                break;
        }
        return v;
    }

    bool on_back(Env&) override {
        switch (view) {
            case View::MENU: return true;
            case View::LOGS: view = View::LOG_PICK; foc = 0; return false;
            default: view = View::MENU; foc = 0; return false;
        }
    }

    bool on_accept(Env& e) override {
        auto its = items();
        if (foc < 0 || foc >= int(its.size())) return false;
        const std::string l = its[size_t(foc)].label;
        switch (view) {
            case View::MENU:
                if (l == "Acerca de este equipo") { about(e); return false; }
                if (l == "Almacenamiento y USB") { storage(e); return false; }
                if (l == "Registros") { view = View::LOG_PICK; foc = 0; return false; }
                if (l == "Restablecer ajustes") { view = View::RESET1; foc = 0; return false; }
                return true;
            case View::STORAGE:
                if (foc >= int(vols.size())) { view = View::MENU; foc = 0; return false; }
                eject(e, vols[size_t(foc)]);
                return false;
            case View::LOG_PICK:
                if (l == "Registro del sistema") logs(e, "aegisd");
                else if (l == "Registro de la pantalla") logs(e, "ui");
                else if (l == "Registro del nucleo") logs(e, "kernel");
                else { view = View::MENU; foc = 0; }
                return false;
            case View::RESET1:
                if (foc == 1) { view = View::RESET2; foc = 0; }
                else { view = View::MENU; foc = 0; }
                return false;
            case View::RESET2:
                if (foc == 1) reset(e);
                else { view = View::MENU; foc = 0; }
                return false;
            case View::RESET_DONE:
                if (foc == 0) { restart_asked = true; return true; }
                view = View::MENU; foc = 0;
                return false;
            default:
                view = View::MENU; foc = 0;
                return false;
        }
    }

private:
    void about(Env& e) {
        lines.clear();
        view = View::ABOUT;
        foc = 0;
        send(e, R"({"cmd":"sys_about"})", [this](const std::string& raw) {
            lines.clear();
            if (!reply_ok(raw)) { lines.push_back({raw.empty() ? std::string("El sistema no responde") : error_text(reply_error(raw)), 2}); return; }
            auto s = [&](const char* k) { return detail::extract_str(raw, k, ""); };
            lines.push_back({"Version de Aegis: " + s("version"), 0});
            if (detail::extract_bool(raw, "live_media", false)) lines.push_back({"Corre desde un USB o una ISO, sin instalar.", 1});
            else if (!s("space").empty()) lines.push_back({"Espacio de arranque: " + s("space"), 0});
            if (!s("cpu").empty()) lines.push_back({"Procesador: " + s("cpu"), 0});
            if (!s("gpu").empty()) lines.push_back({"Video: " + s("gpu"), 0});
            lines.push_back({"Memoria: " + mb_text(detail::extract_int(raw, "ram_mb", 0)), 0});
            lines.push_back({"Encendido hace: " + uptime_text(detail::extract_int(raw, "uptime_s", 0)), 0});
            if (!s("hostname").empty()) lines.push_back({"Nombre en la red: " + s("hostname"), 0});
            if (!s("ip").empty()) lines.push_back({"Direccion IP: " + s("ip"), 0});
            if (!s("mac").empty()) lines.push_back({"MAC: " + s("mac"), 0});
        });
    }

    void storage(Env& e) {
        lines.clear();
        vols.clear();
        view = View::STORAGE;
        foc = 0;
        send(e, R"({"cmd":"sys_storage"})", [this, &e](const std::string& raw) {
            if (!reply_ok(raw)) { say(e, error_text(reply_error(raw))); return; }
            for (const auto& o : detail::split_objects(detail::extract_slice(raw, "volumes", '[', ']'))) {
                Vol v;
                v.mount = detail::extract_str(o, "mount", "");
                v.label = detail::extract_str(o, "label", "");
                v.total_mb = detail::extract_int(o, "total_mb", 0);
                v.free_mb = detail::extract_int(o, "free_mb", 0);
                v.removable = detail::extract_bool(o, "removable", false);
                if (!v.mount.empty()) vols.push_back(v);
            }
            std::string u = detail::extract_slice(raw, "usage", '{', '}');
            lines.clear();
            lines.push_back({"Juegos: " + mb_text(detail::extract_int(u, "games_mb", 0)), 0});
            lines.push_back({"Partidas guardadas: " + mb_text(detail::extract_int(u, "saves_mb", 0)), 0});
            lines.push_back({"Copias de respaldo: " + mb_text(detail::extract_int(u, "backups_mb", 0)), 0});
            lines.push_back({"Apps web: " + mb_text(detail::extract_int(u, "apps_mb", 0)), 0});
        });
    }

    void eject(Env& e, const Vol& v) {
        if (!v.removable) { say(e, error_text("not_removable")); return; }
        send(e, "{\"cmd\":\"sys_usb_eject\",\"mount\":\"" + esc(v.mount) + "\"}", [this, &e](const std::string& raw) {
            if (!reply_ok(raw)) { say(e, error_text(reply_error(raw))); return; }
            say(e, "Ya puedes sacar el USB");
            storage(e);
        });
    }

    void logs(Env& e, const char* source) {
        lines.clear();
        view = View::LOGS;
        foc = 0;
        send(e, std::string("{\"cmd\":\"sys_logs\",\"source\":\"") + source + "\",\"lines\":14}", [this](const std::string& raw) {
            lines.clear();
            if (!reply_ok(raw)) { lines.push_back({raw.empty() ? std::string("El sistema no responde") : error_text(reply_error(raw)), 2}); return; }
            for (const auto& s : detail::split_strings(detail::extract_slice(raw, "lines", '[', ']'))) lines.push_back({s, 0});
            if (lines.empty()) lines.push_back({"El registro esta vacio.", 1});
        });
    }

    void reset(Env& e) {
        send(e, R"({"cmd":"sys_reset_settings","confirm":"RESET"})", [this, &e](const std::string& raw) {
            lines.clear();
            if (!reply_ok(raw)) { say(e, error_text(reply_error(raw))); return; }
            lines.push_back({"Listo. Los ajustes vuelven a los de fabrica.", 3});
            lines.push_back({"Copia guardada en: " + detail::extract_str(raw, "backup_dir", ""), 0});
            lines.push_back({"Para ver todo nuevo, reinicia la interfaz.", 1});
            view = View::RESET_DONE;
            foc = 0;
        });
    }
};

// ---------------------------------------------------------------------------------------------------------------
// "Hora e idioma": the answer of sys_time_get / sys_time_set / sys_time_sync.
struct Zone {
    std::string id, label;
};

struct TimeInfo {
    bool present = false;
    std::string tz, tz_label, tz_posix, format = "24", ntp_state, now;
    std::vector<Zone> zones;
};

inline TimeInfo parse_time(const std::string& raw) {
    TimeInfo t;
    if (raw.empty() || detail::extract_str(raw, "tz", "\x01") == "\x01") return t;
    t.present = true;
    t.tz = detail::extract_str(raw, "tz", "");
    t.tz_label = detail::extract_str(raw, "tz_label", t.tz);
    t.tz_posix = detail::extract_str(raw, "tz_posix", "");
    t.format = detail::extract_str(raw, "format", "24") == "12" ? "12" : "24";
    t.now = detail::extract_str(raw, "now", "");
    t.ntp_state = detail::extract_str(detail::extract_slice(raw, "ntp", '{', '}'), "state", "never");
    for (const auto& o : detail::split_objects(detail::extract_slice(raw, "zones", '[', ']'))) {
        Zone z;
        z.id = detail::extract_str(o, "id", "");
        z.label = detail::extract_str(o, "label", z.id);
        if (!z.id.empty()) t.zones.push_back(z);
    }
    return t;
}

inline std::string ntp_label(const std::string& s) {
    if (s == "ok") return "Al dia";
    if (s == "running") return "Buscando la hora...";
    if (s == "never") return "Aun no se ajusto";
    return "Sin ajustar";
}

class TimeCtl {
public:
    TimeInfo info;
    bool busy = false;
    bool changed = false;  // set when the zone or the format changed: the TV applies TZ and redraws

    bool h12() const { return info.format == "12"; }

    void load(Env& e) {
        send(e, R"({"cmd":"sys_time_get"})", [this](const std::string& raw) {
            take(raw);
            if (info.present) changed = true;  // the TV applies TZ
        });
    }

    void step_zone(int d, Env& e) {
        if (!info.present || info.zones.empty() || busy) return;
        int n = int(info.zones.size()), cur = 0;
        for (int i = 0; i < n; ++i) if (info.zones[size_t(i)].id == info.tz) cur = i;
        cur = ((cur + d) % n + n) % n;
        set_zone(cur, e);
    }

    // 0.8.5: the zone list picks one directly.
    void set_zone(int i, Env& e) {
        if (!info.present || busy || i < 0 || i >= int(info.zones.size())) return;
        send(e, "{\"cmd\":\"sys_time_set\",\"tz\":\"" + esc(info.zones[size_t(i)].id) + "\"}", [this, &e](const std::string& raw) { after_set(raw, e); });
    }

    void toggle_format(Env& e) {
        if (!info.present || busy) return;
        send(e, std::string("{\"cmd\":\"sys_time_set\",\"format\":\"") + (h12() ? "24" : "12") + "\"}", [this, &e](const std::string& raw) { after_set(raw, e); });
    }

    void sync(Env& e) {
        if (busy) return;
        if (e.busy_toast) e.busy_toast("Buscando la hora en internet...");
        send(e, R"({"cmd":"sys_time_sync"})", [this, &e](const std::string& raw) {
            if (e.clear_toast) e.clear_toast();
            take(raw);  // the answer carries the time block even when it failed
            if (reply_ok(raw)) { if (e.toast) e.toast("La hora se ajusto"); changed = true; }
            else if (e.toast) e.toast(error_text(reply_error(raw)));
        });
    }

private:
    void take(const std::string& raw) {
        TimeInfo t = parse_time(raw);
        if (t.present) info = t;
    }

    void after_set(const std::string& raw, Env& e) {
        if (!reply_ok(raw)) { if (e.toast) e.toast(error_text(reply_error(raw))); return; }
        take(raw);
        changed = true;
    }

    void send(Env& e, const std::string& cmd, std::function<void(const std::string&)> after) {
        if (!e.post) { after(e.rpc ? e.rpc(cmd) : ""); return; }
        busy = true;
        if (!e.post(cmd, [this, after](const std::string& raw) { busy = false; after(raw); })) busy = false;
    }
};

// 0.8.1: the row "Instalar en Disco Interno" shows only on live media. The answer of sys_about says live_media; when
// the answer is missing (old aegisd, no answer) the row stays visible, as before.
struct InstallRow {
    bool known = false, live = true;
    bool busy = false;

    bool hidden() const { return known && !live; }

    void take(const std::string& raw) {
        if (raw.empty() || !reply_ok(raw)) return;
        if (raw.find("\"live_media\"") == std::string::npos) return;
        live = detail::extract_bool(raw, "live_media", true);
        known = true;
    }

    void load(Env& e) {
        if (!e.post) { take(e.rpc ? e.rpc(R"({"cmd":"sys_about"})") : ""); return; }
        busy = true;
        if (!e.post(R"({"cmd":"sys_about"})", [this](const std::string& raw) { busy = false; take(raw); })) busy = false;
    }
};

// Rows of one settings category as the user sees them: row 0 of "Sistema" (category 4) is skipped when hidden.
inline bool settings_row_skipped(int cat, int row, bool install_hidden) { return install_hidden && cat == 4 && row == 0; }

// Next focused row after up (-1) / down (+1), skipping a hidden row; n is the row count of the category.
inline int settings_step_row(int cat, int row, int dir, int n, bool install_hidden) {
    int r = row;
    for (int k = 0; k < n; ++k) {
        r = (r + dir + n) % n;
        if (!settings_row_skipped(cat, r, install_hidden)) return r;
    }
    return row;
}

}  // namespace advui
}  // namespace aegis
