#pragma once
// "Actualizar el sistema" (wave 4b): update the installed system from a USB drive and go back to the previous version.
// One modal with several views:
//   MENU (Settings > Arcade and ROMs > "Actualizar el sistema"), PICK (packages found), WORK (writing: progress bar),
//   CONFIRM (go back to the previous version?), REBOOT (ready: restart to try it), RESULT (what happened, and why it
//   failed), FAILED (opens by itself: the new version did not start well and the system went back).
// No SDL here: tests/test_update.cpp tests the logic. Drawing is in updatescreens.hpp. Every text is Spanish and goes
// through i18n.hpp when drawn. Daemon commands: update_status, update_list, update_apply, update_rollback,
// update_ack_failed, update_reboot (see docs/handover/w4b_wire.md). The daemon does the work; the TV starts a job and
// polls update_status, so the drawing thread never waits (calls go through Env::post, the background lane).

#include "backuplogic.hpp"
#include "isoupdate.hpp"

namespace aegis {
namespace updateui {

using backupui::Env;
using backupui::Item;
using backupui::Line;

struct Pkg {
    std::string path, version;
    std::string sig;  // "", "valid", "unsigned" or "bad_signature" (update_pkg_sig)
};

// Wave 7D: the answer of update_net_check (GitHub Releases).
struct NetCheck {
    bool present = false, newer = false, signed_hint = false;
    std::string current, latest, notes;
};

// The text of a JSON string with its escapes undone (\n is a line break; \uXXXX above ASCII becomes "?").
// detail::extract_str drops the backslash only, which would turn "\n" into a letter n.
inline std::string json_text(const std::string& json, const std::string& key) {
    size_t pos = detail::find_key(json, key);
    if (pos == std::string::npos || pos >= json.size() || json[pos] != '"') return "";
    std::string out;
    for (size_t i = pos + 1; i < json.size() && json[i] != '"'; ++i) {
        if (json[i] != '\\' || i + 1 >= json.size()) { out.push_back(json[i]); continue; }
        char c = json[++i];
        if (c == 'n' || c == 'r') out.push_back('\n');
        else if (c == 't') out.push_back(' ');
        else if (c == 'u' && i + 4 < json.size()) {
            long cp = std::strtol(json.substr(i + 1, 4).c_str(), nullptr, 16);
            out.push_back(cp > 0 && cp < 128 ? char(cp) : '?');
            i += 4;
        } else out.push_back(c);
    }
    return out;
}

inline NetCheck parse_net_check(const std::string& json) {
    NetCheck n;
    std::string c = detail::extract_slice(json, "check", '{', '}');
    if (c.empty()) return n;
    n.present = true;
    n.current = detail::extract_str(c, "current", "");
    n.latest = detail::extract_str(c, "latest", "");
    n.newer = detail::extract_bool(c, "newer", false);
    n.signed_hint = detail::extract_bool(c, "signed", false);
    n.notes = json_text(c, "notes");
    return n;
}

// The download job of update_net_status / update_net_download.
struct NetJob {
    bool present = false, running = false, done = false, ok = false, applying = false;
    std::string step, code, detail_text, apply_error;
    long long done_bytes = 0, total_bytes = 0;
};

inline NetJob parse_net_job(const std::string& json) {
    NetJob j;
    std::string o = detail::extract_slice(json, "job", '{', '}');
    if (o.empty()) return j;
    j.present = true;
    j.running = detail::extract_bool(o, "running", false);
    j.done = detail::extract_bool(o, "done", false);
    j.ok = detail::extract_bool(o, "ok", false);
    j.applying = detail::extract_bool(o, "applying", false);
    j.step = detail::extract_str(o, "step", "");
    j.code = detail::extract_str(o, "code", "");
    j.detail_text = detail::extract_str(o, "detail", "");
    j.apply_error = detail::extract_str(o, "apply_error", "");
    j.done_bytes = detail::extract_int(o, "done_bytes", 0);
    j.total_bytes = detail::extract_int(o, "total_bytes", 0);
    return j;
}

struct Job {
    bool present = false;
    std::string kind;  // check | apply | ""
    bool running = false, done = false, ok = false;
    std::string step, code, detail, version, target;
    long long done_bytes = 0, total_bytes = 0;
};

struct Snap {
    bool present = false;
    bool supported = false;
    std::string reason, running, active, trial, failed, state = "idle";
    bool can_rollback = false;
    std::string ver_a, ver_b;
    Job job;
    std::vector<Pkg> pkgs;
};

inline Snap parse_snap(const std::string& json) {
    Snap s;
    std::string o = detail::extract_slice(json, "update", '{', '}');
    if (o.empty()) return s;
    s.present = true;
    std::string job = detail::extract_slice(o, "job", '{', '}');
    std::string slots = detail::extract_slice(o, "slots", '{', '}');
    std::string pk = detail::extract_slice(o, "packages", '[', ']');
    std::string top = o;
    for (const std::string* part : {&job, &slots, &pk}) {
        size_t at = part->empty() ? std::string::npos : top.find(*part);
        if (at != std::string::npos) top.erase(at, part->size());
    }
    s.supported = detail::extract_bool(top, "supported", false);
    s.reason = detail::extract_str(top, "reason", "");
    s.running = detail::extract_str(top, "running", "");
    s.active = detail::extract_str(top, "active", "");
    s.trial = detail::extract_str(top, "trial", "");
    s.failed = detail::extract_str(top, "failed", "");
    s.state = detail::extract_str(top, "state", "idle");
    s.can_rollback = detail::extract_bool(top, "can_rollback", false);
    s.ver_a = detail::extract_str(detail::extract_slice(slots, "A", '{', '}'), "version", "");
    s.ver_b = detail::extract_str(detail::extract_slice(slots, "B", '{', '}'), "version", "");
    if (!job.empty()) {
        s.job.present = true;
        s.job.kind = detail::extract_str(job, "kind", "");
        s.job.running = detail::extract_bool(job, "running", false);
        s.job.done = detail::extract_bool(job, "done", false);
        s.job.ok = detail::extract_bool(job, "ok", false);
        s.job.step = detail::extract_str(job, "step", "");
        s.job.code = detail::extract_str(job, "code", "");
        s.job.detail = detail::extract_str(job, "detail", "");
        s.job.version = detail::extract_str(job, "version", "");
        s.job.target = detail::extract_str(job, "target", "");
        s.job.done_bytes = detail::extract_int(job, "done_bytes", 0);
        s.job.total_bytes = detail::extract_int(job, "total_bytes", 0);
    }
    for (const auto& p : detail::split_objects(pk)) {
        Pkg k;
        k.path = detail::extract_str(p, "path", "");
        k.version = detail::extract_str(p, "version", "");
        if (!k.path.empty()) s.pkgs.push_back(k);
    }
    return s;
}

// Why an update cannot start or failed, by the stable code of the daemon. Both texts are exact keys of the i18n table.
inline backupui::Why why_text(const std::string& code) {
    static const struct { const char* code; backupui::Why w; } t[] = {
        {"live_media", {"el sistema corre desde un USB o una ISO", "instala Aegis en el disco o cambia el archivo del USB"}},
        {"legacy_install", {"esta instalacion es de una version anterior", "haz un respaldo e instala de nuevo"}},
        {"safe_mode", {"el sistema esta en modo seguro", "sal del modo seguro y prueba otra vez"}},
        {"update_pending", {"hay una actualizacion sin confirmar", "reinicia o vuelve a la version anterior"}},
        {"bad_package", {"el paquete esta danado o incompleto", "usa otro paquete o bajalo de nuevo"}},
        {"no_space", {"no hay espacio libre en el disco", "libera espacio en el equipo"}},
        {"active_slot", {"el sistema no pudo elegir donde escribir", "reinicia y prueba otra vez"}},
        {"no_previous", {"no hay una version anterior", "actualiza primero"}},
        {"not_healthy", {"la version nueva todavia no esta sana", "espera un minuto"}},
        {"boot_state", {"no se pudo leer como arranco el sistema", "reinicia y prueba otra vez"}},
        {"not_allowed", {"ese lugar no esta permitido", "usa la carpeta AEGIS_UPDATE de un USB"}},
        {"no_efi", {"no se pudo abrir la parte de arranque", "reinicia y prueba otra vez"}},
        {"no_package", {"no hay actualizaciones en los USB", "pon la carpeta AEGIS_UPDATE en un USB"}},
        {"update_busy", {"ya hay un trabajo en marcha", "espera a que termine"}},
        {"no_answer", {"el servicio no contesto", "espera unos segundos y prueba otra vez"}},
        // wave 7D: the internet update
        {"source_private", {"GitHub no deja ver las versiones", "pide que publiquen la version en un lugar publico"}},
        {"no_network", {"no hay conexion a internet", "revisa el cable o el Wi-Fi y prueba otra vez"}},
        {"rate_limited", {"GitHub pide esperar", "prueba otra vez en una hora"}},
        {"bad_source", {"la direccion de GitHub no es valida", "usa otra direccion"}},
        {"bad_response", {"GitHub contesto algo raro", "prueba otra vez mas tarde"}},
        {"no_asset", {"la version no trae un paquete", "usa un USB"}},
        {"not_newer", {"el paquete no es mas nuevo", "no hace falta actualizar"}},
        {"too_big", {"el paquete es demasiado grande", "usa un USB"}},
        {"download_failed", {"se corto la descarga", "prueba otra vez"}},
        {"bad_signature", {"la firma del paquete no es buena", "no lo instales"}},
        {"canceled", {"se cancelo la descarga", "prueba otra vez"}},
        {"busy", {"ya hay un trabajo en marcha", "espera a que termine"}},
    };
    for (const auto& e : t) {
        if (code == e.code) return e.w;
    }
    return {"algo salio mal con el disco", "reinicia y prueba otra vez"};
}

class Ctl {
public:
    enum class View { MENU, PICK, WORK, CONFIRM, REBOOT, RESULT, FAILED, NET, NETDL, ISOCHK, ISOASK, ISOWORK };

    View view = View::MENU;
    int foc = 0;
    Snap snap;
    std::vector<Pkg> pkgs;
    std::string pick_path, pick_version;
    bool rollback = false;  // the REBOOT view is about going back, not about a new version
    bool failed = false;
    std::vector<Line> result;
    bool busy = false;
    bool auto_opened = false;  // opened by itself (the update failed), so closing it goes back to the home screen
    // 0.9.1: update with an ISO and the check at power-on
    isoui::AutoState aut;        // the daemon status, copied by the main loop (set_auto) and by the row below
    bool want_explorer = false;  // the row "Actualizar con una ISO" was accepted: the main loop opens the file explorer
    bool from_installer = false; // opened by the boot installer (live): closing goes back to it
    bool live = false;           // the ISO update of the boot installer: it writes to a disk, not to this system
    std::string iso_path;
    isoui::Job ijob;

    // from_failed: opened by itself because the daemon says the new version did not start.
    void open(Env& e, bool from_failed) {
        view = from_failed ? View::FAILED : View::MENU;
        auto_opened = from_failed;
        from_installer = false;
        live = false;
        foc = 0;
        busy = false;
        polling = false;
        poll_at = 0;
        refresh(e);
    }

    bool working() const { return view == View::WORK || view == View::NETDL || view == View::ISOCHK || view == View::ISOWORK; }

    void set_auto(const isoui::AutoState& a) { aut = a; }

    // Camino B: an .iso file chosen in the explorer. Checks it (mount, signature, files) before asking.
    void open_iso_file(Env& e, const std::string& path) {
        iso_path = path;
        live = false;
        from_installer = false;
        auto_opened = false;
        ijob = isoui::Job();
        failed = false;
        view = View::ISOCHK;
        foc = 0;
        ipoll_at = 0;
        ifresh = true;
        send(e, "{\"cmd\":\"update_iso_check\",\"path\":\"" + esc(path) + "\"}", [this](const std::string& raw) { iso_started(raw); });
    }

    // Camino A: the boot installer updates the disk in place (data is kept). dev is e.g. /dev/sda.
    void open_iso_install(Env& e, const std::string& dev, bool allow_unsigned) {
        iso_path.clear();
        live = true;
        from_installer = true;
        auto_opened = false;
        ijob = isoui::Job();
        failed = false;
        view = View::ISOWORK;
        foc = 0;
        ipoll_at = 0;
        ifresh = true;
        send(e, "{\"cmd\":\"update_iso_apply\",\"install_dev\":\"" + esc(dev) + "\"" + (allow_unsigned ? ",\"allow_unsigned\":true" : "") + "}",
             [this](const std::string& raw) { iso_started(raw); });
    }

    // Merges a status answer that came from the outside (the main loop) so the menu shows the current state.
    void set_status(const Snap& s) {
        if (s.present && !busy) snap = s;
    }

    std::string title() const {
        switch (view) {
            case View::MENU: return snap.state == "testing" ? "Probando la version nueva" : "Actualizar el sistema";
            case View::PICK: return "Elige una actualizacion";
            case View::WORK: return "Actualizando";
            case View::CONFIRM: return "Volver a la version anterior?";
            case View::REBOOT: return rollback ? "Listo para volver" : "Listo para probar";
            case View::RESULT: return failed ? "No se pudo terminar" : "Listo";
            case View::FAILED: return "La actualizacion fallo";
            case View::NET: return "Buscar en internet";
            case View::NETDL: return "Bajando la actualizacion";
            case View::ISOCHK: return "Revisando la ISO";
            case View::ISOASK: return "Actualizar con esta ISO";
            case View::ISOWORK: return "Actualizando con la ISO";
        }
        return "";
    }

    std::string subtitle() const {
        switch (view) {
            case View::MENU:
                if (!snap.present) return "Mirando el estado...";
                if (!snap.supported) return backupui_text(snap.reason);
                return "Pon la carpeta AEGIS_UPDATE en un USB y busca.";
            case View::PICK: return pkgs.empty() ? "" : "Se instala en el espacio libre. Lo actual no se toca.";
            case View::CONFIRM: return "Se prueba una vez. Si no arranca, vuelve sola.";
            case View::FAILED: return "Volvimos a la version anterior. No perdiste tus datos.";
            default: return "";
        }
    }

    std::string note() const {
        switch (view) {
            case View::WORK: return "No saques el USB ni apagues el equipo.";
            case View::PICK: {
                bool bad = false, good = false;
                for (const auto& p : pkgs) {
                    if (p.sig == "bad_signature") bad = true;
                    if (p.sig == "valid") good = true;
                }
                if (bad) return "Cuidado: hay un paquete con firma mala. No se instala.";
                if (good) return "Los paquetes firmados por AegisOS son de confianza.";
                return "Instala solo paquetes que hiciste tu: no tienen firma.";
            }
            case View::MENU: return snap.state == "testing" ? "Si todo va bien, se confirma sola en un minuto." : "";
            case View::NETDL: return "No apagues el equipo. Atras vuelve y la descarga sigue.";
            case View::ISOWORK: return "No saques el USB ni apagues el equipo.";
            case View::ISOASK: return live ? "Tus datos no se tocan." : "Se instala en el espacio libre. Lo actual no se toca.";
            default: return "";
        }
    }

    std::string hint() const {
        if (view == View::ISOCHK || view == View::ISOWORK) return "Espera a que termine";
        if (view == View::WORK) return can_leave_work() ? "Sin avance. Atras para salir (el trabajo sigue en el equipo)" : "Espera a que termine";
        return "Arriba/Abajo mover  |  Aceptar elegir  |  Atras volver";
    }

    std::vector<Item> items() const {
        std::vector<Item> v;
        switch (view) {
            case View::MENU:
                if (snap.supported && snap.state == "pending_reboot") {
                    v.push_back({"Reiniciar para probar", "", false});
                } else if (snap.supported && snap.state != "testing") {
                    v.push_back({"Buscar actualizacion en el USB", "", false});
                    v.push_back({"Buscar en internet", "", false});
                    v.push_back({"Actualizar con una ISO", "", false});
                    v.push_back({"Buscar actualizaciones al encender", aut.enabled ? "Si" : "No", false});
                    v.push_back({"Ultima busqueda", isoui::auto_text(aut), true});
                    v.push_back({"Volver a la version anterior", snap.can_rollback ? "" : "No hay otra version", !snap.can_rollback});
                } else if (snap.supported && snap.state == "testing") {
                    v.push_back({"Todo bien: confirmar la version nueva", "", false});
                }
                v.push_back({"Volver", "", false});
                break;
            case View::PICK:
                for (const auto& p : pkgs) v.push_back({"Version " + p.version, sig_text(p.sig), p.sig == "bad_signature"});
                v.push_back({"Volver", "", false});
                break;
            case View::NET:
                if (net.present && net.newer) v.push_back({"Descargar e instalar", "", false});
                v.push_back({"Volver", "", false});
                break;
            case View::NETDL:
                v.push_back({"Volver", "", false});
                break;
            case View::CONFIRM:
                v.push_back({"Volver a la anterior", "", false});
                v.push_back({"Cancelar", "", false});
                break;
            case View::REBOOT:
                v.push_back({"Reiniciar ahora", "", false});
                v.push_back({"Mas tarde", "", false});
                break;
            case View::RESULT:
                v.push_back({"Cerrar", "", false});
                break;
            case View::FAILED:
                v.push_back({"Entendido", "", false});
                break;
            case View::ISOASK:
                v.push_back({"Actualizar ahora", "", false});
                v.push_back({"Cancelar", "", false});
                break;
            case View::ISOCHK: case View::ISOWORK: case View::WORK: break;
        }
        return v;
    }

    std::vector<Line> body() const {
        std::vector<Line> v;
        switch (view) {
            case View::MENU:
                if (snap.present && snap.supported) {
                    v.push_back({"Version activa: " + ver_of(snap.active), 0});
                    std::string other = snap.active == "A" ? "B" : "A";
                    std::string ov = ver_of(other);
                    if (!ov.empty()) v.push_back({"Version anterior: " + ov, 0});
                    if (snap.state == "pending_reboot") v.push_back({"Hay una actualizacion lista. Reinicia para probarla.", 1});
                    if (snap.state == "testing") v.push_back({"Probando la version nueva...", 1});
                    if (aut.enabled && aut.newer && !aut.latest.empty()) v.push_back({"Hay una version nueva: " + aut.latest, 1});
                }
                break;
            case View::WORK:
                v.push_back({snap.job.step == "verify" ? "Revisando que el paquete este completo."
                             : snap.job.step == "activate" ? "Dejando todo listo para probar."
                                                           : "Copiando la version nueva al disco.", 0});
                v.push_back({"Durante unos minutos no hay version anterior.", 1});
                v.push_back({"Avance: " + std::to_string(percent()) + " %", 0});
                break;
            case View::REBOOT:
                if (live) {
                    v.push_back({"Listo. Tus datos no se tocaron.", 3});
                    v.push_back({"Quita el pendrive y reinicia para probar la version nueva.", 0});
                    break;
                }
                v.push_back({rollback ? "Se va a arrancar la version anterior." : "La version nueva ya esta en el disco.", 0});
                v.push_back({"Al reiniciar se prueba una sola vez.", 1});
                v.push_back({"Si no arranca bien, vuelve sola a la anterior.", 1});
                break;
            case View::RESULT: v = result; break;
            case View::FAILED:
                v.push_back({"La version nueva no arranco bien.", 2});
                v.push_back({"Se volvio a la version anterior.", 3});
                break;
            case View::NET:
                v.push_back({"Version instalada: " + (net.current.empty() ? std::string("?") : net.current), 0});
                if (net.present && net.newer) {
                    v.push_back({"Hay una version nueva: " + net.latest, 1});
                    std::string first = net.notes.substr(0, net.notes.find('\n'));
                    if (!first.empty()) v.push_back({first.substr(0, 90), 0});
                    v.push_back(net.signed_hint ? Line{"El paquete trae la firma de AegisOS.", 3}
                                                : Line{"No se ve la firma. Se revisa al bajar y sin firma buena no se instala.", 1});
                } else {
                    v.push_back({"Ya tienes la ultima version.", 3});
                }
                break;
            case View::NETDL:
                v.push_back({net_step_text(), 0});
                v.push_back({"Avance: " + std::to_string(net_percent()) + " %", 0});
                break;
            case View::ISOCHK:
                v.push_back({isoui::step_text(ijob.step), 0});
                break;
            case View::ISOASK:
                v.push_back({"Firma valida.", 3});
                v.push_back({"Version de la ISO: " + ijob.to_version, 0});
                if (!ijob.from_version.empty()) v.push_back({"Tu version: " + ijob.from_version, 0});
                break;
            case View::ISOWORK:
                v.push_back({isoui::step_text(ijob.step), 0});
                v.push_back({"Avance: " + std::to_string(ijob.percent) + " %", 0});
                break;
            default: break;
        }
        return v;
    }

    int percent() const {
        if (view == View::NETDL) return net_percent();
        if (view == View::ISOWORK) return ijob.percent;
        const Job& j = snap.job;
        if (j.total_bytes <= 0) return j.done ? 100 : 0;
        long long p = j.done_bytes * 100 / j.total_bytes;
        return int(std::max(0LL, std::min(100LL, p)));
    }

    int item_count() const { return int(items().size()); }

    void set_focus(int i) {
        int n = item_count();
        if (n > 0) foc = std::max(0, std::min(i, n - 1));
    }

    // Returns true when the whole screen must close.
    bool on_dir(const std::string& dir, Env& e) {
        if (dir == "back") {
            switch (view) {
                case View::MENU: return true;
                case View::FAILED: ack(e); return true;
                case View::WORK:
                    if (can_leave_work()) { home(); return false; }
                    if (e.toast) e.toast("Espera a que termine");
                    return false;
                case View::RESULT: if (from_installer) return leave_iso(); home(); return false;
                case View::PICK: case View::CONFIRM: home(); return false;
                case View::REBOOT: home(); return false;
                case View::NET: case View::NETDL: home(); return false;  // the download goes on in the daemon
                case View::ISOASK: return leave_iso();
                case View::ISOCHK: case View::ISOWORK:
                    if (e.toast) e.toast("Espera a que termine");
                    return false;
            }
            return false;
        }
        int n = item_count();
        if (n <= 0 || view == View::WORK || view == View::ISOCHK || view == View::ISOWORK) return false;
        if (dir == "up") foc = (foc + n - 1) % n;
        else if (dir == "down") foc = (foc + 1) % n;
        return false;
    }

    // Returns true when the whole screen must close.
    bool on_accept(Env& e) {
        if (busy) return false;
        switch (view) {
            case View::MENU: {
                const auto its = items();
                if (foc >= int(its.size())) return true;
                const std::string& l = its[foc].label;
                if (l == "Reiniciar para probar") { view = View::REBOOT; rollback = false; foc = 0; return false; }
                if (l == "Buscar actualizacion en el USB") { find(e); return false; }
                if (l == "Buscar en internet") { net_check(e); return false; }
                if (l == "Actualizar con una ISO") { want_explorer = true; return false; }
                if (l == "Buscar actualizaciones al encender") { toggle_auto(e); return false; }
                if (l == "Ultima busqueda") return false;
                if (l == "Todo bien: confirmar la version nueva") { confirm_good(e); return false; }
                if (l == "Volver a la version anterior") {
                    if (!snap.can_rollback) { if (e.toast) e.toast("No hay otra version guardada"); return false; }
                    view = View::CONFIRM; foc = 0; return false;
                }
                return true;
            }
            case View::NET:
                if (net.present && net.newer && foc == 0) { net_download(e); return false; }
                home();
                return false;
            case View::NETDL: home(); return false;
            case View::ISOASK:
                if (foc == 0) { iso_apply_file(e); return false; }
                return leave_iso();
            case View::ISOCHK: case View::ISOWORK: return false;
            case View::PICK:
                if (foc >= int(pkgs.size())) { home(); return false; }
                if (pkgs[foc].sig == "bad_signature") {
                    if (e.toast) e.toast("Firma mala: no se instala");
                    return false;
                }
                pick_path = pkgs[foc].path;
                pick_version = pkgs[foc].version;
                apply(e);
                return false;
            case View::CONFIRM:
                if (foc == 0) go_back(e);
                else home();
                return false;
            case View::REBOOT:
                if (foc == 0) {
                    if (e.toast) e.toast("Reiniciando...");
                    send(e, R"({"cmd":"update_reboot"})", [](const std::string&) {});
                    return false;
                }
                return true;
            case View::RESULT: if (from_installer) return leave_iso(); home(); return false;
            case View::FAILED: ack(e); return true;
            case View::WORK: return false;
        }
        return false;
    }

    // Called every frame while the modal is open: asks how far the job is, about once per 700 ms.
    void tick(long long now_ms, Env& e) {
        now = now_ms;
        if (view == View::NETDL) { net_tick(now_ms, e); return; }
        if (view == View::ISOCHK || view == View::ISOWORK) { iso_tick(now_ms, e); return; }
        if (view != View::WORK) return;
        if (fresh) { last_good = last_move = now_ms; fresh = false; }
        if (now_ms - last_good > kNoAnswerMs) { fail("no_answer", ""); return; }
        if (polling || now_ms < poll_at) return;
        poll_at = now_ms + 700;
        if (!e.post) {
            on_answer(e.rpc ? e.rpc(R"({"cmd":"update_status"})") : "");
            return;
        }
        polling = true;
        if (!e.post(R"({"cmd":"update_status"})", [this](const std::string& raw) {
                polling = false;
                on_answer(raw);
            }))
            polling = false;
    }

    bool can_leave_work() const { return view == View::WORK && !fresh && now - last_move >= kStuckMs; }

private:
    static constexpr long long kNoAnswerMs = 20000, kStuckMs = 60000;
    long long now = 0, last_good = 0, last_move = 0, last_bytes = -1, poll_at = 0;
    bool fresh = false, polling = false;

    static std::string backupui_text(const std::string& reason) {
        if (reason.empty()) return "Esta instalacion no se puede actualizar.";
        return std::string("No se puede actualizar: ") + why_text(reason).because;
    }

    std::string ver_of(const std::string& slot) const {
        const std::string& v = slot == "A" ? snap.ver_a : snap.ver_b;
        return v;
    }

    void home() {
        view = View::MENU;
        foc = 0;
        rollback = false;
    }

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

    void refresh(Env& e) {
        send(e, R"({"cmd":"update_status"})", [this](const std::string& raw) {
            Snap s = parse_snap(raw);
            if (s.present) snap = s;
            // The first answer decides whether the "it failed" notice is still true.
            if (view == View::FAILED && snap.present && snap.state != "failed") view = View::MENU;
        });
    }

    void ack(Env& e) { send(e, R"({"cmd":"update_ack_failed"})", [](const std::string&) {}); }

    // ---- wave 7D: look for a new version on the internet (GitHub Releases) ----------------------------------
    NetCheck net;
    NetJob netjob;
    long long net_poll_at = 0, net_last_good = 0;
    bool net_polling = false, net_fresh = false;

    static std::string sig_text(const std::string& s) {
        if (s == "valid") return "Firmado por AegisOS";
        if (s == "unsigned") return "Sin firma";
        if (s == "bad_signature") return "Firma mala: no instalar";
        return "";
    }

    int net_percent() const {
        if (netjob.total_bytes <= 0) return netjob.done ? 100 : 0;
        long long p = netjob.done_bytes * 100 / netjob.total_bytes;
        return int(std::max(0LL, std::min(100LL, p)));
    }

    std::string net_step_text() const {
        if (netjob.step == "check") return "Mirando cual es la ultima version.";
        if (netjob.step == "extract") return "Abriendo el paquete.";
        if (netjob.step == "verify") return "Revisando la firma y que este completo.";
        if (netjob.step == "apply") return "Escribiendo la version nueva en el disco.";
        return "Bajando el paquete de internet.";
    }

    void net_check(Env& e) {
        if (e.busy_toast) e.busy_toast("Buscando en internet...");
        send(e, R"({"cmd":"update_net_check"})", [this, &e](const std::string& raw) {
            if (e.clear_toast) e.clear_toast();
            if (raw.empty()) { fail("no_answer", ""); return; }
            if (!detail::extract_bool(raw, "ok", false)) {
                fail(detail::extract_str(raw, "error", "io_error"), "");
                return;
            }
            net = parse_net_check(raw);
            if (!net.present) { fail("bad_response", ""); return; }
            view = View::NET;
            foc = 0;
        });
    }

    void net_download(Env& e) {
        send(e, R"({"cmd":"update_net_download","apply":true})", [this](const std::string& raw) {
            if (raw.empty()) { fail("no_answer", ""); return; }
            if (!detail::extract_bool(raw, "ok", false)) {
                fail(detail::extract_str(raw, "error", "io_error"), "");
                return;
            }
            netjob = parse_net_job(raw);
            view = View::NETDL;
            foc = 0;
            net_poll_at = 0;
            net_fresh = true;
        });
    }

    void net_tick(long long now_ms, Env& e) {
        if (net_fresh) { net_last_good = now_ms; net_fresh = false; }
        if (now_ms - net_last_good > kNoAnswerMs) { fail("no_answer", ""); return; }
        if (net_polling || now_ms < net_poll_at) return;
        net_poll_at = now_ms + 700;
        auto on = [this](const std::string& raw) {
            net_polling = false;
            net_answer(raw);
        };
        if (!e.post) { on(e.rpc ? e.rpc(R"({"cmd":"update_net_status"})") : ""); return; }
        net_polling = true;
        if (!e.post(R"({"cmd":"update_net_status"})", on)) net_polling = false;
    }

    void net_answer(const std::string& raw) {
        if (view != View::NETDL || raw.empty()) return;
        NetJob j = parse_net_job(raw);
        if (!j.present) return;
        net_last_good = now;
        netjob = j;
        if (!j.done) return;
        if (!j.ok) { fail(j.code.empty() ? "download_failed" : j.code, j.detail_text); return; }
        if (!j.apply_error.empty()) { fail(j.apply_error, ""); return; }
        // The package is checked and the daemon writes it into the free space: follow it like a USB update.
        view = View::WORK;
        foc = 0;
        poll_at = 0;
        fresh = true;
        last_bytes = -1;
    }

    // ---- 0.9.1: update with an ISO (update_iso_*) ---------------------------------------------------------------
    long long ipoll_at = 0, ilast_good = 0;
    bool ipolling = false, ifresh = false;

    bool leave_iso() {
        bool back_to_installer = from_installer;
        live = false;
        from_installer = false;
        if (back_to_installer) return true;  // the main loop goes back to the installer
        home();
        return false;
    }

    void iso_fail(const std::string& code) {
        failed = true;
        result.clear();
        result.push_back({isoui::error_text(code), 2});
        view = View::RESULT;
        foc = 0;
    }

    void iso_started(const std::string& raw) {
        if (raw.empty()) { iso_fail("no_answer"); return; }
        if (!detail::extract_bool(raw, "ok", false)) { iso_fail(detail::extract_str(raw, "error", "io_error")); return; }
        ijob = isoui::parse_job(raw);
        ipoll_at = 0;
        ifresh = true;
    }

    void iso_apply_file(Env& e) {
        view = View::ISOWORK;
        foc = 0;
        ijob.done = false;
        ijob.percent = 0;
        ijob.step = "";
        ipoll_at = 0;
        ifresh = true;
        send(e, "{\"cmd\":\"update_iso_apply\",\"path\":\"" + esc(iso_path) + "\"}", [this](const std::string& raw) { iso_started(raw); });
    }

    void iso_tick(long long now_ms, Env& e) {
        now = now_ms;
        if (ifresh) { ilast_good = now_ms; ifresh = false; }
        if (now_ms - ilast_good > kNoAnswerMs) { iso_fail("no_answer"); return; }
        if (ipolling || busy || now_ms < ipoll_at) return;
        ipoll_at = now_ms + 700;
        auto on = [this](const std::string& raw) {
            ipolling = false;
            iso_answer(raw);
        };
        if (!e.post) { on(e.rpc ? e.rpc(R"({"cmd":"update_iso_status"})") : ""); return; }
        ipolling = true;
        if (!e.post(R"({"cmd":"update_iso_status"})", on)) ipolling = false;
    }

    void iso_answer(const std::string& raw) {
        if (raw.empty() || (view != View::ISOCHK && view != View::ISOWORK)) return;
        isoui::Job j = isoui::parse_job(raw);
        if (!j.present) return;
        ilast_good = now;
        ijob = j;
        if (!j.done) return;
        if (!j.ok) { iso_fail(j.code.empty() ? "io_error" : j.code); return; }
        foc = 0;
        if (view == View::ISOCHK) { view = View::ISOASK; return; }
        rollback = false;
        view = View::REBOOT;
    }

    void toggle_auto(Env& e) {
        const bool nv = !aut.enabled;
        send(e, std::string("{\"cmd\":\"update_auto_set\",\"enabled\":") + (nv ? "true}" : "false}"), [this, nv](const std::string& raw) {
            if (!detail::extract_bool(raw, "ok", false)) return;
            std::string a = detail::extract_slice(raw, "auto", '{', '}');
            aut = a.empty() ? isoui::AutoState() : isoui::parse_auto_obj(a);
            if (a.empty()) aut.enabled = nv;
        });
    }

    void confirm_good(Env& e) {
        send(e, R"({"cmd":"update_confirm"})", [this, &e](const std::string& raw) {
            if (e.toast) e.toast(detail::extract_bool(raw, "ok", false) ? "Version confirmada. Gracias." : "No se pudo confirmar todavia");
            Snap s = parse_snap(raw);
            if (s.present) snap = s;
        });
    }

    // Asks update_pkg_sig for each package, one after the other, so the list can say who signed it.
    void sign_next(Env& e, size_t i) {
        if (i >= pkgs.size()) return;
        send(e, "{\"cmd\":\"update_pkg_sig\",\"path\":\"" + esc(pkgs[i].path) + "\"}", [this, &e, i](const std::string& raw) {
            if (i < pkgs.size()) pkgs[i].sig = detail::extract_str(raw, "signature", "unsigned");
            sign_next(e, i + 1);
        });
    }

    void find(Env& e) {
        if (e.busy_toast) e.busy_toast("Buscando actualizaciones...");
        send(e, R"({"cmd":"update_list"})", [this, &e](const std::string& raw) {
            if (e.clear_toast) e.clear_toast();
            if (raw.empty()) { fail("no_answer", ""); return; }
            Snap s = parse_snap(raw);
            if (s.present) snap = s;
            pkgs = s.pkgs;
            if (pkgs.empty()) { fail("no_package", ""); return; }
            view = View::PICK;
            foc = 0;
            sign_next(e, 0);
        });
    }

    void apply(Env& e) {
        std::string req = "{\"cmd\":\"update_apply\",\"path\":\"" + esc(pick_path) + "\"}";
        send(e, req, [this](const std::string& raw) {
            if (raw.empty()) { fail("no_answer", ""); return; }
            Snap s = parse_snap(raw);
            if (!detail::extract_bool(raw, "ok", false)) {
                fail(!s.job.code.empty() ? s.job.code : detail::extract_str(raw, "error", "io_error"), s.job.detail);
                return;
            }
            if (s.present) snap = s;
            view = View::WORK;
            foc = 0;
            poll_at = 0;
            fresh = true;
            last_bytes = -1;
        });
    }

    void go_back(Env& e) {
        send(e, R"({"cmd":"update_rollback"})", [this](const std::string& raw) {
            if (raw.empty()) { fail("no_answer", ""); return; }
            Snap s = parse_snap(raw);
            if (!detail::extract_bool(raw, "ok", false)) {
                fail(detail::extract_str(raw, "error", "io_error"), "");
                return;
            }
            if (s.present) snap = s;
            rollback = true;
            view = View::REBOOT;
            foc = 0;
        });
    }

    static std::string esc(const std::string& s) {
        std::string o;
        for (char c : s) {
            if (c == '"' || c == '\\') { o.push_back('\\'); o.push_back(c); }
            else if (static_cast<unsigned char>(c) < 0x20) o.push_back(' ');
            else o.push_back(c);
        }
        return o;
    }

    void on_answer(const std::string& raw) {
        if (view != View::WORK || raw.empty()) return;
        Snap s = parse_snap(raw);
        if (!s.present) return;
        // Wave 7D: the download already wrote the package (nothing to wait for): ready to restart.
        if (s.state == "pending_reboot" && (!s.job.present || s.job.kind == "apply")) {
            rollback = false;
            view = View::REBOOT;
            foc = 0;
            return;
        }
        // The daemon forgot our job (it restarted): nothing will ever finish.
        if (!s.job.present || s.job.kind != "apply") { if (!s.job.present && !s.job.running) fail("no_answer", ""); return; }
        last_good = now;
        if (s.job.done_bytes != last_bytes) { last_bytes = s.job.done_bytes; last_move = now; }
        snap = s;
        if (!s.job.done) return;
        if (!s.job.ok) { fail(s.job.code.empty() ? "io_error" : s.job.code, s.job.detail); return; }
        rollback = false;
        view = View::REBOOT;
        foc = 0;
    }

    void fail(const std::string& code, const std::string& detail_text) {
        failed = true;
        result.clear();
        backupui::Why w = why_text(code);
        result.push_back({std::string("Fallo porque ") + w.because, 2});
        if (!detail_text.empty() && code != "no_space") result.push_back({detail_text, 0});
        result.push_back({std::string("Haz esto: ") + w.todo, 1});
        result.push_back({"No se cambio la version que usas.", 0});
        view = View::RESULT;
        foc = 0;
    }
};

}  // namespace updateui
}  // namespace aegis
