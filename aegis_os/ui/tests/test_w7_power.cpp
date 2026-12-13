// Tests of the energy page and the "the PC turns off" countdown (powerlogic.hpp). No SDL.
#include "../src/powerlogic.hpp"
#include "fake_env.hpp"

#include <iostream>

using namespace aegis::advui;

static const char* kCapsAll =
    R"({"ok":true,"cmd":"power_caps","caps":{"governor":true,"governors":["performance","ondemand","powersave"],)"
    R"("cec":false,"suspend":false,"rtc_wake":false,"is_root":true,"wol":true}})";
static const char* kCapsVm =
    R"({"ok":true,"cmd":"power_caps","caps":{"governor":false,"cec":false,"suspend":false,"rtc_wake":false,"is_root":false,"wol":false}})";

static void test_page_hides_what_is_missing() {
    Fake f;
    PowerPage p;
    p.start(f.env, 0, "", false);
    assert(f.last() == R"({"cmd":"power_caps"})");
    // before the answer only the always-there row and "Volver"
    assert(p.items().size() == 2 && p.items()[0].label == "Apagar el equipo sin uso" && p.items()[0].value == "Nunca");
    f.answer(kCapsVm);
    assert(p.items().size() == 2);  // a VM: no CPU profile, no Wake-on-LAN
    Fake g;
    PowerPage q;
    q.start(g.env, 60, "saver", true);
    g.answer(kCapsAll);
    auto it = q.items();
    assert(it.size() == 4 && it[0].value == "1 hora" && it[1].label == "Perfil de energia" && it[1].value == "Ahorro");
    assert(it[2].label == "Encender por red (Wake-on-LAN)" && it[2].value == "SI");
    assert(!has_item(it, "Suspender") && !has_item(it, "Apagar la TV"));  // never offered
}

static void test_page_changes() {
    Fake f;
    PowerPage p;
    p.start(f.env, 0, "", false);
    f.answer(kCapsAll);
    // right on "idle": Nunca -> 15 min
    p.on_step(1, f.env);
    assert(f.last() == R"({"cmd":"power_set","key":"idle_off_min","value":15})");
    f.answer(R"({"ok":true,"cmd":"power_set","power":{"idle_off_min":15,"profile":"","wol":false}})");
    assert(p.idle == 15 && p.items()[0].value == "15 min");
    assert(aegis::advui::idle_label(45) == "45 min" && aegis::advui::idle_label(0) == "Nunca");  // 0.9.0 A#2: the real value
    p.on_step(-1, f.env);  // back to Nunca (the daemon will say so)
    assert(f.last().find("\"value\":0") != std::string::npos);
    f.answer(R"({"ok":true,"power":{"idle_off_min":0,"profile":"","wol":false}})");
    p.on_step(-1, f.env);  // wraps to 4 hours
    assert(f.last().find("\"value\":240") != std::string::npos);
    f.answer(R"({"ok":true,"power":{"idle_off_min":240,"profile":"","wol":false}})");
    assert(p.items()[0].value == "4 horas");
    // profile
    p.set_focus(1);
    p.on_step(1, f.env);
    assert(f.last() == R"({"cmd":"power_set","key":"profile","value":"saver"})");
    f.answer(R"({"ok":false,"error":"no_governor"})");
    assert(f.toast == "Este equipo no tiene ese perfil" && p.profile.empty());  // a refused change is not shown
    p.on_step(1, f.env);
    f.answer(R"({"ok":true,"power":{"idle_off_min":240,"profile":"saver","wol":false}})");
    assert(p.items()[1].value == "Ahorro");
    // wake on lan toggles with Aceptar
    p.set_focus(2);
    assert(!p.on_accept(f.env));
    assert(f.last() == R"({"cmd":"power_set","key":"wol","value":true})");
    f.answer(R"({"ok":true,"power":{"idle_off_min":240,"profile":"saver","wol":true}})");
    assert(p.wol);
    p.set_focus(3);
    assert(p.on_accept(f.env));  // Volver
}

static void test_countdown_start_and_cancel() {
    Fake f;
    Countdown c;
    const long long min = 60 * 1000;
    // idle for less than the time: nothing is sent
    c.watch(1000, 29 * min, 30, true, f.env);
    assert(f.sent.empty() && !c.active);
    // not allowed (a game runs / an install works): nothing is sent even when idle for hours
    c.watch(2000, 500 * min, 30, false, f.env);
    assert(f.sent.empty());
    // "never": nothing
    c.watch(3000, 500 * min, 0, true, f.env);
    assert(f.sent.empty());
    // idle for long enough: ask the daemon for a 60 s countdown
    c.watch(4000, 31 * min, 30, true, f.env);
    assert(f.last() == R"({"cmd":"power_pending","action":"poweroff","seconds":60})");
    f.answer(R"({"ok":true,"pending":{"pending":true,"action":"poweroff","seconds_left":60,"blocked":""}})");
    assert(c.active && c.seconds_left == 60 && c.line() == "Se apaga en: 60 s");
    // while it counts it asks every second, never twice at the same time
    c.watch(4500, 31 * min, 30, true, f.env);
    assert(f.sent.size() == 1);
    c.watch(5100, 31 * min, 30, true, f.env);
    assert(f.sent.size() == 2 && f.last() == R"({"cmd":"power_pending"})");
    c.watch(5200, 31 * min, 30, true, f.env);
    assert(f.sent.size() == 2);  // still waiting for the answer
    f.answer(R"({"ok":true,"pending":{"pending":true,"seconds_left":58}})");
    assert(c.seconds_left == 58);
    // a missing answer keeps the notice (the daemon may still be counting)
    c.watch(6200, 31 * min, 30, true, f.env);
    f.answer("");
    assert(c.active);
    // a button: cancel
    c.cancel(f.env);
    assert(!c.active && f.last() == R"({"cmd":"power_cancel"})");
    f.answer(R"({"ok":true})");
}

static void test_countdown_refused_and_ended() {
    Fake f;
    Countdown c;
    const long long min = 60 * 1000;
    c.watch(1000, 61 * min, 60, true, f.env);
    f.answer(R"({"ok":false,"error":"busy"})");
    assert(!c.active);
    // the daemon said no: no new try for 5 minutes
    c.watch(2000, 62 * min, 60, true, f.env);
    c.watch(Countdown::kRetryMs - 1, 62 * min, 60, true, f.env);
    assert(f.sent.size() == 1);
    c.watch(1000 + Countdown::kRetryMs + 1, 70 * min, 60, true, f.env);
    assert(f.sent.size() == 2);
    f.answer(R"({"ok":true,"pending":{"pending":true,"seconds_left":60,"blocked":"busy:backup","blocked_by":["backup","import"]}})");
    assert(c.active && c.blocked == "busy:backup" && c.blocked_text() == "No se apaga: haciendo un respaldo");
    // it was cancelled somewhere else (the phone): the next answer says not pending and the notice goes away
    c.watch(1000 + Countdown::kRetryMs + 1200, 70 * min, 60, true, f.env);
    f.answer(R"({"ok":true,"pending":{"pending":false}})");
    assert(!c.active);
}

int main() {
    test_page_hides_what_is_missing();
    test_page_changes();
    test_countdown_start_and_cancel();
    test_countdown_refused_and_ended();
    std::cout << "test_w7_power ok\n";
    return 0;
}
