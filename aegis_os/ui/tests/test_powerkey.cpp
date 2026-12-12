// Tests of the power key question and the Apagando screen (powerkey.hpp). No SDL.
#include "../src/powerkey.hpp"
#include "fake_env.hpp"

#include <iostream>

using namespace aegis::advui;

static void test_question() {
    Fake f;
    PowerKeyCtl p;
    p.watch(0, f.env);
    assert(f.last() == R"({"cmd":"power_key"})");
    f.answer(R"({"ok":true,"cmd":"power_key","power_key":{"seq":0,"asking":false,"acked":false,"seconds_left":0,"devices":1}})");
    assert(!p.showing);
    p.watch(100, f.env);  // less than 500 ms: no new question
    assert(f.sent.size() == 1);
    p.watch(600, f.env);
    f.answer(R"({"ok":true,"power_key":{"seq":1,"asking":true,"acked":false,"seconds_left":4,"devices":1}})");
    assert(p.showing && f.last() == R"({"cmd":"power_key_ack"})");  // ack at once
    f.answer(R"({"ok":true,"power_key":{"seq":1,"asking":true,"acked":true,"seconds_left":20,"devices":1}})");
    assert(p.showing && p.seconds_left == 20 && f.sent.size() == 3);  // same seq: no second ack
    assert(p.devices == 1 && p.reads_button());  // 0.8.2: aegisd reads the button: the TV ignores SDLK_POWER
    // No
    p.no(f.env);
    assert(!p.showing && f.last() == R"({"cmd":"power_key_cancel"})");
    f.answer(R"({"ok":true,"power_key":{"seq":1,"asking":false,"acked":false,"seconds_left":0,"devices":1}})");
    assert(!p.showing);
    // new press, then Yes
    p.watch(2000, f.env);
    f.answer(R"({"ok":true,"power_key":{"seq":2,"asking":true,"acked":false,"seconds_left":4,"devices":1}})");
    assert(p.showing);
    f.answer(R"({"ok":true,"power_key":{"seq":2,"asking":true,"acked":true,"seconds_left":20,"devices":1}})");
    assert(p.yes() == R"({"cmd":"power_action","action":"poweroff"})" && !p.showing);
    // 20 s with no answer: the daemon says asking=false and the question goes away
    p.watch(4000, f.env);
    f.answer(R"({"ok":true,"power_key":{"seq":3,"asking":true,"acked":false,"seconds_left":4,"devices":1}})");
    f.answer(R"({"ok":true,"power_key":{"seq":3,"asking":true,"acked":true,"seconds_left":20,"devices":1}})");
    p.watch(30000, f.env);
    f.answer(R"({"ok":true,"power_key":{"seq":3,"asking":false,"acked":false,"seconds_left":0,"devices":1}})");
    assert(!p.showing);
}

static void test_old_daemon() {
    Fake f;
    PowerKeyCtl p;
    p.watch(0, f.env);
    f.answer(R"({"ok":false,"error":"unknown command"})");
    assert(!p.supported && !p.reads_button());  // old aegisd: the TV handles SDLK_POWER itself
    p.watch(5000, f.env);
    assert(f.sent.size() == 1);  // stops asking
    // no answer at all keeps asking
    Fake g;
    PowerKeyCtl q;
    q.watch(0, g.env);
    g.answer("");
    q.watch(600, g.env);
    assert(q.supported && g.sent.size() == 2);
}

static void test_shut_screen() {
    ShutScreen s;
    assert(!s.on());
    s.start(ShutScreen::What::REBOOT, 1000);
    assert(s.on() && s.title() == "Reiniciando...");
    assert(!s.expired(50000));
    s.start(ShutScreen::What::POWEROFF, 1000);
    assert(s.title() == "Apagando...");
    assert(s.expired(1000 + ShutScreen::kGiveUpMs) && !s.on());
}

int main() {
    test_question();
    test_old_daemon();
    test_shut_screen();
    std::cout << "test_powerkey ok\n";
    return 0;
}
