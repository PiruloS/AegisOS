// Tests of the game settings and the button remap pages (retrologic.hpp). No SDL.
#include "../src/retrologic.hpp"
#include "fake_env.hpp"

#include <iostream>

using namespace aegis::advui;

static const char* kCaps =
    R"({"ok":true,"cmd":"retro_caps","caps":[)"
    R"({"key":"aspect","kind":"enum","values":["core","4_3","16_9","full"],"default":"core","scopes":["global","system","game"]},)"
    R"({"key":"rewind","kind":"bool","default":"false","scopes":["global","system","game"],"warn":"heavy"},)"
    R"({"key":"show_fps","kind":"bool","default":"false","scopes":["global"]},)"
    R"({"key":"runahead","kind":"enum","values":["0","1","2"],"default":"0","scopes":["system","game"]}]})";

static const char* kPrefs =
    R"({"ok":true,"cmd":"retro_prefs_get","prefs":{"defs":[{"key":"aspect","kind":"enum","scopes":["global","system","game"]}],)"
    R"("global":{"aspect":"4_3"},"system":{"runahead":"1"},"game":{"rewind":"true"},)"
    R"("effective":{"aspect":{"value":"4_3","source":"global"},"rewind":{"value":"true","source":"game"},)"
    R"("runahead":{"value":"1","source":"system"}}},)"
    R"("remap":{"global":{"scope":"global","players":{}},"system":{"scope":"system","system":"snes","players":{"1":{"a":"b"}}},)"
    R"("game":{"scope":"game","system":"snes","file":"Metroid.sfc","players":{"1":{"x":"none","y":"y"}}}}})";

static void test_flat_map() {
    auto m = parse_flat_map(R"({"a":"b","x":"none","n":3,"o":{"k":"v"},"z":"q\"r"})");
    assert(m.size() == 3 && m["a"] == "b" && m["x"] == "none" && m["z"] == "q\"r");
    assert(parse_flat_map("{}").empty() && parse_flat_map("").empty());
}

static void test_game_prefs() {
    Fake f;
    GamePrefsPage p;
    p.start(f.env, "snes", "Metroid.sfc", "Super Metroid");
    assert(f.last() == R"({"cmd":"retro_caps","system":"snes"})");
    f.answer(kCaps);
    assert(f.last().find("retro_prefs_get") != std::string::npos && f.last().find("\"file\":\"Metroid.sfc\"") != std::string::npos);
    assert(!p.loaded);
    f.answer(kPrefs);
    assert(p.loaded && p.caps.size() == 4);
    // scope bar + rows of the "game" layer (show_fps is only global, so it is hidden) + reset + back
    auto it = p.items();
    assert(it[0].label == "Aplicar a" && it[0].value == "Este juego");
    assert(has_item(it, "Forma de la imagen") && has_item(it, "Rebobinar") && has_item(it, "Menos retardo del mando"));
    assert(!has_item(it, "Mostrar cuadros por segundo"));
    // where the value comes from
    assert(it[1].value == "4:3\tTodos");
    assert(it[2].value == "SI\tJuego");
    assert(it[3].value == "1 cuadro\tConsola");
    assert(p.note().find("gasta velocidad") == std::string::npos);  // aspect row focused: no warning
    p.set_focus(2);
    assert(p.note().find("gasta velocidad") != std::string::npos);  // rewind is "heavy"

    // right on "aspect": the game layer has no value, so Normal -> core (first value)
    p.set_focus(1);
    p.on_step(1, f.env);
    assert(f.last() == R"({"cmd":"retro_pref_set","scope":"game","system":"snes","file":"Metroid.sfc","key":"aspect","value":"core"})");
    f.answer(kPrefs);
    // left on "rewind" (set to true in the game layer): back to Normal = null
    p.set_focus(2);
    p.on_step(-1, f.env);
    assert(f.last() == R"({"cmd":"retro_pref_set","scope":"game","system":"snes","file":"Metroid.sfc","key":"rewind","value":false})");
    f.answer(kPrefs);
    // left again from "false"... the layer still says true in the fake, so it goes to false; "Normal" comes at the start
    // switch to the console layer: the bar moves, nothing is sent
    size_t before = f.sent.size();
    p.set_focus(0);
    p.on_step(1, f.env);
    assert(f.sent.size() == before && p.bar.scope() == "system");
    p.set_focus(1);
    p.on_step(1, f.env);
    assert(f.last().find("\"scope\":\"system\",\"system\":\"snes\",\"key\":\"aspect\"") != std::string::npos);
    assert(f.last().find("\"file\"") == std::string::npos);
    f.answer(kPrefs);
    // all games: only the settings that allow "global"; no system / file in the request
    p.set_focus(0);
    p.on_step(1, f.env);
    assert(p.bar.scope() == "global");
    assert(has_item(p.items(), "Mostrar cuadros por segundo") && !has_item(p.items(), "Menos retardo del mando"));
    // reset this layer
    p.set_focus(int(p.items().size()) - 2);
    size_t nb = f.sent.size();
    assert(!p.on_accept(f.env));  // first press only asks
    assert(f.sent.size() == nb && p.items()[p.items().size() - 2].value == "SEGURO? ACEPTAR OTRA VEZ");
    p.on_dir("up", f.env);  // moving the focus takes the question back
    assert(p.items()[p.items().size() - 2].value.empty());
    p.set_focus(int(p.items().size()) - 2);
    assert(!p.on_accept(f.env) && f.sent.size() == nb);
    assert(!p.on_accept(f.env));
    assert(f.last() == R"({"cmd":"retro_prefs_reset","scope":"global"})");
    f.answer(kPrefs);
    assert(f.toast == "Cambios borrados");
    // an error code is said in plain words, not shown raw
    p.set_focus(1);
    p.on_step(1, f.env);
    f.answer(R"({"ok":false,"error":"invalid_value"})");
    assert(f.toast == "Ese valor no se acepta");
    // Volver closes
    p.set_focus(int(p.items().size()) - 1);
    assert(p.on_accept(f.env));
    assert(p.on_dir("back", f.env));
}

static void test_game_prefs_all_games_and_failure() {
    Fake f;
    GamePrefsPage p;
    p.start(f.env, "", "", "");
    assert(f.last() == R"({"cmd":"retro_caps"})");
    assert(!p.bar.present() && p.title() == "Ajustes de todos los juegos");
    f.answer(R"({"ok":false,"error":"unavailable"})");
    assert(p.failed && !p.loaded && f.toast == "No esta disponible para esta consola");
    p.on_step(1, f.env);  // nothing to change while it is not loaded: no request
    assert(f.sent.size() == 1);
    assert(p.note().find("No se pudieron") == 0);
}

static void test_remap() {
    Fake f;
    RemapPage p;
    p.start(f.env, "snes", "Metroid.sfc", "Super Metroid");
    assert(f.last().find("retro_prefs_get") != std::string::npos);
    f.answer(kPrefs);
    assert(p.loaded);
    auto it = p.items();
    assert(it.size() == 1 + 16 + 2);
    assert(it[0].value == "Este juego");
    // the game layer: x -> none; y -> y is "no change"; the console layer: a -> b
    assert(p.effective("x").first == "none" && p.effective("x").second == "game");
    assert(p.effective("a").first == "b" && p.effective("a").second == "system");
    assert(p.effective("y").first.empty());
    assert(p.effective("b").first.empty());
    // row "Boton A" (index of "a" in the list = 1, +1 for the bar) shows B and where it comes from
    assert(it[2].label == "Boton A" && it[2].value == "B\tConsola");
    assert(it[4].label == "Boton X" && it[4].value == "Sin funcion\tJuego");

    // change button B in the game layer: Normal -> next button (a), the whole mapping of the layer is sent
    p.set_focus(1);
    p.on_step(1, f.env);
    assert(f.last().find("\"cmd\":\"remap_save\"") != std::string::npos);
    assert(f.last().find("\"scope\":\"game\",\"system\":\"snes\",\"file\":\"Metroid.sfc\",\"player\":1") != std::string::npos);
    assert(f.last().find("\"b\":\"a\"") != std::string::npos && f.last().find("\"x\":\"none\"") != std::string::npos);
    f.answer(kPrefs);
    // left on X (set to none) goes back to Normal: x leaves the mapping; y was identity so it stays too
    p.set_focus(4);
    p.on_step(-1, f.env);
    assert(f.last().find("\"x\"") == std::string::npos || f.last().find("\"x\":\"none\"") == std::string::npos);
    f.answer(kPrefs);
    // erasing the last entry of a layer sends remap_clear for player 1
    Fake g;
    RemapPage q;
    q.start(g.env, "", "", "");
    g.answer(R"({"ok":true,"remap":{"global":{"scope":"global","players":{"1":{"a":"b"}}}}})");
    assert(!q.bar.present() && q.title() == "Controles de todos los juegos");
    q.set_focus(1);  // Boton A (no bar row)
    q.on_step(-1, g.env);
    assert(g.last() == R"({"cmd":"remap_clear","scope":"global","player":1})");
    g.answer(R"({"ok":true,"remap":{"global":{"scope":"global","players":{}}}})");
    assert(q.effective("a").first.empty());
    // delete the whole layer
    q.set_focus(int(q.items().size()) - 2);
    size_t gn = g.sent.size();
    q.on_accept(g.env);  // first press only asks
    assert(g.sent.size() == gn && g.toast.find("Aceptar otra vez") == 0);
    q.on_accept(g.env);  // second press: only player 1 (the one that is shown)
    assert(g.last() == R"({"cmd":"remap_clear","scope":"global","player":1})");
    g.answer(R"({"ok":false,"error":"invalid_mapping"})");
    assert(g.toast == "Ese cambio de botones no se acepta");
}

// 0.8.5: rows with 3 or more values open a list; Aceptar inside the list sends the pick.
static void test_lists() {
    Fake f;
    GamePrefsPage p;
    p.start(f.env, "snes", "Metroid.sfc", "Super Metroid");
    f.answer(kCaps);
    f.answer(kPrefs);
    // "Aplicar a" has 3 layers: a list of 3
    p.set_focus(0);
    p.on_dir("right", f.env);
    assert(p.pop.open && p.pop.labels.size() == 3 && p.pop.labels[0] == "Este juego" && p.pop.cur == 0);
    p.on_dir("down", f.env);
    p.accept(f.env);
    assert(!p.pop.open && p.bar.scope() == "system");
    p.set_focus(0);
    p.accept(f.env);
    p.on_dir("back", f.env);  // Esc: the list closes, the layer stays
    assert(!p.pop.open && p.bar.scope() == "system");
    // a setting row: Normal + its values, the pick is sent
    p.set_focus(1);
    size_t n0 = f.sent.size();
    p.accept(f.env);
    assert(p.pop.open && p.pop.labels[0] == "Normal" && p.pop.labels.size() >= 3 && f.sent.size() == n0);
    p.on_dir("down", f.env);
    p.accept(f.env);
    assert(f.sent.size() == n0 + 1 && f.last().find("retro_pref_set") != std::string::npos);
    f.answer(kPrefs);
    // buttons: Normal, 15 buttons, Sin funcion
    Fake g;
    RemapPage q;
    q.start(g.env, "snes", "Metroid.sfc", "Super Metroid");
    g.answer(kPrefs);
    q.set_focus(1);
    q.accept(g.env);
    assert(q.pop.open && q.pop.labels.size() == 17 && q.pop.labels[0] == "Normal" && q.pop.labels.back() == "Sin funcion");
    q.on_dir("back", g.env);
    assert(!q.pop.open);
}

int main() {
    test_lists();
    test_flat_map();
    test_game_prefs();
    test_game_prefs_all_games_and_failure();
    test_remap();
    std::cout << "test_w7_retro ok\n";
    return 0;
}
