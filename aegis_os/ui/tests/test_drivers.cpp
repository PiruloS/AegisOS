// Tests of the "Drivers" screen (driverslogic.hpp). No SDL; a fake daemon answers.
#include "../src/driverslogic.hpp"
#include "fake_env.hpp"

#include <iostream>

using namespace aegis::advui;

static const char* kScanNvidia =
    R"({"ok":true,"cmd":"drivers_scan","installed_system":false,"scan":{"kernel":"6.6.8-tinycore64",)"
    R"("devices":[{"kind":"gpu","bus":"pci","vendor":"10de","device":"1c82","maker":"nvidia"},)"
    R"({"kind":"wifi","bus":"pci","vendor":"8086","device":"9df0","maker":"intel"}],)"
    R"("missing":[{"file":"iwlwifi-9000-pu-b0-jf-b0-46.ucode","package":"firmware-iwl9000"}],)"
    R"("candidates":[{"id":"gpu-nvidia-nouveau","title":"x","kind":"gpu","packages":["nouveau-6.6.8-tinycore64","firmware-nvidia"],)"
    R"("present":true,"installed":false,"recommended":true,"reason":"hay hardware sin driver"},)"
    R"({"id":"gpu-intel","kind":"gpu","packages":["firmware-i915"],"present":false,"installed":false,"recommended":false},)"
    R"({"id":"fw-firmware-iwl9000","kind":"firmware","packages":["firmware-iwl9000"],"present":true,"installed":false,"recommended":true}]}})";

static const char* kNvidiaInfo =
    R"({"ok":true,"cmd":"drivers_nvidia_info","nvidia":{"viable":false,"code":"nvidia_no_disponible",)"
    R"("reason":"No hay paquete de NVIDIA en Tiny Core y compilarlo no se puede probar aqui.","alternative":"gpu-nvidia-nouveau"}})";

static void test_scan_and_nvidia() {
    Fake f;
    DriversPage p;
    p.start(f.env);
    assert(f.last() == R"({"cmd":"drivers_scan"})" && p.view == DriversPage::View::LOADING && p.busy);
    f.answer(kScanNvidia);
    // NVIDIA present: the screen asks why the official driver is not offered
    assert(f.last() == R"({"cmd":"drivers_nvidia_info"})");
    f.answer(kNvidiaInfo);
    assert(f.last() == R"({"cmd":"drivers_status"})");
    f.answer(R"({"ok":true,"cmd":"drivers_status"})");  // no job
    assert(p.view == DriversPage::View::LIST && p.scan_ok && !p.installed_system);
    assert(p.installable() == 2);
    const auto b = p.body();
    assert(has_line(b, "Video: NVIDIA") && has_line(b, "Wi-Fi: Intel") && has_line(b, "Bluetooth: no se encontro"));
    assert(has_line(b, "Falta: Video NVIDIA libre (nouveau)") && has_line(b, "Falta: Firmware: firmware-iwl9000"));
    assert(has_line(b, "Driver oficial de NVIDIA: no disponible en AegisOS (se usa nouveau)"));
    assert(has_line(b, "No hay paquete de NVIDIA"));
    assert(!has_line(b, "Video Intel"));  // gpu-intel is not on this PC
    // live USB: the note warns, and no row is a license button
    assert(p.note().find("modo USB") != std::string::npos);
    for (const auto& it : p.items()) assert(it.label.find("licencia") == std::string::npos && it.label.find("NVIDIA") == std::string::npos);
}

static void test_install_progress_and_result() {
    Fake f;
    DriversPage p;
    p.start(f.env);
    f.answer(kScanNvidia);
    f.answer(kNvidiaInfo);
    f.answer(R"({"ok":true})");
    assert(p.on_accept(f.env) == false);
    assert(f.last() == R"({"cmd":"drivers_install","ids":["gpu-nvidia-nouveau","fw-firmware-iwl9000"]})");
    f.answer(R"({"ok":true,"cmd":"drivers_install","job":{"running":true,"done":false,"ok":false,"step":"download","id":"gpu-nvidia-nouveau","pkg":"firmware-nvidia","index":1,"count":2,"done_bytes":0,"total_bytes":100,"results":[]}})");
    assert(p.view == DriversPage::View::WORK && p.working());
    // about once a second
    p.tick(1000, f.env);
    assert(f.last() == R"({"cmd":"drivers_status"})");
    f.answer(R"({"ok":true,"job":{"running":true,"done":false,"ok":false,"step":"download","id":"gpu-nvidia-nouveau","index":1,"count":2,"done_bytes":50,"total_bytes":100,"results":[{"id":"x","ok":true}]}})");
    assert(p.percent() == 50 && has_line(p.body(), "Avance: 50 %") && has_line(p.body(), "Video NVIDIA libre (nouveau)"));
    size_t n = f.sent.size();
    p.tick(1200, f.env);  // too soon
    assert(f.sent.size() == n);
    p.tick(2100, f.env);
    f.answer(R"({"ok":true,"job":{"running":false,"done":true,"ok":true,"step":"persist","results":[{"id":"gpu-nvidia-nouveau","ok":false}],"persisted":true,"reboot_needed":true}})");
    assert(p.view == DriversPage::View::RESULT && p.job.ok && p.job.reboot_needed);  // "ok" of a result must not leak
    assert(has_line(p.body(), "Drivers instalados.") && has_line(p.body(), "Reinicia para usarlos."));
    assert(has_item(p.items(), "Reiniciar ahora"));
    p.set_focus(0);
    p.on_accept(f.env);
    assert(f.last() == R"({"cmd":"power_action","action":"reboot"})");
}

static void test_failure_codes() {
    Fake f;
    DriversPage p;
    p.start(f.env);
    f.answer(kScanNvidia);
    f.answer(kNvidiaInfo);
    f.answer(R"({"ok":true})");
    p.on_accept(f.env);
    f.answer(R"({"ok":false,"error":"ocupado"})");
    assert(p.view == DriversPage::View::RESULT && has_line(p.body(), "Ya hay una instalacion en marcha"));
    assert(has_item(p.items(), "Reintentar"));
    // a failed job: the code says why
    p.view = DriversPage::View::WORK;
    p.tick(5000, f.env);
    f.answer(R"({"ok":true,"job":{"running":false,"done":true,"ok":false,"code":"sin_red","detail":"sin conexion","results":[]}})");
    assert(p.view == DriversPage::View::RESULT && has_line(p.body(), "No hay conexion a internet"));
    // retry scans again
    p.set_focus(0);
    p.on_accept(f.env);
    assert(f.last() == R"({"cmd":"drivers_scan"})");
    f.answer("");  // the daemon did not answer
    assert(p.view == DriversPage::View::LIST && !p.scan_ok && has_line(p.body(), "no contesto"));
}

static void test_no_answer_while_working_and_resume() {
    Fake f;
    DriversPage p;
    p.view = DriversPage::View::WORK;
    p.tick(0, f.env);  // first poll
    f.answer("");
    p.tick(31000, f.env);
    assert(p.view == DriversPage::View::RESULT && p.job.code == "no_answer");
    // back into the screen while the daemon still installs: the progress comes back
    DriversPage q;
    q.start(f.env);
    f.answer(R"({"ok":true,"installed_system":true,"scan":{"devices":[{"kind":"gpu","maker":"intel"}],"candidates":[]}})");
    assert(f.last() == R"({"cmd":"drivers_status"})");
    f.answer(R"({"ok":true,"job":{"running":true,"done":false,"step":"install","id":"gpu-intel","index":1,"count":1,"results":[]}})");
    assert(q.view == DriversPage::View::WORK);
    assert(q.on_back(f.env));  // leaving never stops the install
}

static void test_nothing_to_install_and_labels() {
    Fake f;
    DriversPage p;
    p.start(f.env);
    f.answer(R"({"ok":true,"installed_system":true,"scan":{"devices":[{"kind":"gpu","maker":"intel"}],"candidates":[{"id":"gpu-intel","present":true,"installed":true,"recommended":false}]}})");
    f.answer(R"({"ok":true})");
    assert(p.installable() == 0 && p.items()[0].dim && p.note().empty());
    p.on_accept(f.env);
    assert(f.toast == "No falta ningun driver" && f.sent.size() == 2);
    assert(has_line(p.body(), "Instalado: Video Intel") && !has_line(p.body(), "NVIDIA"));
    assert(drv_label("wifi-realtek") == "Wi-Fi Realtek" && drv_label("fw-firmware-i915") == "Firmware: firmware-i915");
    assert(drv_error_text("md5_malo").find("danada") != std::string::npos && drv_error_text("zzz").find("Prueba otra vez") != std::string::npos);
}

int main() {
    test_scan_and_nvidia();
    test_install_progress_and_result();
    test_failure_codes();
    test_no_answer_while_working_and_resume();
    test_nothing_to_install_and_labels();
    std::cout << "test_drivers ok\n";
    return 0;
}
