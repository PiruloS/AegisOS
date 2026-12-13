// Tests of the "update the system" logic (updatelogic.hpp). No SDL: the daemon is a fake that records the requests
// and answers when the test says so.
#include "../src/updatelogic.hpp"

#include <cassert>
#include <iostream>

using namespace aegis::updateui;

struct Fake {
    std::vector<std::string> sent;
    std::function<void(const std::string&)> pending;
    std::string toast;
    aegis::backupui::Env env;
    Fake() {
        env.post = [this](const std::string& cmd, std::function<void(const std::string&)> cb) {
            if (pending) return false;
            sent.push_back(cmd);
            pending = cb;
            return true;
        };
        env.toast = [this](const std::string& m) { toast = m; };
        env.busy_toast = [](const std::string&) {};
        env.clear_toast = [this]() { toast.clear(); };
    }
    void answer(const std::string& raw) {
        auto cb = pending;
        pending = nullptr;
        assert(cb);
        cb(raw);
    }
};

static const char* kIdle =
    R"({"ok":true,"cmd":"update_status","update":{"supported":true,"running":"A","active":"A","state":"idle",)"
    R"("slots":{"A":{"version":"1.0","valid":true},"B":{"version":"1.1","valid":true}},"can_rollback":true}})";

static bool has(const Ctl& c, const std::string& part) {
    for (const auto& l : c.body())
        if (l.text.find(part) != std::string::npos) return true;
    return false;
}

static void test_parse() {
    Snap s = parse_snap(kIdle);
    assert(s.present && s.supported && s.active == "A" && s.can_rollback);
    assert(s.ver_a == "1.0" && s.ver_b == "1.1" && s.state == "idle");
    Snap live = parse_snap(R"({"ok":true,"update":{"supported":false,"reason":"live_media","state":"idle"}})");
    assert(live.present && !live.supported && live.reason == "live_media");
    assert(!parse_snap(R"({"ok":true})").present);
}

static void test_live_media_has_only_back() {
    Fake f;
    Ctl c;
    c.open(f.env, false);
    f.answer(R"({"ok":true,"update":{"supported":false,"reason":"live_media","state":"idle"}})");
    assert(c.items().size() == 1 && c.items()[0].label == "Volver");
    assert(c.subtitle().find("USB o una ISO") != std::string::npos);
    assert(c.on_accept(f.env));  // Volver closes
}

static void test_apply_flow() {
    Fake f;
    Ctl c;
    c.open(f.env, false);
    f.answer(kIdle);
    assert(c.items().size() == 7 && c.items()[1].dim == false && c.items()[1].label == "Buscar en internet");
    assert(has(c, "Version activa: 1.0") && has(c, "Version anterior: 1.1"));
    c.foc = 0;
    c.on_accept(f.env);  // look for packages
    assert(f.sent.back() == R"({"cmd":"update_list"})");
    f.answer(R"({"ok":true,"update":{"supported":true,"state":"idle","packages":[{"path":"/mnt/usb/AEGIS_UPDATE","version":"2.0"}]}})");
    assert(c.view == Ctl::View::PICK && c.items()[0].label == "Version 2.0");
    assert(f.sent.back() == R"({"cmd":"update_pkg_sig","path":"/mnt/usb/AEGIS_UPDATE"})");
    f.answer(R"({"ok":true,"signature":"valid"})");
    assert(c.items()[0].value == "Firmado por AegisOS" && c.note().find("firmados por AegisOS") != std::string::npos);
    c.on_accept(f.env);
    assert(f.sent.back() == R"({"cmd":"update_apply","path":"/mnt/usb/AEGIS_UPDATE"})");
    f.answer(R"({"ok":true,"update":{"supported":true,"state":"idle","job":{"kind":"apply","running":true,"step":"verify"}}})");
    assert(c.working());
    c.tick(1000, f.env);
    assert(f.sent.back() == R"({"cmd":"update_status"})");
    f.answer(R"({"ok":true,"update":{"supported":true,"state":"idle","job":{"kind":"apply","running":true,"step":"write","done_bytes":50,"total_bytes":100}}})");
    assert(c.percent() == 50 && c.working());
    c.tick(2000, f.env);
    f.answer(R"({"ok":true,"update":{"supported":true,"state":"pending_reboot","job":{"kind":"apply","done":true,"ok":true,"target":"B","done_bytes":100,"total_bytes":100}}})");
    assert(c.view == Ctl::View::REBOOT && c.title() == "Listo para probar");
    c.on_accept(f.env);
    assert(f.sent.back() == R"({"cmd":"update_reboot"})");
}

static void test_failures_say_why() {
    Fake f;
    Ctl c;
    c.open(f.env, false);
    f.answer(kIdle);
    c.on_accept(f.env);
    f.answer(R"({"ok":true,"update":{"supported":true,"state":"idle","packages":[{"path":"/p","version":"2.0"}]}})");
    f.answer(R"({"ok":true,"signature":"unsigned"})");
    c.on_accept(f.env);
    f.answer(R"({"ok":true,"update":{"supported":true,"state":"idle","job":{"kind":"apply","running":true}}})");
    c.tick(1000, f.env);
    f.answer(R"({"ok":true,"update":{"supported":true,"state":"idle","job":{"kind":"apply","done":true,"ok":false,"code":"no_space","detail":"hacen falta 5 MB"}}})");
    assert(c.view == Ctl::View::RESULT && c.failed);
    assert(has(c, "Fallo porque no hay espacio libre en el disco") && has(c, "No se cambio la version que usas."));
    // A package that is refused at once (path not allowed) shows its code too.
    Ctl d;
    Fake g;
    d.open(g.env, false);
    g.answer(kIdle);
    d.on_accept(g.env);
    g.answer(R"({"ok":true,"update":{"supported":true,"state":"idle","packages":[{"path":"/p","version":"2.0"}]}})");
    g.answer(R"({"ok":true,"signature":"unsigned"})");
    d.on_accept(g.env);
    g.answer(R"({"ok":false,"error":"not_allowed","update":{"supported":true,"state":"idle","job":{"kind":"apply","done":true,"code":"not_allowed"}}})");
    assert(d.view == Ctl::View::RESULT && has(d, "ese lugar no esta permitido"));
}

static void test_no_package_found() {
    Fake f;
    Ctl c;
    c.open(f.env, false);
    f.answer(kIdle);
    c.on_accept(f.env);
    f.answer(R"({"ok":true,"update":{"supported":true,"state":"idle"}})");
    assert(c.view == Ctl::View::RESULT && has(c, "no hay actualizaciones en los USB"));
}

static void test_rollback_needs_confirm() {
    Fake f;
    Ctl c;
    c.open(f.env, false);
    f.answer(kIdle);
    c.foc = 5;
    c.on_accept(f.env);
    assert(c.view == Ctl::View::CONFIRM && f.sent.size() == 1);  // nothing sent yet
    c.foc = 0;
    c.on_accept(f.env);
    assert(f.sent.back() == R"({"cmd":"update_rollback"})");
    f.answer(R"({"ok":true,"update":{"supported":true,"state":"pending_reboot"}})");
    assert(c.view == Ctl::View::REBOOT && c.title() == "Listo para volver");
}

static void test_failed_notice_is_acknowledged() {
    Fake f;
    Ctl c;
    c.open(f.env, true);
    f.answer(R"({"ok":true,"update":{"supported":true,"active":"A","running":"A","state":"failed","failed":"B"}})");
    assert(c.view == Ctl::View::FAILED && c.auto_opened);
    assert(has(c, "La version nueva no arranco bien.") && has(c, "Se volvio a la version anterior."));
    assert(c.on_accept(f.env));
    assert(f.sent.back() == R"({"cmd":"update_ack_failed"})");
}

static void test_stuck_work_can_be_left() {
    Fake f;
    Ctl c;
    c.open(f.env, false);
    f.answer(kIdle);
    c.on_accept(f.env);
    f.answer(R"({"ok":true,"update":{"supported":true,"state":"idle","packages":[{"path":"/p","version":"2.0"}]}})");
    f.answer(R"({"ok":true,"signature":"unsigned"})");
    c.on_accept(f.env);
    f.answer(R"({"ok":true,"update":{"supported":true,"state":"idle","job":{"kind":"apply","running":true,"done_bytes":1,"total_bytes":9}}})");
    c.tick(1000, f.env);
    f.answer(R"({"ok":true,"update":{"supported":true,"state":"idle","job":{"kind":"apply","running":true,"done_bytes":1,"total_bytes":9}}})");
    assert(!c.can_leave_work());
    for (long long t = 2000; t < 70000; t += 1000) {
        c.tick(t, f.env);
        if (f.pending) f.answer(R"({"ok":true,"update":{"supported":true,"state":"idle","job":{"kind":"apply","running":true,"done_bytes":1,"total_bytes":9}}})");
    }
    assert(c.can_leave_work());
    assert(!c.on_dir("back", f.env) && c.view == Ctl::View::MENU);
}

static void test_signature_marks_and_blocks() {
    Fake f;
    Ctl c;
    c.open(f.env, false);
    f.answer(kIdle);
    c.on_accept(f.env);
    f.answer(R"({"ok":true,"update":{"supported":true,"state":"idle","packages":[{"path":"/a","version":"2.0"},{"path":"/b","version":"2.1"},{"path":"/c","version":"2.2"}]}})");
    f.answer(R"({"ok":true,"signature":"valid"})");
    f.answer(R"({"ok":true,"signature":"unsigned"})");
    f.answer(R"({"ok":true,"signature":"bad_signature"})");
    auto it = c.items();
    assert(it[0].value == "Firmado por AegisOS" && it[1].value == "Sin firma" && it[2].value == "Firma mala: no instalar" && it[2].dim);
    assert(c.note().find("firma mala") != std::string::npos);
    c.foc = 2;
    size_t n = f.sent.size();
    c.on_accept(f.env);  // a bad signature is never applied
    assert(f.sent.size() == n && f.toast == "Firma mala: no se instala" && c.view == Ctl::View::PICK);
}

static void test_internet_update_flow() {
    Fake f;
    Ctl c;
    c.open(f.env, false);
    f.answer(kIdle);
    c.foc = 1;
    c.on_accept(f.env);
    assert(f.sent.back() == R"({"cmd":"update_net_check"})");
    f.answer(R"({"ok":true,"cmd":"update_net_check","check":{"current":"1.2.0","latest":"1.3.0","newer":true,"url":"https://x","asset":"a.tar","size":9,"notes":"Mejoras\ny arreglos","signed":true},"source":{"owner":"PiruloS","repo":"AegisOS"}})");
    assert(c.view == Ctl::View::NET && c.title() == "Buscar en internet");
    assert(has(c, "Version instalada: 1.2.0") && has(c, "Hay una version nueva: 1.3.0") && has(c, "Mejoras") && !has(c, "arreglos"));
    assert(has(c, "trae la firma de AegisOS"));
    assert(c.items().size() == 2 && c.items()[0].label == "Descargar e instalar");
    c.foc = 0;
    c.on_accept(f.env);
    assert(f.sent.back() == R"({"cmd":"update_net_download","apply":true})");
    f.answer(R"({"ok":true,"job":{"running":true,"step":"download","done_bytes":0,"total_bytes":100}})");
    assert(c.view == Ctl::View::NETDL && c.working());
    c.tick(1000, f.env);
    assert(f.sent.back() == R"({"cmd":"update_net_status"})");
    f.answer(R"({"ok":true,"job":{"running":true,"step":"download","done_bytes":40,"total_bytes":100}})");
    assert(c.percent() == 40 && has(c, "Avance: 40 %") && has(c, "Bajando el paquete"));
    c.tick(2000, f.env);
    f.answer(R"({"ok":true,"job":{"running":true,"step":"verify","done_bytes":100,"total_bytes":100}})");
    assert(has(c, "Revisando la firma"));
    c.tick(3000, f.env);
    f.answer(R"({"ok":true,"job":{"done":true,"ok":true,"applying":true,"step":"apply","dir":"/x"}})");
    assert(c.view == Ctl::View::WORK);  // follows the write like a USB update
    c.tick(4000, f.env);
    assert(f.sent.back() == R"({"cmd":"update_status"})");
    f.answer(R"({"ok":true,"update":{"supported":true,"state":"pending_reboot"}})");
    assert(c.view == Ctl::View::REBOOT);
}

static void test_internet_update_says_why() {
    Fake f;
    Ctl c;
    c.open(f.env, false);
    f.answer(kIdle);
    c.foc = 1;
    c.on_accept(f.env);
    f.answer(R"({"ok":false,"error":"source_private","detail":"x"})");
    assert(c.view == Ctl::View::RESULT && has(c, "GitHub no deja ver las versiones"));
    c.on_accept(f.env);
    // already up to date: no download button
    c.foc = 1;
    c.on_accept(f.env);
    f.answer(R"({"ok":true,"check":{"current":"1.3.0","latest":"1.3.0","newer":false,"signed":false}})");
    assert(c.items().size() == 1 && has(c, "Ya tienes la ultima version."));
    c.on_accept(f.env);
    // the download fails with a bad signature: said, not applied
    c.foc = 1;
    c.on_accept(f.env);
    f.answer(R"({"ok":true,"check":{"current":"1.2.0","latest":"1.3.0","newer":true,"signed":false}})");
    assert(has(c, "No se ve la firma"));
    c.foc = 0;
    c.on_accept(f.env);
    f.answer(R"({"ok":true,"job":{"running":true,"step":"check"}})");
    c.tick(1000, f.env);
    f.answer(R"({"ok":true,"job":{"done":true,"ok":false,"code":"bad_signature","detail":"firma"}})");
    assert(c.view == Ctl::View::RESULT && has(c, "la firma del paquete no es buena"));
    // Back during the download goes home, the download goes on in the daemon
    Fake g;
    Ctl d;
    d.open(g.env, false);
    g.answer(kIdle);
    d.foc = 1;
    d.on_accept(g.env);
    g.answer(R"({"ok":true,"check":{"current":"1.2.0","latest":"1.3.0","newer":true,"signed":true}})");
    d.foc = 0;
    d.on_accept(g.env);
    g.answer(R"({"ok":true,"job":{"running":true,"step":"download"}})");
    assert(d.view == Ctl::View::NETDL && !d.on_dir("back", g.env) && d.view == Ctl::View::MENU);
}

static void test_confirm_good_button() {
    Fake f;
    Ctl c;
    c.open(f.env, false);
    f.answer(R"({"ok":true,"update":{"supported":true,"running":"B","active":"B","state":"testing","slots":{"A":{"version":"1.0"},"B":{"version":"1.1"}}}})");
    assert(c.items().size() == 2 && c.items()[0].label == "Todo bien: confirmar la version nueva");
    c.on_accept(f.env);
    assert(f.sent.back() == R"({"cmd":"update_confirm"})");
    f.answer(R"({"ok":true,"update":{"supported":true,"running":"B","active":"B","state":"idle"}})");
    assert(f.toast == "Version confirmada. Gracias." && c.items()[0].label == "Buscar actualizacion en el USB");
}

int main() {
    test_parse();
    test_live_media_has_only_back();
    test_apply_flow();
    test_failures_say_why();
    test_no_package_found();
    test_rollback_needs_confirm();
    test_failed_notice_is_acknowledged();
    test_stuck_work_can_be_left();
    test_signature_marks_and_blocks();
    test_internet_update_flow();
    test_internet_update_says_why();
    test_confirm_good_button();
    std::cout << "test_update: ok\n";
    return 0;
}
