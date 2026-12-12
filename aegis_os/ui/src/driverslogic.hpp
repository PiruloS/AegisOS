#pragma once
// 0.8.3: Settings > Sistema > "Drivers". Shows what the PC has (video, Wi-Fi, Bluetooth), what is missing, and installs
// the missing drivers over the internet (free ones from the Tiny Core repository). No SDL here: tests/test_drivers.cpp.
// Daemon commands (docs/handover/drivers_net_083.md): drivers_scan, drivers_install, drivers_status, drivers_nvidia_info.
// The official NVIDIA driver is NOT available in AegisOS: the screen says so with the reason, and has no license button.
// Every text is Spanish and goes through i18n.hpp when drawn.

#include "advpage.hpp"

namespace aegis {
namespace advui {

struct DrvCand {
    std::string id, kind, reason;
    bool present = false, installed = false, recommended = false;
};

struct DrvDev {
    std::string kind, maker;  // gpu | wifi | bt ; intel | amd | nvidia | ...
};

struct DrvJob {
    bool present = false, running = false, done = false, ok = false, persisted = false, reboot_needed = false;
    std::string step, id, pkg, code, detail_text;
    int index = 0, count = 0;
    long long done_bytes = 0, total_bytes = 0;
};

inline std::vector<DrvCand> parse_drv_candidates(const std::string& scan) {
    std::vector<DrvCand> v;
    for (const auto& o : detail::split_objects(detail::extract_slice(scan, "candidates", '[', ']'))) {
        DrvCand c;
        c.id = detail::extract_str(o, "id", "");
        c.kind = detail::extract_str(o, "kind", "");
        c.reason = detail::extract_str(o, "reason", "");
        c.present = detail::extract_bool(o, "present", false);
        c.installed = detail::extract_bool(o, "installed", false);
        c.recommended = detail::extract_bool(o, "recommended", false);
        if (!c.id.empty()) v.push_back(c);
    }
    return v;
}

inline std::vector<DrvDev> parse_drv_devices(const std::string& scan) {
    std::vector<DrvDev> v;
    for (const auto& o : detail::split_objects(detail::extract_slice(scan, "devices", '[', ']'))) {
        DrvDev d;
        d.kind = detail::extract_str(o, "kind", "");
        d.maker = detail::extract_str(o, "maker", "");
        if (!d.kind.empty()) v.push_back(d);
    }
    return v;
}

inline DrvJob parse_drv_job(const std::string& json) {
    DrvJob j;
    std::string o = detail::extract_slice(json, "job", '{', '}');
    if (o.empty()) return j;
    j.present = true;
    // "results" holds one object per id with its own "ok": cut it out before reading the top fields.
    std::string res = detail::extract_slice(o, "results", '[', ']');
    size_t at = res.empty() ? std::string::npos : o.find(res);
    if (at != std::string::npos) o.erase(at, res.size());
    j.running = detail::extract_bool(o, "running", false);
    j.done = detail::extract_bool(o, "done", false);
    j.ok = detail::extract_bool(o, "ok", false);
    j.persisted = detail::extract_bool(o, "persisted", false);
    j.reboot_needed = detail::extract_bool(o, "reboot_needed", false);
    j.step = detail::extract_str(o, "step", "");
    j.id = detail::extract_str(o, "id", "");
    j.pkg = detail::extract_str(o, "pkg", "");
    j.code = detail::extract_str(o, "code", "");
    j.detail_text = detail::extract_str(o, "detail", "");
    j.index = int(detail::extract_int(o, "index", 0));
    j.count = int(detail::extract_int(o, "count", 0));
    j.done_bytes = detail::extract_int(o, "done_bytes", 0);
    j.total_bytes = detail::extract_int(o, "total_bytes", 0);
    return j;
}

// Name shown for a catalog id. Both the texts and the fallback are exact keys (or prefixes) of the i18n table.
inline std::string drv_label(const std::string& id) {
    static const struct { const char* id; const char* text; } t[] = {
        {"gpu-intel", "Video Intel"},
        {"gpu-amd", "Video AMD"},
        {"gpu-amd-legacy", "Video AMD antiguo"},
        {"gpu-nvidia-nouveau", "Video NVIDIA libre (nouveau)"},
        {"wifi-intel", "Wi-Fi Intel"},
        {"wifi-realtek", "Wi-Fi Realtek"},
        {"wifi-broadcom", "Wi-Fi Broadcom"},
        {"wifi-atheros", "Wi-Fi Atheros"},
        {"wifi-mediatek", "Wi-Fi MediaTek"},
        {"wifi-ralink", "Wi-Fi Ralink"},
        {"bt-intel", "Bluetooth Intel"},
        {"bt-realtek", "Bluetooth Realtek"},
        {"bt-atheros", "Bluetooth Atheros"},
        {"bt-qualcomm", "Bluetooth Qualcomm"},
        {"bt-mediatek", "Bluetooth MediaTek"},
        {"bt-broadcom", "Bluetooth Broadcom"},
    };
    for (const auto& e : t) {
        if (id == e.id) return e.text;
    }
    if (id.rfind("fw-", 0) == 0) return "Firmware: " + id.substr(3);
    return id;
}

// What a driver install error code means in plain words.
inline std::string drv_error_text(const std::string& code) {
    static const struct { const char* code; const char* text; } t[] = {
        {"sin_red", "No hay conexion a internet"},
        {"sin_espacio", "No hay espacio libre para el driver"},
        {"no_disponible", "Ese driver no esta en el repositorio"},
        {"md5_malo", "La descarga llego danada. Prueba otra vez"},
        {"demasiado_grande", "El archivo es demasiado grande"},
        {"error_instalar", "No se pudo instalar el driver"},
        {"cancelado", "Se cancelo la instalacion"},
        {"ocupado", "Ya hay una instalacion en marcha"},
        {"id_desconocido", "Ese driver no es para este equipo"},
        {"ids_vacios", "No hay nada para instalar"},
    };
    for (const auto& e : t) {
        if (code == e.code) return e.text;
    }
    return "No se pudo instalar. Prueba otra vez";
}

class DriversPage : public Page {
public:
    enum class View { LOADING, LIST, WORK, RESULT };

    View view = View::LOADING;
    bool installed_system = false;
    bool scan_ok = false;
    std::string scan_error;
    std::vector<DrvDev> devices;
    std::vector<DrvCand> cands;
    bool has_nvidia = false;
    std::string nvidia_reason;
    DrvJob job;

    void open(Env& e) override { start(e); }

    void start(Env& e) {
        view = View::LOADING;
        foc = 0;
        scan_ok = false;
        scan_error.clear();
        has_nvidia = false;
        nvidia_reason.clear();
        work_polling = false;
        send(e, R"({"cmd":"drivers_scan"})", [this, &e](const std::string& raw) {
            view = View::LIST;
            foc = 0;
            if (raw.empty()) { scan_error = "no_answer"; return; }
            if (!reply_ok(raw)) { scan_error = reply_error(raw).empty() ? "failed" : reply_error(raw); return; }
            scan_ok = true;
            installed_system = detail::extract_bool(raw, "installed_system", false);
            std::string scan = detail::extract_slice(raw, "scan", '{', '}');
            devices = parse_drv_devices(scan);
            cands = parse_drv_candidates(scan);
            for (const auto& d : devices)
                if (d.kind == "gpu" && d.maker == "nvidia") has_nvidia = true;
            if (has_nvidia) ask_nvidia(e);
            else resume(e);
        });
    }

    std::string title() const override { return "Drivers"; }

    std::string subtitle() const override {
        switch (view) {
            case View::LOADING: return "Mirando el equipo...";
            case View::LIST: return scan_ok ? "Lo que tiene este equipo y lo que le falta." : "";
            case View::WORK: return "Instalando desde internet.";
            case View::RESULT: return "";
        }
        return "";
    }

    std::string note() const override {
        if (view == View::WORK) return "No apagues el equipo. Atras vuelve y la instalacion sigue.";
        if (view == View::LIST && scan_ok && !installed_system && installable() > 0)
            return "Estas en modo USB: lo que instales dura hasta apagar el equipo.";
        return "";
    }

    std::vector<Item> items() const override {
        std::vector<Item> v;
        switch (view) {
            case View::LOADING: v.push_back({"Volver", "", false}); break;
            case View::LIST: {
                int n = installable();
                if (n > 0) v.push_back({"Instalar por internet", std::to_string(n) + " por instalar", false});
                else v.push_back({"Instalar por internet", "Nada que instalar", true});
                v.push_back({"Buscar de nuevo", "", false});
                v.push_back({"Volver", "", false});
                break;
            }
            case View::WORK: v.push_back({"Volver", "", false}); break;
            case View::RESULT:
                if (job.ok && job.reboot_needed) {
                    v.push_back({"Reiniciar ahora", "", false});
                    v.push_back({"Mas tarde", "", false});
                } else if (job.ok) {
                    v.push_back({"Cerrar", "", false});
                } else {
                    v.push_back({"Reintentar", "", false});
                    v.push_back({"Volver", "", false});
                }
                break;
        }
        return v;
    }

    std::vector<Line> body() const override {
        std::vector<Line> v;
        switch (view) {
            case View::LOADING: break;
            case View::LIST:
                if (!scan_ok) {
                    v.push_back({scan_error == "no_answer" ? "El sistema no contesto. Prueba otra vez." : "No se pudo mirar el equipo.", 2});
                    break;
                }
                for (const auto& k : {"gpu", "wifi", "bt"}) v.push_back(device_line(k));
                for (const auto& c : cands) {
                    if (!c.present) continue;
                    if (c.installed) v.push_back({"Instalado: " + drv_label(c.id), 3});
                    else if (c.recommended) v.push_back({"Falta: " + drv_label(c.id), 1});
                }
                if (has_nvidia) {
                    v.push_back({"Driver oficial de NVIDIA: no disponible en AegisOS (se usa nouveau)", 1});
                    if (!nvidia_reason.empty()) v.push_back({nvidia_reason.substr(0, 110), 0});
                }
                break;
            case View::WORK: {
                if (!job.id.empty()) v.push_back({drv_label(job.id), 0});
                v.push_back({step_text(), 0});
                if (job.count > 0) v.push_back({"Instalando: " + std::to_string(job.index) + "/" + std::to_string(job.count), 0});
                v.push_back({"Avance: " + std::to_string(percent()) + " %", 0});
                break;
            }
            case View::RESULT:
                if (job.ok) {
                    v.push_back({"Drivers instalados.", 3});
                    if (job.reboot_needed) v.push_back({"Reinicia para usarlos.", 1});
                    if (!installed_system) v.push_back({"Estas en modo USB: se pierden al apagar.", 1});
                    else if (!job.persisted) v.push_back({"No se pudieron dejar guardados para el proximo arranque.", 1});
                } else {
                    v.push_back({"No se pudo instalar.", 2});
                    v.push_back({drv_error_text(job.code), 2});
                    if (!job.detail_text.empty()) v.push_back({job.detail_text.substr(0, 110), 0});
                }
                break;
        }
        return v;
    }

    // How many drivers "Instalar por internet" would install: missing hardware, not yet loaded.
    int installable() const {
        int n = 0;
        for (const auto& c : cands)
            if (c.present && !c.installed && c.recommended) ++n;
        return n;
    }

    int percent() const {
        if (job.total_bytes <= 0) return job.done ? 100 : 0;
        long long p = job.done_bytes * 100 / job.total_bytes;
        return int(std::max(0LL, std::min(100LL, p)));
    }

    bool working() const override { return view == View::WORK; }

    bool on_back(Env& e) override {
        (void)e;
        return true;  // the install goes on in the daemon; coming back to this screen shows its progress
    }

    bool on_accept(Env& e) override {
        if (busy) return false;
        const auto its = items();
        if (foc >= int(its.size())) return true;
        const std::string& l = its[size_t(foc)].label;
        if (l == "Instalar por internet") {
            if (installable() == 0) { say(e, "No falta ningun driver"); return false; }
            install(e);
            return false;
        }
        if (l == "Buscar de nuevo" || l == "Reintentar") { start(e); return false; }
        if (l == "Reiniciar ahora") {
            say(e, "Reiniciando...");
            send(e, R"({"cmd":"power_action","action":"reboot"})", [](const std::string&) {});
            return false;
        }
        return true;  // Volver, Mas tarde, Cerrar
    }

    // Called while the screen is open and a job runs: asks drivers_status about once a second.
    void tick(long long now_ms, Env& e) override {
        if (view != View::WORK) return;
        if (fresh) { last_good = now_ms; fresh = false; }
        if (now_ms - last_good > kNoAnswerMs) { fail("no_answer"); return; }
        if (work_polling || now_ms < poll_at) return;
        poll_at = now_ms + 1000;
        auto on = [this, now_ms](const std::string& raw) {
            work_polling = false;
            answer(raw, now_ms);
        };
        if (!e.post) { on(e.rpc ? e.rpc(R"({"cmd":"drivers_status"})") : ""); return; }
        work_polling = true;
        if (!e.post(R"({"cmd":"drivers_status"})", on)) work_polling = false;
    }

private:
    static constexpr long long kNoAnswerMs = 30000;
    long long poll_at = 0, last_good = 0;
    bool fresh = false, work_polling = false;

    Line device_line(const std::string& kind) const {
        std::string label = kind == "gpu" ? "Video: " : kind == "wifi" ? "Wi-Fi: " : "Bluetooth: ";
        std::string makers;
        for (const auto& d : devices) {
            if (d.kind != kind) continue;
            if (!makers.empty()) makers += ", ";
            makers += maker_text(d.maker);
        }
        if (makers.empty()) return {label + "no se encontro", 0};
        return {label + makers, 0};
    }

    static std::string maker_text(const std::string& m) {
        if (m == "intel") return "Intel";
        if (m == "amd") return "AMD";
        if (m == "nvidia") return "NVIDIA";
        if (m == "realtek") return "Realtek";
        if (m == "broadcom") return "Broadcom";
        if (m == "atheros") return "Atheros";
        if (m == "mediatek") return "MediaTek";
        if (m == "ralink") return "Ralink";
        if (m == "qualcomm") return "Qualcomm";
        return "otra marca";
    }

    std::string step_text() const {
        return job.step == "resolve" ? "Buscando que bajar."
                           : job.step == "install" ? "Instalando el driver."
                           : job.step == "persist" ? "Guardando para el proximo arranque."
                                                   : "Bajando el driver de internet.";
    }

    void ask_nvidia(Env& e) {
        send(e, R"({"cmd":"drivers_nvidia_info"})", [this, &e](const std::string& raw) {
            std::string nv = detail::extract_slice(raw, "nvidia", '{', '}');
            if (!nv.empty()) nvidia_reason = detail::extract_str(nv, "reason", "");
            resume(e);
        });
    }

    // Came back to the screen while an install still runs in the daemon: show its progress again.
    void resume(Env& e) {
        send(e, R"({"cmd":"drivers_status"})", [this](const std::string& raw) {
            DrvJob j = parse_drv_job(raw);
            if (!j.present || !j.running) return;
            job = j;
            view = View::WORK;
            foc = 0;
            poll_at = 0;
            fresh = true;
        });
    }

    void install(Env& e) {
        std::string ids;
        int n = 0;
        for (const auto& c : cands) {
            if (!(c.present && !c.installed && c.recommended) || n >= 8) continue;
            if (n++) ids += ",";
            ids += "\"" + esc(c.id) + "\"";
        }
        send(e, "{\"cmd\":\"drivers_install\",\"ids\":[" + ids + "]}", [this](const std::string& raw) {
            if (raw.empty()) { fail("no_answer"); return; }
            if (!reply_ok(raw)) { fail(reply_error(raw)); return; }
            DrvJob j = parse_drv_job(raw);
            if (j.present) job = j;
            view = View::WORK;
            foc = 0;
            poll_at = 0;
            fresh = true;
        });
    }

    void answer(const std::string& raw, long long now_ms) {
        if (view != View::WORK || raw.empty()) return;
        DrvJob j = parse_drv_job(raw);
        if (!j.present) return;
        last_good = now_ms;
        job = j;
        if (!j.done) return;
        view = View::RESULT;
        foc = 0;
    }

    void fail(const std::string& code) {
        job = DrvJob();
        job.done = true;
        job.ok = false;
        job.code = code;
        view = View::RESULT;
        foc = 0;
    }
};

}  // namespace advui
}  // namespace aegis
