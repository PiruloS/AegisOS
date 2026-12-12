// Tests of the network, sound, system and time logic (syslogic.hpp). No SDL.
#include "../src/syslogic.hpp"
#include "fake_env.hpp"

#include <iostream>

using namespace aegis::advui;

static void test_clock_12_24() {
    assert(format_clock(0, 5, false) == "00:05");
    assert(format_clock(12, 0, false) == "12:00");
    assert(format_clock(23, 59, false) == "23:59");
    assert(format_clock(0, 5, true) == "12:05 AM");
    assert(format_clock(12, 0, true) == "12:00 PM");
    assert(format_clock(23, 59, true) == "11:59 PM");
    assert(format_clock(9, 7, true) == "9:07 AM");
    assert(uptime_text(59) == "0 min" && uptime_text(3900) == "1 h 5 min" && uptime_text(90000) == "1 d 1 h");
    assert(mb_text(900) == "900 MB" && mb_text(1536) == "1.5 GB" && mb_text(41000) == "40 GB");
}

static void test_net_page() {
    Fake f;
    NetPage p;
    p.start(f.env, {{"AA:BB:CC:DD:EE:FF", "Mando BT"}});
    assert(p.items().size() == 6 && p.title() == "Red avanzada");
    // data of the network
    p.on_accept(f.env);
    assert(f.last() == R"({"cmd":"hw_net_info"})");
    f.answer(R"({"ok":true,"iface":"wlan0","ip":"192.168.0.44","mask":"255.255.255.0","gateway":"192.168.0.1","dns":["192.168.0.1","8.8.8.8"],"mac":"AA:BB:CC:DD:EE:01","kind":"wifi"})");
    assert(has_line(p.body(), "Direccion IP: 192.168.0.44") && has_line(p.body(), "DNS: 192.168.0.1  8.8.8.8") && has_line(p.body(), "Tipo: Wi-Fi"));
    assert(!p.on_dir("back", f.env) && p.title() == "Red avanzada");
    // no network
    p.on_accept(f.env);
    f.answer(R"({"ok":true,"kind":"none"})");
    assert(has_line(p.body(), "No hay conexion de red."));
    p.on_dir("back", f.env);
    // the test: the verdict says what fails
    p.set_focus(1);
    p.on_accept(f.env);
    assert(f.last() == R"({"cmd":"hw_net_test"})" && p.subtitle().find("Probando") == 0);
    f.answer(R"({"ok":true,"steps":[{"name":"gateway","ok":true,"ms":4},{"name":"dns","ok":false,"ms":3000},{"name":"internet","ok":true,"ms":21}],"verdict":"no_dns"})");
    assert(has_line(p.body(), "Router: Bien") && has_line(p.body(), "Nombres de internet: Falla") && has_line(p.body(), "fallan los nombres"));
    assert(p.body().back().level == 2);
    p.on_dir("back", f.env);
    // a missing program says so
    p.set_focus(1);
    p.on_accept(f.env);
    f.answer(R"({"ok":false,"error":"not_available"})");
    assert(has_line(p.body(), "No esta disponible en este equipo"));
    p.on_dir("back", f.env);
    // saved networks: forget asks first, "No" is the focused answer
    p.set_focus(2);
    p.on_accept(f.env);
    assert(f.last() == R"({"cmd":"hw_wifi_saved"})");
    f.answer(R"({"ok":true,"networks":[{"ssid":"Casa5G","id":0,"current":true},{"ssid":"Oficina","id":1,"current":false}]})");
    auto it = p.items();
    assert(it.size() == 3 && it[0].label == "Casa5G" && it[0].value == "En uso" && it[1].value.empty());
    p.set_focus(1);
    p.on_accept(f.env);
    assert(p.title() == "Olvidar esta red?" && p.subtitle() == "Oficina" && p.foc == 1);
    size_t n = f.sent.size();
    p.on_accept(f.env);  // "No, volver"
    assert(f.sent.size() == n && p.title() == "Redes Wi-Fi guardadas");
    p.set_focus(1);
    p.on_accept(f.env);
    p.set_focus(0);  // "Si, olvidar"
    p.on_accept(f.env);
    assert(f.last() == R"({"cmd":"hw_wifi_forget","ssid":"Oficina"})");
    f.answer(R"({"ok":true})");
    assert(f.toast == "Olvidado" && p.items().size() == 2 && p.title() == "Redes Wi-Fi guardadas");
    p.on_dir("back", f.env);
    // forget a Bluetooth device
    p.set_focus(4);
    p.on_accept(f.env);
    assert(p.title() == "Olvidar un dispositivo Bluetooth" && p.items()[0].label == "Mando BT");
    p.set_focus(0);
    p.on_accept(f.env);
    p.set_focus(0);
    p.on_accept(f.env);
    assert(f.last() == R"({"cmd":"hw_bt_forget","mac":"AA:BB:CC:DD:EE:FF"})");
    f.answer(R"({"ok":false,"error":"not_found"})");
    assert(f.toast == "No se encontro" && p.devs.size() == 1);
    p.on_dir("back", f.env);
    p.on_dir("back", f.env);
    // hidden network: the screen closes and asks the TV to open the typing screen
    p.set_focus(3);
    assert(p.on_accept(f.env) && p.take_action() == NetPage::Action::HIDDEN && p.take_action() == NetPage::Action::NONE);
}

static void test_sound_page() {
    Fake f;
    SoundPage p;
    p.start(f.env, false);
    p.on_dir("right", f.env);
    assert(f.last() == R"({"cmd":"hw_audio_mute","mute":true})");
    f.answer(R"({"ok":true,"hardware":{"audio":{"muted":true,"sinks":[{"id":"1","muted":false}]}}})");
    assert(p.muted && p.items()[0].value == "SI");
    p.on_dir("right", f.env);
    assert(f.last() == R"({"cmd":"hw_audio_mute","mute":false})");
    f.answer(R"({"ok":true,"hardware":{"audio":{"muted":false,"sinks":[{"id":"1","muted":true}]}}})");
    assert(!p.muted);
    p.set_focus(1);
    p.on_accept(f.env);
    assert(f.last() == R"({"cmd":"hw_audio_test"})");
    f.answer(R"({"ok":false,"error":"not_available"})");
    assert(f.toast == "No esta disponible en este equipo");
    p.set_focus(2);
    assert(p.on_accept(f.env));
}

static void test_system_page() {
    Fake f;
    SystemPage p;
    p.start(f.env);
    p.on_accept(f.env);
    assert(f.last() == R"({"cmd":"sys_about"})");
    f.answer(R"({"ok":true,"version":"1.1.0","build":"","space":"A","arch":"amd64","cpu":"Intel i3","gpu":"i915","ram_mb":3900,"uptime_s":812,"hostname":"box","ip":"192.168.0.44","mac":"AA:BB","live_media":false})");
    assert(has_line(p.body(), "Version de Aegis: 1.1.0") && has_line(p.body(), "Memoria: 3.8 GB") && has_line(p.body(), "Encendido hace: 13 min"));
    assert(has_line(p.body(), "Espacio de arranque: A"));
    p.on_dir("back", f.env);
    // storage and eject
    p.set_focus(1);
    p.on_accept(f.env);
    assert(f.last() == R"({"cmd":"sys_storage"})");
    f.answer(R"({"ok":true,"volumes":[{"mount":"/mnt/sda1/aegis","label":"Disco Principal","total_mb":58000,"free_mb":41000,"removable":false},{"mount":"/media/sdb1","label":"MiUSB","total_mb":8000,"free_mb":7000,"removable":true}],"usage":{"games_mb":1200,"saves_mb":3,"backups_mb":0,"apps_mb":40}})");
    auto it = p.items();
    assert(it.size() == 3 && it[0].value == "40 GB libres" && it[1].label == "MiUSB");
    assert(has_line(p.body(), "Juegos: 1.2 GB") && has_line(p.body(), "Partidas guardadas: 3 MB"));
    p.set_focus(0);
    size_t n = f.sent.size();
    p.on_accept(f.env);  // not removable: nothing is sent
    assert(f.sent.size() == n && f.toast == "Ese disco no se puede sacar");
    p.set_focus(1);
    p.on_accept(f.env);
    assert(f.last() == R"({"cmd":"sys_usb_eject","mount":"/media/sdb1"})");
    f.answer(R"({"ok":false,"error":"busy"})");
    assert(f.toast == "Hay otra tarea en marcha. Espera a que termine");
    p.on_dir("back", f.env);
    // logs
    p.set_focus(2);
    p.on_accept(f.env);
    p.set_focus(2);
    p.on_accept(f.env);
    assert(f.last() == R"({"cmd":"sys_logs","source":"kernel","lines":14})");
    f.answer(R"({"ok":true,"lines":["boot ok","wifi up"]})");
    assert(has_line(p.body(), "wifi up") && p.title() == "Ultimas lineas del registro");
    p.on_dir("back", f.env);
    assert(p.title() == "Registros");
    p.on_dir("back", f.env);
    // reset: two questions, and "No" is first
    p.set_focus(3);
    p.on_accept(f.env);
    assert(p.title() == "Restablecer los ajustes?" && p.foc == 0);
    n = f.sent.size();
    p.set_focus(1);
    p.on_accept(f.env);  // Seguir
    assert(p.title() == "Seguro?" && f.sent.size() == n);
    p.set_focus(0);
    p.on_accept(f.env);  // No, volver: nothing is sent
    assert(p.title() == "Informacion y mantenimiento" && f.sent.size() == n);
    p.set_focus(3);
    p.on_accept(f.env);
    p.set_focus(1);
    p.on_accept(f.env);
    p.set_focus(1);
    p.on_accept(f.env);  // Si, restablecer ahora
    assert(f.last() == R"({"cmd":"sys_reset_settings","confirm":"RESET"})");
    f.answer(R"({"ok":true,"backup_dir":"/home/tc/.aegis/reset_backup/20261211","restart":true})");
    assert(p.title() == "Ajustes restablecidos" && has_line(p.body(), "reset_backup"));
    p.set_focus(0);
    assert(p.on_accept(f.env) && p.restart_asked);
}

static void test_time() {
    Fake f;
    TimeCtl t;
    assert(!t.info.present && !t.h12());
    t.load(f.env);
    assert(f.last() == R"({"cmd":"sys_time_get"})");
    f.answer(R"j({"ok":true,"tz":"UTC","tz_label":"UTC","tz_posix":"UTC0","format":"24","now":"2026-12-11T20:00:00Z","ntp":{"last_ok":"","state":"never"},)j"
             R"j("zones":[{"id":"UTC","label":"UTC"},{"id":"America/Santiago","label":"Chile (Santiago)"},{"id":"America/Bogota","label":"Colombia"}]})j");
    assert(t.info.present && t.info.zones.size() == 3 && t.info.ntp_state == "never" && ntp_label("never") == "Aun no se ajusto");
    t.step_zone(1, f.env);
    assert(f.last() == R"({"cmd":"sys_time_set","tz":"America/Santiago"})");
    f.answer(R"j({"ok":true,"tz":"America/Santiago","tz_label":"Chile (Santiago)","tz_posix":"<-04>4<-03>,M9.1.6/24,M4.1.6/24","format":"24","ntp":{"state":"never"},"zones":[{"id":"UTC","label":"UTC"}]})j");
    assert(t.changed && t.info.tz_posix.find("<-04>4") == 0);
    t.changed = false;
    // a wrong zone is refused and nothing changes
    t.step_zone(-1, f.env);
    f.answer(R"({"ok":false,"error":"invalid_tz"})");
    assert(!t.changed && f.toast == "Esa zona horaria no se acepta" && t.info.tz == "America/Santiago");
    t.toggle_format(f.env);
    assert(f.last() == R"({"cmd":"sys_time_set","format":"12"})");
    f.answer(R"({"ok":true,"tz":"America/Santiago","format":"12","tz_posix":"x","zones":[]})");
    assert(t.h12() && t.changed);
    // sync without network: the error is said, the time block is still taken
    t.sync(f.env);
    assert(f.last() == R"({"cmd":"sys_time_sync"})");
    f.answer(R"({"ok":false,"error":"no_network","tz":"America/Santiago","format":"12","tz_posix":"x","ntp":{"state":"never"},"zones":[]})");
    assert(f.toast == "No hay conexion a internet");
    t.sync(f.env);
    f.answer(R"({"ok":true,"tz":"America/Santiago","format":"12","tz_posix":"x","ntp":{"state":"ok"},"zones":[]})");
    assert(f.toast == "La hora se ajusto" && t.info.ntp_state == "ok");
    // without the time block (old daemon): nothing breaks
    assert(!parse_time(R"({"ok":false,"error":"x"})").present);
}

static void test_install_row() {
    // no answer (old aegisd, or nothing yet): the row stays visible
    InstallRow r;
    assert(!r.hidden());
    r.take("");
    r.take(R"({"ok":true,"version":"0.7"})");  // an old aegisd has no live_media
    r.take(R"({"ok":false,"error":"unknown_command","live_media":false})");
    assert(!r.known && !r.hidden());
    // live media: visible
    r.take(R"({"ok":true,"live_media":true})");
    assert(r.known && !r.hidden());
    // installed: hidden
    r.take(R"({"ok":true,"live_media":false})");
    assert(r.hidden());
    // through the fake daemon
    Fake f;
    InstallRow q;
    q.load(f.env);
    assert(f.last() == R"({"cmd":"sys_about"})" && q.busy);
    f.answer(R"({"ok":true,"live_media":false,"version":"0.8.1"})");
    assert(!q.busy && q.hidden());
    // row numbers of Sistema (11 rows): row 0 is skipped only when hidden, only in category 4
    assert(settings_row_skipped(4, 0, true) && !settings_row_skipped(4, 0, false) && !settings_row_skipped(3, 0, true));
    assert(settings_step_row(4, 1, 1, 11, true) == 2 && settings_step_row(4, 1, -1, 11, true) == 10);
    assert(settings_step_row(4, 10, 1, 11, true) == 1 && settings_step_row(4, 10, 1, 11, false) == 0);
    assert(settings_step_row(4, 1, -1, 11, false) == 0 && settings_step_row(3, 0, -1, 9, true) == 8);
}

int main() {
    test_install_row();
    test_clock_12_24();
    test_net_page();
    test_sound_page();
    test_system_page();
    test_time();
    std::cout << "test_w7_sys ok\n";
    return 0;
}
