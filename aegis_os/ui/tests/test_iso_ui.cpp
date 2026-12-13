// 0.9.1: tests of the ISO update screen logic (isoupdate.hpp and the ISO views of updatelogic.hpp). No SDL.
#include "../src/updatelogic.hpp"

#include <cassert>
#include <iostream>

using namespace aegis;
using updateui::Ctl;

struct Fake {
    std::vector<std::string> sent;
    std::function<void(const std::string&)> pending;
    std::string toast;
    backupui::Env env;
    Fake() {
        env.post = [this](const std::string& cmd, std::function<void(const std::string&)> cb) {
            if (pending) return false;
            sent.push_back(cmd);
            pending = cb;
            return true;
        };
        env.toast = [this](const std::string& m) { toast = m; };
        env.busy_toast = [](const std::string&) {};
        env.clear_toast = []() {};
    }
    void answer(const std::string& raw) {
        auto cb = pending;
        pending = nullptr;
        assert(cb);
        cb(raw);
    }
};

static std::string job(const char* extra) { return std::string("{\"ok\":true,\"job\":{") + extra + "}}"; }

static bool has(const Ctl& c, const std::string& part) {
    for (const auto& l : c.body())
        if (l.text.find(part) != std::string::npos) return true;
    return false;
}

static void test_parsers() {
    assert(isoui::is_iso_path("/mnt/sdb1/aegis.ISO") && isoui::is_iso_path("/x/a.iso"));
    assert(!isoui::is_iso_path("/x/a.iso.txt") && !isoui::is_iso_path("iso"));
    assert(isoui::parse_probe(R"({"ok":true,"probe":{"is_aegis_iso":true,"label":"AEGIS_LIVE"}})"));
    assert(!isoui::parse_probe(R"({"ok":true,"probe":{"is_aegis_iso":false}})"));
    auto sc = isoui::parse_scan(R"({"ok":true,"scan":{"live":true,"iso_version":"0.10.0","iso_sig":"valid","installs":[)"
                                R"({"device":"/dev/sda","version":"0.9.0","can_update":true},)"
                                R"({"device":"/dev/sdb","can_update":false,"reason":"legacy_install"}]}})");
    assert(sc.present && sc.live && sc.iso_version == "0.10.0" && sc.installs.size() == 2);
    assert(sc.find("/dev/sda")->can_update && !sc.find("/dev/sdb")->can_update && !sc.find("/dev/sdc"));
    // every error code has its own text and never shows the raw code
    for (const char* c : {"iso_unsigned", "iso_bad_signature", "iso_file_mismatch", "downgrade", "same_version", "no_space",
                          "iso_mount_failed", "not_aegis_iso", "not_allowed", "update_busy", "update_pending", "legacy_install", "zzz"})
        assert(isoui::error_text(c).find(c) == std::string::npos || std::string(c) == "downgrade");
    assert(isoui::error_text("zzz") == "No se pudo actualizar. No se cambio nada.");
    assert(isoui::install_error_text("instalacion_existente: sda").find("ya tiene AegisOS") != std::string::npos);
    // a disk answer with an existing install
    auto st = parse_daemon_status(R"({"ok":true,"install":{"disks":[{"device":"/dev/sda","model":"M","size_label":"60 GB","transport":"sata",)"
                                  R"("existing":{"layout":"ab","version":"0.9.0"}},{"device":"/dev/sdb","model":"N","size_label":"1 TB","transport":"nvme"}]}})");
    assert(st.install_disks.size() == 2 && st.install_disks[0].existing && st.install_disks[0].ex_version == "0.9.0" &&
           !st.install_disks[1].existing);
    auto s2 = parse_daemon_status(R"({"ok":true,"update":{"state":"idle"},"update_auto":{"enabled":true,"checked":true,"newer":true,"latest":"0.10.0"}})");
    assert(s2.ua_present && s2.ua_newer && s2.ua_latest == "0.10.0");
    assert(isoui::auto_text(isoui::from_status(s2)) == "Hay version nueva: 0.10.0");
    isoui::AutoState a;
    a.enabled = false;
    assert(isoui::auto_text(a) == "Apagada");
    a.enabled = true;
    a.error = "no_network";
    assert(isoui::auto_text(a) == "Sin internet");
}

static const char* kIdle =
    R"({"ok":true,"update":{"supported":true,"running":"A","active":"A","state":"idle","slots":{"A":{"version":"0.9.0","valid":true}},"can_rollback":false}})";

static void test_menu_rows() {
    Fake f;
    Ctl c;
    c.open(f.env, false);
    f.answer(kIdle);
    bool iso = false, autor = false, last = false;
    for (const auto& it : c.items()) {
        if (it.label == "Actualizar con una ISO") iso = true;
        if (it.label == "Buscar actualizaciones al encender" && it.value == "Si") autor = true;
        if (it.label == "Ultima busqueda" && it.dim) last = true;
    }
    assert(iso && autor && last);
    // the "new version" line shows only with the check on
    isoui::AutoState a;
    a.newer = true;
    a.latest = "0.10.0";
    c.set_auto(a);
    assert(has(c, "Hay una version nueva: 0.10.0"));
    // toggle: sends update_auto_set false and follows the answer
    c.foc = 3;  // Buscar actualizaciones al encender (USB, internet, ISO, then the row)
    assert(c.items()[3].label == "Buscar actualizaciones al encender");
    assert(!c.on_accept(f.env));
    assert(f.sent.back() == R"({"cmd":"update_auto_set","enabled":false})");
    f.answer(R"({"ok":true,"auto":{"enabled":false}})");
    assert(!c.aut.enabled && c.items()[3].value == "No");
    // the ISO row asks the main loop for the explorer
    c.foc = 2;
    assert(!c.on_accept(f.env) && c.want_explorer);
}

static void test_file_flow() {
    Fake f;
    Ctl c;
    c.open_iso_file(f.env, "/mnt/sdb1/a \"b\".iso");
    assert(c.view == Ctl::View::ISOCHK && c.working());
    assert(f.sent.back() == R"({"cmd":"update_iso_check","path":"/mnt/sdb1/a \"b\".iso"})");
    f.answer(job(R"("kind":"check","running":true,"step":"mount")"));
    c.tick(1000, f.env);
    assert(f.sent.back() == R"({"cmd":"update_iso_status"})");
    f.answer(job(R"("running":true,"step":"signature")"));
    assert(has(c, "Comprobando la firma..."));
    c.tick(2000, f.env);
    f.answer(job(R"("done":true,"ok":true,"from_version":"0.9.0","to_version":"0.10.0","sig":"valid")"));
    assert(c.view == Ctl::View::ISOASK && has(c, "Firma valida.") && has(c, "0.10.0") && has(c, "Tu version: 0.9.0"));
    assert(c.items()[0].label == "Actualizar ahora" && !c.working());
    assert(!c.on_accept(f.env));
    assert(f.sent.back().find("\"update_iso_apply\"") != std::string::npos && f.sent.back().find("allow_unsigned") == std::string::npos);
    f.answer(job(R"("running":true,"step":"write","percent":10)"));
    assert(c.view == Ctl::View::ISOWORK);
    c.tick(3000, f.env);
    f.answer(job(R"("running":true,"step":"write","percent":55)"));
    assert(c.percent() == 55 && c.working());
    c.tick(4000, f.env);
    f.answer(job(R"("done":true,"ok":true,"needs_reboot":true,"percent":100)"));
    assert(c.view == Ctl::View::REBOOT);
}

static void test_errors() {
    Fake f;
    Ctl c;
    c.open_iso_file(f.env, "/mnt/x.iso");
    f.answer(job(R"("running":true)"));
    c.tick(1000, f.env);
    f.answer(job(R"("done":true,"ok":false,"code":"iso_bad_signature","detail":"secret raw detail")"));
    assert(c.view == Ctl::View::RESULT && c.failed);
    assert(has(c, "La firma de esta ISO no es valida") && !has(c, "secret raw detail"));
    // the daemon refuses the command itself
    Fake g;
    Ctl d;
    d.open_iso_file(g.env, "/mnt/x.iso");
    g.answer(R"({"ok":false,"error":"not_allowed"})");
    assert(d.view == Ctl::View::RESULT && has(d, "Ese archivo no es una ISO de AegisOS"));
    // no answer for 20 s ends the wait
    Fake h;
    Ctl e;
    e.open_iso_file(h.env, "/mnt/x.iso");
    h.answer(job(R"("running":true)"));
    e.tick(1000, h.env);
    h.answer(job(R"("running":true)"));
    e.tick(30000, h.env);
    assert(e.view == Ctl::View::RESULT);
    // back is ignored while the job runs
    Fake i;
    Ctl k;
    k.open_iso_file(i.env, "/mnt/x.iso");
    i.answer(job(R"("running":true)"));
    assert(!k.on_dir("back", i.env) && k.view == Ctl::View::ISOCHK);
}

static void test_live_flow() {
    Fake f;
    Ctl c;
    c.open_iso_install(f.env, "/dev/sda", true);
    assert(f.sent.back() == R"({"cmd":"update_iso_apply","install_dev":"/dev/sda","allow_unsigned":true})");
    assert(c.from_installer && c.live && c.view == Ctl::View::ISOWORK);
    f.answer(job(R"("running":true,"step":"write","percent":5)"));
    c.tick(1000, f.env);
    f.answer(job(R"("done":true,"ok":true,"needs_reboot":true,"percent":100)"));
    assert(c.view == Ctl::View::REBOOT && has(c, "Tus datos no se tocaron") && has(c, "Quita el pendrive"));
    // a failure goes back to the installer when closed
    Fake g;
    Ctl d;
    d.open_iso_install(g.env, "/dev/sda", false);
    assert(g.sent.back().find("allow_unsigned") == std::string::npos);
    g.answer(job(R"("running":true)"));
    d.tick(1000, g.env);
    g.answer(job(R"("done":true,"ok":false,"code":"downgrade")"));
    assert(d.view == Ctl::View::RESULT && d.on_accept(g.env));
}

int main() {
    test_parsers();
    test_menu_rows();
    test_file_flow();
    test_errors();
    test_live_flow();
    std::cout << "test_iso_ui ok\n";
    return 0;
}
