#include "../src/padlogic.hpp"

#include <cassert>
#include <iostream>

using namespace aegis::padui;

static const char* kReport =
    R"({"ok":true,"cmd":"pads_report","version":"1.1.0","phase":7,"pads":{"pads":[)"
    R"({"index":0,"name":"8BitDo Pro 2","guid":"03000000aaaa0000bbbb000000000000","virtual":false,"player":1,"known":true,"custom":false,"swap_ab":false},)"
    R"({"index":1,"name":"Mystery Pad","guid":"03000000cccc0000dddd000000000000","virtual":false,"player":2,"known":false,"custom":false,"swap_ab":true,"own_swap":true},)"
    R"({"index":2,"name":"Aegis Virtual Pad 1","virtual":true,"player":3,"known":true,"swap_ab":false}],)"
    R"("order":["03000000aaaa0000bbbb000000000000","","",""],"swap_ab":true}})";

int main() {
    Report r = parse_report(kReport);
    assert(r.ok && r.pads.size() == 3);
    assert(r.pads[0].name == "8BitDo Pro 2" && r.pads[0].player == 1 && r.pads[0].own_swap == -1);
    assert(!r.pads[1].known && r.pads[1].own_swap == 1 && r.pads[1].swap_ab);
    assert(r.pads[2].virt && r.pads[2].guid.empty());
    assert(r.order[0] == "03000000aaaa0000bbbb000000000000" && r.order[1].empty() && r.swap_ab);

    // Encoding of inputs per step.
    const auto& s = wiz_steps();
    Raw b; b.kind = Raw::BUTTON; b.index = 3;
    assert(encode_input(s[0], b) == "b3");
    Raw h; h.kind = Raw::HAT; h.index = 0; h.value = 1;
    assert(encode_input(s[0], h).empty());          // a hat is not a face button
    assert(encode_input(s[10], h) == "h0.1");       // dpup
    h.value = 3;
    assert(encode_input(s[10], h).empty());         // diagonal ignored
    Raw a; a.kind = Raw::AXIS; a.index = 1; a.value = -30000;
    assert(encode_input(s[15], a) == "a1~");        // lefty pushed down gave a negative value: inverted axis (L-2)
    Raw a2 = a; a2.value = 30000;
    assert(encode_input(s[15], a2) == "a1");        // normal axis
    assert(encode_input(s[14], a2) == "a1");        // leftx
    assert(encode_input(s[10], a) == "-a1");        // dpup on an axis
    a.value = 5000;
    assert(encode_input(s[15], a).empty());         // stick drift

    std::vector<std::string> got(s.size());
    got[0] = "b0"; got[1] = "b1"; got[2] = "b2"; got[3] = "b3"; got[10] = "h0.1";
    assert(build_mapping(got) == "a:b0,b:b1,x:b2,y:b3,dpup:h0.1");

    // Bluetooth texts by code.
    assert(bt_text("bt_idle") == nullptr);
    assert(bt_text("bt_searching") && bt_text("bt_searching")->level == 1);
    assert(bt_text("bt_failed_timeout")->level == 2);
    assert(bt_text("bt_failed_something_new")->level == 2);  // unknown failure still shows the generic advice

    // Screen logic with a fake daemon.
    std::vector<std::string> sent;
    std::string toast;
    Env e;
    e.rpc = [&](const std::string& cmd) {
        sent.push_back(cmd);
        return std::string(kReport);
    };
    e.toast = [&](const std::string& t) { toast = t; };
    Ctl c;
    c.open(e);
    assert(c.view == Ctl::View::MENU && sent.size() == 1 && c.rep.pads.size() == 3);

    // Players: take player 1, move it down, save.
    c.on_accept(e);  // "Jugadores 1 a 4"
    assert(c.view == Ctl::View::PLAYERS);
    c.on_accept(e);  // grab slot 0
    assert(c.grab);
    c.on_dir("down", e);
    assert(c.foc == 1 && c.slots[1].name == "8BitDo Pro 2" && c.slots[0].name == "Mystery Pad");
    c.on_dir("down", e);  // slot 2 is a phone: cannot swap with it
    assert(c.foc == 1);
    c.on_accept(e);  // drop
    assert(!c.grab);
    c.set_focus(4);
    c.on_accept(e);  // save
    assert(sent.back().find("\"set_player_order\"") != std::string::npos);
    assert(sent.back().find("\"03000000cccc0000dddd000000000000\",\"03000000aaaa0000bbbb000000000000\",\"\",\"\"") != std::string::npos);
    // The phone's slot is not a moveable player.
    c.set_focus(2);
    c.on_accept(e);
    assert(!c.grab && toast == "Este jugador no se puede mover");
    assert(!c.on_dir("back", e) && c.view == Ctl::View::MENU);

    // Mapping wizard on the unknown pad.
    c.set_focus(1);
    c.on_accept(e);  // "Mapear mandos"
    assert(c.view == Ctl::View::PADS);
    c.set_focus(1);  // Mystery Pad
    c.on_accept(e);
    assert(c.view == Ctl::View::PADOPT);
    c.set_focus(0);
    c.on_accept(e);
    assert(c.capturing());
    const std::string guid = "03000000cccc0000dddd000000000000";
    long long t = 1000;
    c.tick(t, e);
    auto press = [&](int idx) {
        Raw x; x.kind = Raw::BUTTON; x.index = idx; x.guid = guid; x.ms = t += 400;
        c.on_raw(x, e);
    };
    Raw other; other.kind = Raw::BUTTON; other.index = 9; other.guid = "03000000aaaa0000bbbb000000000000"; other.ms = t + 400;
    assert(c.on_raw(other, e) && c.wstep == 0);  // another pad is ignored
    press(0); press(1); press(2); press(3);
    press(3);  // already used at step y: refused, still waiting for start
    assert(c.wstep == 4 && !c.wnote.empty());
    press(7);
    assert(c.wstep == 5);
    // Optional steps run out of time one by one; the last ones finish the wizard and save.
    for (int i = 0; i < 20 && c.capturing(); ++i) { t += 7000; c.tick(t, e); t += 7000; c.tick(t, e); }
    assert(!c.capturing() && c.view == Ctl::View::PADOPT);
    bool saved = false;
    for (const auto& s2 : sent) {
        if (s2.find("\"pad_save_mapping\"") != std::string::npos && s2.find("a:b0,b:b1,x:b2,y:b3,start:b7") != std::string::npos) saved = true;
    }
    assert(saved);

    // A needed step with no press cancels the wizard.
    c.set_focus(0);
    c.on_accept(e);
    assert(c.capturing());
    t += 100000; c.tick(t, e); t += 21000; c.tick(t, e);
    assert(!c.capturing());

    // Swap A/B for this pad cycles: follows global (-1) -> on.
    c.set_focus(1);
    c.on_accept(e);
    assert(sent.back().find("\"pad_swap_ab\"") != std::string::npos);

    // M-3: with Env::post nothing waits. The answer arrives later; meanwhile a second accept is ignored.
    {
        std::vector<std::string> posted;
        std::function<void(const std::string&)> pending;
        std::string busy_msg, last_toast;
        int rpc_calls = 0;
        Env ae;
        ae.rpc = [&](const std::string&) { ++rpc_calls; return std::string(); };
        ae.toast = [&](const std::string& t) { last_toast = t; };
        ae.busy_toast = [&](const std::string& t) { busy_msg = t; };
        ae.post = [&](const std::string& cmd, std::function<void(const std::string&)> cb) {
            posted.push_back(cmd);
            pending = cb;
            return true;
        };
        Ctl ac;
        ac.open(ae);
        assert(posted.size() == 1 && posted[0].find("pads_report") != std::string::npos && ac.busy);
        assert(busy_msg == "Leyendo mandos...");
        pending(kReport);
        assert(!ac.busy && ac.rep.pads.size() == 3 && last_toast.empty());
        ac.set_focus(2);
        ac.on_accept(ae);  // swap A/B on all
        assert(ac.busy && busy_msg == "Guardando..." && posted.size() == 2 && rpc_calls == 0);
        ac.on_accept(ae);  // ignored while busy
        assert(posted.size() == 2);
        pending(kReport);
        assert(!ac.busy && last_toast == "Guardado");
        ac.set_focus(0);
        ac.on_accept(ae);  // players
        ac.set_focus(4);
        ac.on_accept(ae);  // save order
        pending("");       // no answer: the failure is shown
        assert(!ac.busy && last_toast == "No se pudo guardar");
    }

    std::cout << "test_pads OK\n";
    return 0;
}
