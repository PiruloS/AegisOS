// Tests of the backup / restore / safe-mode logic (backuplogic.hpp). No SDL: the daemon is a fake that records the
// requests and answers when the test says so.
#include "../src/backuplogic.hpp"

#include <cassert>
#include <iostream>

using namespace aegis::backupui;

struct Fake {
    std::vector<std::string> sent;  // every request, in order
    std::function<void(const std::string&)> pending;
    std::string toast, busy;
    Env env;
    Fake() {
        env.post = [this](const std::string& cmd, std::function<void(const std::string&)> cb) {
            if (pending) return false;  // same as the real lane: one at a time here
            sent.push_back(cmd);
            pending = cb;
            return true;
        };
        env.toast = [this](const std::string& m) { toast = m; };
        env.busy_toast = [this](const std::string& m) { busy = m; };
        env.clear_toast = [this]() { toast.clear(); };
    }
    void answer(const std::string& raw) {
        auto cb = pending;
        pending = nullptr;
        assert(cb);
        cb(raw);
    }
    bool has_text(const Ctl& c, const std::string& part) const {
        for (const auto& l : c.body())
            if (l.text.find(part) != std::string::npos) return true;
        return false;
    }
};

static bool contains(const std::string& s, const std::string& part) { return s.find(part) != std::string::npos; }

static const char* kPlanDone =
    R"({"ok":true,"cmd":"backup_status","backup":{"kind":"plan","running":false,"done":true,"ok":true,"done_bytes":50,"total_bytes":50,)"
    R"("plan":{"dir":"/media/usb/AegisBackup/20261211-100000","name":"20261211-100000","files":6,"bytes":50,"replace":2,"add":1,"same":3,)"
    R"("examples":["saves/nes/a.srm","config/pads.json"],"skipped":["other/x"],"pin_change":"off"}}})";
static const char* kRestoreDone =
    R"({"ok":true,"cmd":"backup_status","backup":{"kind":"restore","running":false,"done":true,"ok":true,)"
    R"("restore":{"restored":3,"replaced":2,"added":1,"same":3,"undo_dir":"/x/undo/1"}}})";
static const char* kList =
    R"({"ok":true,"cmd":"backup_list","backups":[{"dir":"/media/usb/AegisBackup/20261211-100000","name":"20261211-100000","kind":"usb","files":6,"bytes":52428800,"valid":true},)"
    R"({"dir":"/media/usb/AegisBackup/20261210-100000","name":"20261210-100000","kind":"usb","files":2,"bytes":10,"valid":false}]})";

static void test_parse_job() {
    Job j = parse_job(kPlanDone);
    assert(j.present && j.kind == "plan" && j.done && j.ok);
    assert(j.has_plan && j.replace == 2 && j.add == 1 && j.same == 3 && j.plan_files == 6);
    assert(j.examples.size() == 2 && j.examples[0] == "saves/nes/a.srm" && j.plan_skipped == 1);
    assert(j.pin_change == "off");
    assert(j.dir == "/media/usb/AegisBackup/20261211-100000" && j.name == "20261211-100000");
    assert(j.files == 0);  // "files" of the plan must not leak into the job's own count
    assert(!j.has_restore);

    Job r = parse_job(kRestoreDone);
    assert(r.has_restore && r.restored == 3 && r.replaced == 2 && r.added == 1 && !r.has_plan);

    Job b = parse_job(
        R"({"ok":true,"backup":{"kind":"backup","running":false,"done":true,"ok":true,"dir":"/m/AegisBackup/1","name":"1","files":7,"bytes":2097152,"skipped":["a","b"]}})");
    assert(b.kind == "backup" && b.files == 7 && b.bytes == 2097152 && b.skipped == 2);

    Job f = parse_job(
        R"({"ok":true,"backup":{"kind":"backup","done":true,"ok":false,"code":"no_space","detail":"x","need_mb":900,"free_mb":12}})");
    assert(!f.ok && f.code == "no_space" && f.need_mb == 900 && f.free_mb == 12);
    assert(!parse_job(R"({"ok":true})").present);

    auto l = parse_list(kList);
    assert(l.size() == 2 && l[0].valid && !l[1].valid && l[0].name == "20261211-100000");
}

static void tick_answer(Ctl& c, Fake& f, long long now, const std::string& raw) {
    c.tick(now, f.env);
    assert(f.pending);
    f.answer(raw);
}

static void test_restore_flow() {
    Fake f;
    Ctl c;
    c.open(f.env, false, "");
    assert(c.view == Ctl::View::MENU && c.item_count() == 3);

    c.set_focus(1);  // Restaurar desde USB
    assert(!c.on_accept(f.env));
    assert(f.sent.back() == R"({"cmd":"backup_list"})" && c.busy);
    assert(!c.on_accept(f.env));  // ignored while the call is in the air
    f.answer(kList);
    assert(c.view == Ctl::View::PICK && c.list.size() == 2);

    c.set_focus(1);  // the damaged one
    c.on_accept(f.env);
    assert(c.view == Ctl::View::PICK && f.toast == "Este respaldo esta danado" && f.sent.size() == 1);

    c.set_focus(0);
    c.on_accept(f.env);
    assert(contains(f.sent.back(), R"("cmd":"restore_plan")") && contains(f.sent.back(), "20261211-100000"));
    f.answer(R"({"ok":true,"cmd":"restore_plan","backup":{"kind":"plan","running":true}})");
    assert(c.view == Ctl::View::WORK && c.work_kind == "plan" && c.working());
    assert(c.on_dir("back", f.env) == false && c.view == Ctl::View::WORK && f.toast == "Espera a que termine");

    tick_answer(c, f, 0, R"({"ok":true,"backup":{"kind":"plan","running":true,"done_bytes":10,"total_bytes":50}})");
    assert(c.view == Ctl::View::WORK && c.percent() == 20);
    c.tick(100, f.env);  // too soon: no new request
    assert(!f.pending);
    tick_answer(c, f, 1000, kPlanDone);
    assert(c.view == Ctl::View::CONFIRM);
    assert(f.has_text(c, "Se reemplazan: 2") && f.has_text(c, "Se agregan: 1") && f.has_text(c, "Quedan igual: 3"));
    assert(f.has_text(c, "apaga el PIN"));  // L-1

    c.on_accept(f.env);  // Restaurar ahora
    assert(contains(f.sent.back(), R"("cmd":"restore_apply")"));
    f.answer(R"({"ok":true,"backup":{"kind":"restore","running":true}})");
    assert(c.view == Ctl::View::WORK && c.work_kind == "restore");
    tick_answer(c, f, 2000, kPlanDone);  // an older job (kind plan) is ignored
    assert(c.view == Ctl::View::WORK);
    tick_answer(c, f, 3000, kRestoreDone);
    assert(c.view == Ctl::View::RESULT && !c.failed && f.has_text(c, "Archivos restaurados: 3"));
    c.on_accept(f.env);
    assert(c.view == Ctl::View::MENU);
}

static void test_backup_flow_and_failures() {
    Fake f;
    Ctl c;
    c.open(f.env, false, "");
    c.set_focus(0);
    c.on_accept(f.env);
    assert(f.sent.back() == R"({"cmd":"backup_usb"})");
    f.answer(R"({"ok":true,"backup":{"kind":"backup","running":true}})");
    tick_answer(c, f, 0, R"({"ok":true,"backup":{"kind":"backup","running":false,"done":true,"ok":true,"name":"20261211-100000","files":7,"bytes":3145728}})");
    assert(c.view == Ctl::View::RESULT && !c.failed);
    assert(f.has_text(c, "Archivos: 7") && f.has_text(c, "Tamano: 3 MB") && f.has_text(c, "Ya puedes sacar el USB."));

    // The daemon refuses at once (another job runs).
    c.on_accept(f.env);
    c.set_focus(0);
    c.on_accept(f.env);
    f.answer(R"({"ok":false,"cmd":"backup_usb","backup":{"kind":"backup","running":true},"error":"backup_busy"})");
    assert(c.view == Ctl::View::RESULT && c.failed && f.has_text(c, "Fallo porque ya hay un trabajo en marcha"));

    // A job that fails: no space, with the numbers.
    c.on_accept(f.env);
    c.set_focus(0);
    c.on_accept(f.env);
    f.answer(R"({"ok":true,"backup":{"kind":"backup","running":true}})");
    tick_answer(c, f, 0, R"({"ok":true,"backup":{"kind":"backup","done":true,"ok":false,"code":"no_space","need_mb":900,"free_mb":12}})");
    assert(c.view == Ctl::View::RESULT && c.failed);
    assert(f.has_text(c, "Fallo porque no hay espacio libre") && f.has_text(c, "Hacen falta: 900 MB") && f.has_text(c, "Hay libres: 12 MB"));
    assert(f.has_text(c, "Haz esto: libera espacio o usa otro USB"));

    // No answer to the start request.
    c.on_accept(f.env);
    c.set_focus(0);
    c.on_accept(f.env);
    f.answer("");
    assert(c.view == Ctl::View::RESULT && c.failed && f.has_text(c, "el servicio no contesto"));
}

// M-1: the WORK view is never a trap.
static void test_work_view_is_not_a_trap() {
    {  // no useful answer for 20 s
        Fake f;
        Ctl c;
        c.open(f.env, false, "");
        c.on_accept(f.env);
        f.answer(R"({"ok":true,"backup":{"kind":"backup","running":true}})");
        c.tick(0, f.env);
        f.answer("");  // lost answers
        c.tick(10000, f.env);
        f.answer("");
        assert(c.view == Ctl::View::WORK);
        c.tick(20500, f.env);
        assert(c.view == Ctl::View::RESULT && c.failed && f.has_text(c, "el servicio no contesto"));
        assert(!f.has_text(c, "No se cambio nada."));  // for a restore that line would be a guess
    }
    {  // the daemon restarted and forgot the job: kind empty and not running
        Fake f;
        Ctl c;
        c.open(f.env, false, "");
        c.set_focus(1);
        c.on_accept(f.env);
        f.answer(kList);
        c.set_focus(0);
        c.on_accept(f.env);
        f.answer(R"({"ok":true,"backup":{"kind":"plan","running":true}})");
        tick_answer(c, f, 0, R"({"ok":true,"cmd":"backup_status","backup":{"kind":"","running":false,"done":false}})");
        assert(c.view == Ctl::View::RESULT && c.failed && f.has_text(c, "el servicio no contesto"));
    }
    {  // Back is allowed after 60 s without progress, not before
        Fake f;
        Ctl c;
        c.open(f.env, false, "");
        c.on_accept(f.env);
        f.answer(R"({"ok":true,"backup":{"kind":"backup","running":true}})");
        const char* same = R"({"ok":true,"backup":{"kind":"backup","running":true,"done_bytes":10,"total_bytes":50}})";
        tick_answer(c, f, 0, same);
        tick_answer(c, f, 15000, same);
        tick_answer(c, f, 30000, same);
        tick_answer(c, f, 45000, same);
        assert(!c.on_dir("back", f.env) && c.view == Ctl::View::WORK && c.hint() == "Espera a que termine");
        tick_answer(c, f, 59000, same);
        assert(!c.can_leave_work());
        tick_answer(c, f, 61000, same);
        assert(c.can_leave_work() && c.hint() != "Espera a que termine");
        assert(!c.on_dir("back", f.env) && c.view == Ctl::View::MENU);
    }
    {  // progress resets the clock
        Fake f;
        Ctl c;
        c.open(f.env, false, "");
        c.on_accept(f.env);
        f.answer(R"({"ok":true,"backup":{"kind":"backup","running":true}})");
        for (long long at = 0; at <= 100000; at += 10000) {
            long long bytes = at <= 50000 ? 10 + at / 10000 : 99;  // moves until 50 s, then stands still
            tick_answer(c, f, at, std::string(R"({"ok":true,"backup":{"kind":"backup","running":true,"done_bytes":)") +
                                      std::to_string(bytes) + R"(,"total_bytes":200}})");
        }
        assert(!c.can_leave_work());
    }
}

static void test_safe_mode() {
    Fake f;
    Ctl c;
    c.open(f.env, true, "boot_option");
    assert(c.view == Ctl::View::SAFE && c.item_count() == 5 && c.safe);
    assert(c.subtitle() == "Arrancaste en modo seguro.");

    // Retry normal start: the answer decides the message (G-1).
    c.set_focus(0);
    c.on_accept(f.env);
    assert(f.sent.back() == R"({"cmd":"safe_mode_clear"})");
    f.answer(R"({"ok":false,"cmd":"safe_mode_clear","error":"safe_mode_not_cleared: permission denied"})");
    assert(f.toast == "No se pudo salir del modo seguro" && c.view == Ctl::View::SAFE);
    c.on_accept(f.env);
    f.answer(R"({"ok":true,"cmd":"safe_mode_clear","version":"1.1.0"})");
    assert(f.toast == "Volviendo al arranque normal...");
    c.on_accept(f.env);
    f.answer("");  // no answer is not a success
    assert(f.toast == "No se pudo salir del modo seguro");

    // Diagnostics.
    c.set_focus(1);
    c.on_accept(f.env);
    assert(f.sent.back() == R"({"cmd":"diag_export"})" && f.busy == "Guardando diagnostico...");
    f.answer(R"({"ok":true,"export_file":"/media/usb/aegis_diag.txt"})");
    assert(f.toast == "Diagnostico guardado: aegis_diag.txt");
    c.on_accept(f.env);
    f.answer(R"({"ok":false})");
    assert(f.toast == "No se pudo guardar el diagnostico");

    // Restore a backup from safe mode, and come back to the safe menu.
    c.set_focus(2);
    c.on_accept(f.env);
    f.answer(kList);
    assert(c.view == Ctl::View::PICK);
    assert(!c.on_dir("back", f.env) && c.view == Ctl::View::SAFE);

    // Power off.
    c.set_focus(3);
    c.on_accept(f.env);
    assert(contains(f.sent.back(), R"("action":"poweroff")"));
    f.answer(R"({"ok":true})");

    // Stay in safe mode: the screen asks to close, with Accept on the last row and with Back.
    c.set_focus(4);
    assert(c.on_accept(f.env));
    assert(c.on_dir("back", f.env));
}

int main() {
    test_parse_job();
    test_restore_flow();
    test_backup_flow_and_failures();
    test_work_view_is_not_a_trap();
    test_safe_mode();
    std::cout << "test_backup OK\n";
    return 0;
}
