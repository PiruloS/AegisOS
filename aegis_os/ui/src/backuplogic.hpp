#pragma once
// Backup / restore to a USB drive and the safe-mode screen (wave 4a). One modal with several views:
//   MENU (Settings > Arcade and ROMs > "Respaldar y restaurar (USB)"), SAFE (opens by itself when the daemon says
//   status.safe_mode.active), WORK (a job runs: progress bar), PICK (list of backups), CONFIRM (what a restore
//   replaces), RESULT (what happened and, if it failed, "Fallo porque ...: haz ...").
// This file has no SDL: the logic is tested by tests/test_backup.cpp. Drawing is in backupscreens.hpp.
// Every text is Spanish and goes through i18n.hpp when drawn (tests/test_i18n.py checks the table).
// Daemon commands used: backup_usb, backup_status, backup_list, restore_plan, restore_apply, safe_mode_clear,
// diag_export, power_action (see docs/handover/w4a.md). The jobs run in the daemon; the TV starts one and polls
// backup_status, so the drawing thread never waits for a copy (calls go through Env::post, the background lane).

#include "status.hpp"

#include <algorithm>
#include <functional>
#include <string>
#include <vector>

namespace aegis {
namespace backupui {

struct Job {
    bool present = false;  // the answer carried a "backup" object
    std::string kind;      // backup | plan | restore | "" (no job yet)
    bool running = false;
    bool done = false;
    bool ok = false;
    long long done_bytes = 0, total_bytes = 0;
    std::string code, detail;
    long long need_mb = 0, free_mb = 0;
    // backup result
    std::string dir, name;
    int files = 0;
    long long bytes = 0;
    int skipped = 0;
    // plan result
    bool has_plan = false;
    int replace = 0, add = 0, same = 0, plan_files = 0;
    std::vector<std::string> examples;
    int plan_skipped = 0;
    std::string pin_change;  // "on" | "off" | "": the restore would turn the PIN requirement on or off
    // restore result
    bool has_restore = false;
    int restored = 0, replaced = 0, added = 0;
};

inline Job parse_job(const std::string& json) {
    Job j;
    std::string o = detail::extract_slice(json, "backup", '{', '}');
    if (o.empty()) return j;
    j.present = true;
    // The plan and restore objects carry fields with the same names ("files", "dir"): cut them out first.
    std::string plan = detail::extract_slice(o, "plan", '{', '}');
    std::string rest = detail::extract_slice(o, "restore", '{', '}');
    std::string top = o;
    for (const std::string* part : {&plan, &rest}) {
        size_t at = part->empty() ? std::string::npos : top.find(*part);
        if (at != std::string::npos) top.erase(at, part->size());
    }
    j.kind = detail::extract_str(top, "kind", "");
    j.running = detail::extract_bool(top, "running", false);
    j.done = detail::extract_bool(top, "done", false);
    j.ok = detail::extract_bool(top, "ok", false);
    j.done_bytes = detail::extract_int(top, "done_bytes", 0);
    j.total_bytes = detail::extract_int(top, "total_bytes", 0);
    j.code = detail::extract_str(top, "code", "");
    j.detail = detail::extract_str(top, "detail", "");
    j.need_mb = detail::extract_int(top, "need_mb", 0);
    j.free_mb = detail::extract_int(top, "free_mb", 0);
    j.dir = detail::extract_str(top, "dir", "");
    j.name = detail::extract_str(top, "name", "");
    j.files = int(detail::extract_int(top, "files", 0));
    j.bytes = detail::extract_int(top, "bytes", 0);
    j.skipped = int(detail::split_strings(detail::extract_slice(top, "skipped", '[', ']')).size());
    if (!plan.empty()) {
        j.has_plan = true;
        j.replace = int(detail::extract_int(plan, "replace", 0));
        j.add = int(detail::extract_int(plan, "add", 0));
        j.same = int(detail::extract_int(plan, "same", 0));
        j.plan_files = int(detail::extract_int(plan, "files", 0));
        j.examples = detail::split_strings(detail::extract_slice(plan, "examples", '[', ']'));
        j.plan_skipped = int(detail::split_strings(detail::extract_slice(plan, "skipped", '[', ']')).size());
        j.pin_change = detail::extract_str(plan, "pin_change", "");
        if (j.name.empty()) j.name = detail::extract_str(plan, "name", "");
        if (j.dir.empty()) j.dir = detail::extract_str(plan, "dir", "");
    }
    if (!rest.empty()) {
        j.has_restore = true;
        j.restored = int(detail::extract_int(rest, "restored", 0));
        j.replaced = int(detail::extract_int(rest, "replaced", 0));
        j.added = int(detail::extract_int(rest, "added", 0));
    }
    return j;
}

struct Info {
    std::string dir, name, kind;  // kind: usb | undo
    int files = 0;
    long long bytes = 0;
    bool valid = false;
};

inline std::vector<Info> parse_list(const std::string& json) {
    std::vector<Info> v;
    for (const auto& o : detail::split_objects(detail::extract_slice(json, "backups", '[', ']'))) {
        Info b;
        b.dir = detail::extract_str(o, "dir", "");
        b.name = detail::extract_str(o, "name", "");
        b.kind = detail::extract_str(o, "kind", "usb");
        b.files = int(detail::extract_int(o, "files", 0));
        b.bytes = detail::extract_int(o, "bytes", 0);
        b.valid = detail::extract_bool(o, "valid", false);
        if (!b.dir.empty()) v.push_back(b);
    }
    return v;
}

// status.safe_mode is parsed by status.hpp (DaemonStatus::safe_mode / safe_reason).

// Why something failed and what to do, by the stable code of the daemon. Both texts are exact keys of the i18n table.
struct Why {
    const char* because;
    const char* todo;
};

inline Why why_text(const std::string& code) {
    static const struct { const char* code; Why w; } t[] = {
        {"no_usb", {"no hay un USB conectado", "conecta un USB y prueba otra vez"}},
        {"no_space", {"no hay espacio libre", "libera espacio o usa otro USB"}},
        {"read_only", {"el USB esta en solo lectura", "quita el seguro del USB o usa otro"}},
        {"no_permission", {"no hay permiso para escribir ahi", "usa otro USB"}},
        {"not_allowed", {"ese lugar no esta permitido", "usa un USB conectado"}},
        {"bad_checksum", {"el respaldo esta danado", "usa otro respaldo o haz uno nuevo"}},
        {"missing_file", {"al respaldo le falta un archivo", "usa otro respaldo o haz uno nuevo"}},
        {"bad_backup", {"el respaldo no es valido", "usa otro respaldo"}},
        {"nothing_to_backup", {"no hay datos guardados todavia", "juega algo y vuelve a probar"}},
        {"nothing_to_restore", {"el respaldo no trae nada para este equipo", "usa otro respaldo"}},
        {"no_plan", {"primero hay que revisar el respaldo", "elige el respaldo otra vez"}},
        {"backup_busy", {"ya hay un trabajo en marcha", "espera a que termine"}},
        {"no_answer", {"el servicio no contesto", "espera unos segundos y prueba otra vez"}},
    };
    for (const auto& e : t) {
        if (code == e.code) return e.w;
    }
    return {"algo salio mal con el disco", "revisa el USB y prueba otra vez"};
}

struct Env {
    std::function<std::string(const std::string&)> rpc;  // used only when post is empty (tests)
    std::function<void(const std::string&)> toast;
    // Sends in the background; the callback runs later on the main thread with the answer ("" = no answer).
    // Returns false when the same request is already running.
    std::function<bool(const std::string&, std::function<void(const std::string&)>)> post;
    std::function<void(const std::string&)> busy_toast;
    std::function<void()> clear_toast;  // drops a busy message that is still up
};

struct Item {
    std::string label;
    std::string value;
    bool dim = false;
};

struct Line {
    std::string text;
    int level = 0;  // 0 plain, 1 notice (gold), 2 failure (red), 3 good (green)
};

class Ctl {
public:
    enum class View { MENU, SAFE, WORK, PICK, CONFIRM, RESULT };

    View view = View::MENU;
    int foc = 0;
    bool safe = false;  // opened by safe mode: the menu is the safe-mode menu
    std::string safe_reason;
    Job job;
    std::vector<Info> list;
    std::string pick_dir, pick_name;
    std::string work_kind;
    bool failed = false;
    std::vector<Line> result;
    bool busy = false;  // a call is in the air: accepts are ignored

    void open(Env& e, bool safe_mode, const std::string& reason) {
        (void)e;
        safe = safe_mode;
        safe_reason = reason;
        view = safe ? View::SAFE : View::MENU;
        foc = 0;
        busy = false;
        poll_at = 0;
        polling = false;
    }

    bool working() const { return view == View::WORK; }

    std::string title() const {
        switch (view) {
            case View::MENU: return "Respaldar y restaurar";
            case View::SAFE: return "Modo seguro";
            case View::WORK:
                return work_kind == "backup" ? "Haciendo el respaldo" : (work_kind == "plan" ? "Revisando el respaldo" : "Restaurando");
            case View::PICK: return "Elige un respaldo";
            case View::CONFIRM: return "Restaurar este respaldo?";
            case View::RESULT: return failed ? "No se pudo terminar" : (work_kind == "backup" ? "Respaldo listo" : "Restauracion lista");
        }
        return "";
    }

    std::string subtitle() const {
        switch (view) {
            case View::MENU: return "Copia tus partidas y ajustes a un USB, o vuelve a ponerlos.";
            case View::SAFE:
                if (safe_reason == "crash_loop") return "La pantalla se cerro varias veces seguidas. Se puso el aspecto normal.";
                if (safe_reason == "boot_option") return "Arrancaste en modo seguro.";
                return "El sistema arranco en modo seguro.";
            case View::PICK: return list.empty() ? "" : "Los mas nuevos van primero.";
            case View::CONFIRM: return pick_name;
            default: return "";
        }
    }

    std::string note() const {
        switch (view) {
            case View::SAFE: return "Tus juegos y ajustes siguen en el equipo.";
            case View::MENU: return "La clave del control y las claves de Wi-Fi no se copian.";
            case View::WORK: return "No saques el USB ni apagues el equipo.";
            default: return "";
        }
    }

    std::string hint() const {
        switch (view) {
            case View::WORK: return can_leave_work() ? "Sin avance. Atras para salir (el trabajo sigue en el equipo)" : "Espera a que termine";
            case View::SAFE: return "Arriba/Abajo mover  |  Aceptar elegir  |  Atras seguir en modo seguro";
            default: return "Arriba/Abajo mover  |  Aceptar elegir  |  Atras volver";
        }
    }

    std::vector<Item> items() const {
        std::vector<Item> v;
        switch (view) {
            case View::MENU:
                v.push_back({"Respaldar ahora en USB", "", false});
                v.push_back({"Restaurar desde USB", "", false});
                v.push_back({"Volver", "", false});
                break;
            case View::SAFE:
                v.push_back({"Reintentar arranque normal", "", false});
                v.push_back({"Guardar diagnostico en USB", "Para pedir ayuda", false});
                v.push_back({"Restaurar un respaldo", "", false});
                v.push_back({"Apagar el equipo", "", false});
                v.push_back({"Seguir en modo seguro", "", false});
                break;
            case View::PICK:
                for (const auto& b : list) {
                    Item it;
                    it.label = (b.kind == "undo" ? "Copia previa: " : "") + b.name;
                    it.value = b.valid ? std::to_string(mb(b.bytes)) + " MB" : "Danado";
                    it.dim = !b.valid;
                    v.push_back(it);
                }
                if (list.empty()) v.push_back({"No hay respaldos", "", true});
                v.push_back({"Volver", "", false});
                break;
            case View::CONFIRM:
                v.push_back({"Restaurar ahora", "", false});
                v.push_back({"Cancelar", "", false});
                break;
            case View::RESULT:
                v.push_back({"Cerrar", "", false});
                break;
            case View::WORK: break;
        }
        return v;
    }

    // Lines under the title of the CONFIRM, WORK and RESULT views.
    std::vector<Line> body() const {
        std::vector<Line> v;
        switch (view) {
            case View::CONFIRM:
                v.push_back({"Se reemplazan: " + std::to_string(job.replace) + " archivos", job.replace > 0 ? 1 : 0});
                v.push_back({"Se agregan: " + std::to_string(job.add) + " archivos", 0});
                v.push_back({"Quedan igual: " + std::to_string(job.same) + " archivos", 0});
                for (size_t i = 0; i < job.examples.size() && i < 4; ++i) v.push_back({"- " + job.examples[i], 0});
                if (job.plan_skipped > 0) v.push_back({"No se usan en este equipo: " + std::to_string(job.plan_skipped) + " archivos", 0});
                if (job.pin_change == "on") v.push_back({"Este respaldo prende el PIN del control.", 1});
                else if (job.pin_change == "off") v.push_back({"Este respaldo apaga el PIN del control.", 1});
                v.push_back({"Antes de cambiar nada se guarda una copia de lo que se reemplaza.", 1});
                break;
            case View::WORK:
                v.push_back({work_kind == "backup" ? "Copiando partidas y ajustes al USB."
                             : work_kind == "plan" ? "Revisando que el respaldo este completo."
                                                   : "Poniendo los archivos en su lugar.", 0});
                v.push_back({"Avance: " + std::to_string(percent()) + " %", 0});
                break;
            case View::RESULT: v = result; break;
            default: break;
        }
        return v;
    }

    int percent() const {
        if (job.total_bytes <= 0) return job.done ? 100 : 0;
        long long p = job.done_bytes * 100 / job.total_bytes;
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
                case View::SAFE: return true;  // stay in safe mode: the screen closes and does not open again by itself
                case View::WORK:
                    // Stuck for a minute (the daemon restarted, the USB drive hangs): let the user out.
                    if (can_leave_work()) { home(); return false; }
                    if (e.toast) e.toast("Espera a que termine");
                    return false;
                case View::PICK: home(); return false;
                case View::CONFIRM: view = View::PICK; foc = 0; return false;
                case View::RESULT: home(); return false;
            }
            return false;
        }
        int n = item_count();
        if (n <= 0 || view == View::WORK) return false;
        if (dir == "up") foc = (foc + n - 1) % n;
        else if (dir == "down") foc = (foc + 1) % n;
        return false;
    }

    // Returns true when the whole screen must close.
    bool on_accept(Env& e) {
        if (busy) return false;
        switch (view) {
            case View::MENU:
                if (foc == 0) start("backup_usb", "backup", "", e);
                else if (foc == 1) load_list(e);
                else return true;
                return false;
            case View::SAFE:
                if (foc == 0) {
                    // The daemon answers ok:true only when the marker is gone; else say so and stay here.
                    send(e, R"({"cmd":"safe_mode_clear"})", [&e](const std::string& raw) {
                        if (!e.toast) return;
                        e.toast(detail::extract_bool(raw, "ok", false) ? "Volviendo al arranque normal..."
                                                                       : "No se pudo salir del modo seguro");
                    });
                } else if (foc == 1) {
                    if (e.busy_toast) e.busy_toast("Guardando diagnostico...");
                    send(e, R"({"cmd":"diag_export"})", [&e](const std::string& raw) {
                        if (!e.toast) return;
                        if (detail::extract_bool(raw, "ok", false)) {
                            std::string f = detail::extract_str(raw, "export_file", "");
                            size_t sl = f.find_last_of('/');
                            e.toast("Diagnostico guardado: " + (sl == std::string::npos ? f : f.substr(sl + 1)));
                        } else {
                            e.toast("No se pudo guardar el diagnostico");
                        }
                    });
                } else if (foc == 2) {
                    load_list(e);
                } else if (foc == 3) {
                    if (e.toast) e.toast("Apagando sistema...");
                    send(e, R"({"cmd":"power_action","action":"poweroff"})", [](const std::string&) {});
                } else {
                    return true;
                }
                return false;
            case View::PICK: {
                if (list.empty() || foc >= int(list.size())) { home(); return false; }
                const Info& b = list[foc];
                if (!b.valid) { if (e.toast) e.toast("Este respaldo esta danado"); return false; }
                pick_dir = b.dir;
                pick_name = b.name;
                start("restore_plan", "plan", b.dir, e);
                return false;
            }
            case View::CONFIRM:
                if (foc == 0) start("restore_apply", "restore", pick_dir, e);
                else { view = View::PICK; foc = 0; }
                return false;
            case View::RESULT:
                home();
                return false;
            case View::WORK:
                return false;
        }
        return false;
    }

    // Called every frame while the modal is open: asks how far the job is, about once per 700 ms.
    void tick(long long now_ms, Env& e) {
        now = now_ms;
        if (view != View::WORK) return;
        if (fresh) { last_good = last_move = now_ms; fresh = false; }
        // No useful answer for 20 s (daemon restarted, socket stuck): do not wait for ever.
        if (now_ms - last_good > kNoAnswerMs) { fail("no_answer", Job{}); return; }
        if (polling || now_ms < poll_at) return;
        poll_at = now_ms + 700;
        if (!e.post) {
            on_answer(e.rpc ? e.rpc(R"({"cmd":"backup_status"})") : "", e);
            return;
        }
        polling = true;
        if (!e.post(R"({"cmd":"backup_status"})", [this, &e](const std::string& raw) {
                polling = false;
                on_answer(raw, e);
            }))
            polling = false;
    }

    // After 60 s without progress the user may leave the WORK view with Back.
    bool can_leave_work() const { return view == View::WORK && !fresh && now - last_move >= kStuckMs; }

private:
    static constexpr long long kNoAnswerMs = 20000, kStuckMs = 60000;
    long long now = 0, last_good = 0, last_move = 0, last_bytes = -1;
    bool fresh = false;
    long long poll_at = 0;
    bool polling = false;

    static long long mb(long long bytes) { return (bytes + (1 << 20) - 1) >> 20; }

    void home() {
        view = safe ? View::SAFE : View::MENU;
        foc = 0;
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

    void load_list(Env& e) {
        if (e.busy_toast) e.busy_toast("Buscando respaldos...");
        send(e, R"({"cmd":"backup_list"})", [this, &e](const std::string& raw) {
            if (raw.empty()) { fail("no_answer", Job{}); return; }
            list = parse_list(raw);
            view = View::PICK;
            foc = 0;
            if (e.clear_toast) e.clear_toast();
        });
    }

    // Starts a job in the daemon, then shows the progress view.
    void start(const char* cmd, const char* kind, const std::string& path, Env& e) {
        std::string req = std::string("{\"cmd\":\"") + cmd + "\"";
        if (!path.empty()) req += ",\"path\":\"" + esc(path) + "\"";
        req += "}";
        work_kind = kind;
        job = Job{};
        send(e, req, [this](const std::string& raw) {
            if (raw.empty()) { fail("no_answer", Job{}); return; }
            Job j = parse_job(raw);
            if (!detail::extract_bool(raw, "ok", false)) {
                fail(!j.code.empty() ? j.code : detail::extract_str(raw, "error", "io_error"), j);
                return;
            }
            job = j;
            view = View::WORK;
            foc = 0;
            poll_at = 0;
            fresh = true;
            last_bytes = -1;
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

    void on_answer(const std::string& raw, Env& e) {
        if (view != View::WORK) return;
        if (raw.empty()) return;  // one lost answer: ask again at the next tick
        Job j = parse_job(raw);
        if (!j.present) return;
        // The daemon has no job at all (it restarted and forgot ours): nothing will ever finish.
        if (j.kind.empty() && !j.running && !j.done) { fail("no_answer", Job{}); return; }
        if (j.kind != work_kind) return;  // an older job: wait for ours
        last_good = now;
        if (j.done_bytes != last_bytes) { last_bytes = j.done_bytes; last_move = now; }
        job = j;
        if (!j.done) return;
        if (!j.ok) { fail(j.code.empty() ? "io_error" : j.code, j); return; }
        if (work_kind == "plan") {
            view = View::CONFIRM;
            foc = 0;
        } else if (work_kind == "backup") {
            failed = false;
            result.clear();
            result.push_back({"Carpeta: " + j.name, 0});
            result.push_back({"Archivos: " + std::to_string(j.files), 0});
            result.push_back({"Tamano: " + std::to_string(mb(j.bytes)) + " MB", 0});
            if (j.skipped > 0) result.push_back({"Se saltaron: " + std::to_string(j.skipped) + " archivos", 1});
            result.push_back({"Ya puedes sacar el USB.", 3});
            view = View::RESULT;
            foc = 0;
        } else {
            failed = false;
            result.clear();
            result.push_back({"Archivos restaurados: " + std::to_string(j.restored), 3});
            result.push_back({"Se guardo una copia de lo anterior en el equipo.", 0});
            result.push_back({safe ? "Ahora elige Reintentar arranque normal." : "Si algo se ve mal, restaura la copia previa.", 1});
            view = View::RESULT;
            foc = 0;
        }
        if (e.clear_toast) e.clear_toast();
    }

    void fail(const std::string& code, const Job& j) {
        failed = true;
        result.clear();
        Why w = why_text(code);
        result.push_back({std::string("Fallo porque ") + w.because, 2});
        if (code == "no_space" && j.need_mb > 0) {
            result.push_back({"Hacen falta: " + std::to_string(j.need_mb) + " MB", 0});
            result.push_back({"Hay libres: " + std::to_string(j.free_mb) + " MB", 0});
        }
        if (!j.detail.empty() && code != "no_space") result.push_back({j.detail, 0});
        result.push_back({std::string("Haz esto: ") + w.todo, 1});
        if (work_kind == "restore" && code != "no_answer") result.push_back({"No se cambio nada.", 0});
        view = View::RESULT;
        foc = 0;
    }
};

}  // namespace backupui
}  // namespace aegis
