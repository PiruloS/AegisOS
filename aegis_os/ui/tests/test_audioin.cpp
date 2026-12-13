// Tests of the sound input logic (audioin.hpp) and the new Sound rows. No SDL.
#include "../src/audioin.hpp"
#include "../src/i18n.hpp"
#include "../src/settingsmenu.hpp"
#include "../src/status.hpp"
#include "fake_env.hpp"

#include <iostream>

using namespace aegis::audioin;

static const char* kMics =
    R"({"ok":true,"cmd":"audio_sources","audio_in":{"available":true,"backend":"pipewire","active_id":"usb1","active_label":"Micro USB","volume_pct":80,"muted":false,"sources":[{"id":"usb1","label":"Micro USB","kind":"usb","default":true},{"id":"an1","label":"Jack","kind":"analog","default":false}]}})";
static const char* kNone =
    R"({"ok":true,"cmd":"audio_sources","audio_in":{"available":false,"backend":"alsa","volume_pct":100,"muted":false,"sources":[]}})";

static void test_parse_and_rows() {
    Info i = parse_info(kMics);
    assert(i.loaded && i.available && i.sources.size() == 2 && i.volume_pct == 80 && !i.muted);
    assert(value_text(i) == "Micro USB");
    Info n = parse_info(kNone);
    assert(n.loaded && !n.available && value_text(n) == "Sin microfono");
    assert(value_text(Info{}) == "Mirando...");
    // the new rows: end of Sound, old coordinates cat 2 rows 7..10, the list scrolls (12 rows at most)
    using namespace aegis::smenu;
    assert(row_count(2) == 12 && row_count(2) <= kMaxRows);
    assert(is_id(2, 8, "audio_in") && is_id(2, 9, "audio_in_vol") && is_id(2, 10, "audio_in_mute") && is_id(2, 11, "audio_in_test"));
    assert(aegis::settings_row_is_horizontal(2, 8) && aegis::settings_row_is_horizontal(2, 9) && !aegis::settings_row_is_horizontal(2, 10));
    assert(aegis::i18n::translate_en("Entrada de sonido") == "Sound input");
    assert(aegis::i18n::translate_en("Sin microfono") == "No microphone");
}

static void test_ctl_commands() {
    Fake f;
    Ctl c;
    int redraws = 0;
    c.on_change = [&]() { ++redraws; };
    c.refresh_if_stale(f.env, 1000);
    assert(f.last() == R"({"cmd":"audio_sources"})");
    f.answer(kMics);
    assert(c.info.available && redraws == 1);
    c.refresh_if_stale(f.env, 3000);  // fresh: nothing is sent
    assert(f.sent.size() == 1);
    c.refresh_if_stale(f.env, 7000);
    assert(f.sent.size() == 2);
    f.answer(kMics);

    int cur = -1;
    auto l = c.labels(&cur);
    assert(l.size() == 2 && cur == 0 && l[1] == "Jack");
    c.choose(f.env, 1);
    assert(f.last() == R"({"cmd":"audio_source_set","id":"an1"})");
    f.answer(kMics);
    assert(f.toast.rfind("Entrada: ", 0) == 0);

    c.step_volume(f.env, 1);
    assert(f.last() == R"({"cmd":"audio_input_volume","percent":90})");
    f.answer(R"({"ok":true,"audio_in":{"available":true,"volume_pct":90,"muted":false,"sources":[{"id":"usb1","label":"Micro USB","default":true}]}})");
    assert(c.info.volume_pct == 90);
    c.set_volume(f.env, 250);  // clamped
    assert(f.last() == R"({"cmd":"audio_input_volume","percent":100})");
    f.answer(kMics);

    c.toggle_mute(f.env);
    assert(f.last() == R"({"cmd":"audio_input_mute","mute":true})");
    f.answer(R"({"ok":true,"audio_in":{"available":true,"volume_pct":80,"muted":true,"sources":[{"id":"usb1","label":"Micro USB","default":true}]}})");
    assert(c.info.muted && f.toast == "Microfono silenciado");

    c.choose(f.env, 0);
    f.answer(R"({"ok":false,"error":"unknown_source","audio_in":{"available":true,"volume_pct":80,"muted":false,"sources":[{"id":"usb1","label":"x","default":true}]}})");
    assert(f.toast == "Ese microfono ya no esta");
}

static void test_privacy_and_test_page() {
    Fake f;
    Ctl c;
    // Listing, volume and mute never ask the daemon to listen.
    c.refresh(f.env, 0);
    f.answer(kMics);
    c.step_volume(f.env, -1);
    f.answer(kMics);
    c.toggle_mute(f.env);
    f.answer(kMics);
    for (const auto& s : f.sent) assert(s.find("audio_input_test") == std::string::npos);

    MicTestPage p;
    p.start(f.env, &c);  // the owner pressed "Probar microfono"
    assert(f.last() == R"({"cmd":"audio_input_test"})" && c.testing && p.subtitle() == "Habla ahora... 3 s");
    assert(p.body()[0].text == "Escuchando...");
    f.answer(R"({"ok":true,"audio_in":{"available":true,"muted":false,"volume_pct":80,"sources":[{"id":"usb1","label":"Micro USB","default":true}]},"test":{"levels":[0,0,5,40,90,30,0],"peak":90,"heard":true}})");
    assert(!c.testing && c.test.ok && c.test.levels.size() == 7 && c.test.peak == 90);
    auto body = p.body();
    assert(body.size() == 3 && body[0].text.rfind("Nivel [", 0) == 0 && body[2].text == "Se oye bien" && wave_text(c.test.levels).size() == 7);
    // quiet and silence
    assert(verdict_text(5) == "Se oye muy bajo" && verdict_text(0) == "No se oye nada");
    assert(bar_text(0) == "[....................]" && bar_text(100) == "[####################]");
    // test again, then the error of a microphone that went away
    p.on_accept(f.env);
    assert(f.sent.back() == R"({"cmd":"audio_input_test"})");
    f.answer(R"({"ok":false,"error":"no_source"})");
    assert(p.body()[0].text == "Sin microfono");
    assert(p.on_dir("down", f.env) == false && p.foc == 1 && p.on_accept(f.env));  // Volver closes the screen

    // no microphone: the test does not even ask
    Fake g;
    Ctl d;
    d.refresh(g.env, 0);
    g.answer(kNone);
    const size_t before = g.sent.size();
    assert(!d.start_test(g.env) && g.sent.size() == before && d.test.error == "no_source");
}

int main() {
    test_parse_and_rows();
    test_ctl_commands();
    test_privacy_and_test_page();
    std::cout << "test_audioin OK\n";
    return 0;
}
