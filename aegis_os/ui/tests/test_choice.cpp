// 0.8.5: the drop-down list (choicelist.hpp) and the pages that use it. g++ -std=c++17 -Iui/src ui/tests/test_choice.cpp
#include <cassert>
#include <cstdio>

#include "powerlogic.hpp"
#include "retrologic.hpp"

using aegis::ChoiceList;

int main() {
    // The list itself.
    {
        ChoiceList c;
        int picked = -1;
        c.show("Prueba", {"Uno", "Dos", "Tres"}, 1, [&](int i) { picked = i; });
        assert(c.open && c.idx == 1 && c.cur == 1);
        assert(c.nav("down") && c.idx == 2);
        assert(c.nav("down") && c.idx == 0);  // wraps
        assert(c.nav("up") && c.idx == 2);
        c.accept();
        assert(!c.open && picked == 2);
        // Esc cancels, nothing is applied
        picked = -1;
        c.show("Prueba", {"Uno", "Dos", "Tres"}, 0, [&](int i) { picked = i; });
        c.nav("down");
        assert(c.nav("back") && !c.open && picked == -1);
        // Enter on the value in use only closes
        c.show("Prueba", {"Uno", "Dos"}, 1, [&](int i) { picked = i; });
        c.accept();
        assert(!c.open && picked == -1);
        // left/right are taken while open and move nothing
        c.show("Prueba", {"Uno", "Dos", "Tres"}, 1, [&](int i) { picked = i; });
        assert(c.nav("left") && c.nav("right") && c.idx == 1);
        c.close();
        assert(!c.nav("down"));  // closed: the key is not used
        c.show("Vacia", {}, 0, nullptr);
        assert(!c.open);
    }
    // A page: Enter on the idle row opens a list, Enter inside applies, Esc cancels.
    {
        aegis::advui::PowerPage pg;
        std::vector<std::string> sent;
        aegis::advui::Env env;
        env.rpc = [&](const std::string& cmd) -> std::string {
            sent.push_back(cmd);
            if (cmd.find("power_caps") != std::string::npos) return R"({"ok":true,"caps":{"governor":true,"wol":true,"governors":["powersave","performance"]}})";
            return R"({"ok":true,"power":{"idle_off_min":60,"profile":"","wol":false}})";
        };
        pg.start(env, 0, "", false);
        assert(!pg.pop.open);
        assert(!pg.accept(env) && pg.pop.open && pg.pop.labels.size() == 6);  // 0.9.0: Nunca, 15, 30 min, 1, 2, 4 horas
        pg.on_dir("down", env);
        pg.on_dir("down", env);
        pg.on_dir("down", env);
        assert(pg.pop.idx == 3);  // 1 hora
        pg.accept(env);
        assert(!pg.pop.open);
        bool found = false;
        for (const auto& s : sent) if (s.find("idle_off_min") != std::string::npos && s.find("60") != std::string::npos) found = true;
        assert(found);
        // Esc closes the list but not the screen
        assert(!pg.accept(env) && pg.pop.open);
        assert(!pg.on_dir("back", env) && !pg.pop.open);
        // Left on the same row opens the list too, instead of turning to the next value
        pg.on_dir("left", env);
        assert(pg.pop.open);
        pg.on_dir("back", env);
        // the Wake-on-LAN row has 2 values: it still switches at once (no list)
        pg.on_dir("down", env);
        pg.on_dir("down", env);
        assert(!pg.accept(env) && !pg.pop.open);
    }
    std::puts("test_choice ok");
    return 0;
}
