// 0.9.0 R3 TV-3: top bar with Energia, explorer in 2 rows, Home strip, Falta BIOS, notices, i18n.
// g++ -std=c++17 -Iui/src ui/tests/test_r3_tv3.cpp -o t && t
#include <algorithm>
#include <cassert>
#include <cstdio>

#include "importui.hpp"
#include "r3tv.hpp"
#include "status.hpp"

using namespace aegis;

static const int kRes[][2] = {{1366, 768}, {1024, 768}, {1920, 1080}, {1280, 720}, {1024, 600}};

static void test_top() {
    for (auto& r : kRes) {
        auto m = compute_layout(r[0], r[1]);
        auto px = [&](double v) { return std::max(1, int(v * m.scale + 0.5)); };
        auto t = r3::top_buttons(m.width, m.margin, m.top_y, m.pill_h, px(8));
        assert(r3::inside(t.power, 0, 0, m.width, m.height) && r3::inside(t.gear, 0, 0, m.width, m.height) && r3::inside(t.apps, 0, 0, m.width, m.height));
        assert(!r3::overlap(t.power, t.gear) && !r3::overlap(t.gear, t.apps));
        // the Streaming / Arcade pills are on the left: the three buttons must start to the right of them
        assert(t.apps.x > m.margin + 2 * m.pill_w + m.pill_gap);
        assert(t.power.x + t.power.w == m.width - m.margin);
    }
    assert(r3::kTopFocusMax == 4);
}

static void test_explorer() {
    for (auto& r : kRes) {
        auto m = compute_layout(r[0], r[1]);
        auto px = [&](double v) { return std::max(1, int(v * m.scale + 0.5)); };
        const int modal_w = std::min(m.width - m.margin * 2, px(900));
        const int inner = modal_w - px(56);
        for (bool assign : {false, true}) {
            auto e = r3::explorer_buttons(0, 0, inner, px(34), px(8), assign);
            const r3::Box* all[] = {&e.dest, &e.imp, &e.bios, &e.scrape, &e.assign};
            for (int i = 0; i < (assign ? 5 : 4); ++i) {
                assert(r3::inside(*all[i], 0, 0, inner, e.used_h));
                // an English label like "Import BIOS from this folder" needs about 190 px at scale 1
                assert(all[i]->w >= int(150 * m.scale));
                for (int j = i + 1; j < (assign ? 5 : 4); ++j) assert(!r3::overlap(*all[i], *all[j]));
            }
            assert(e.used_h == 2 * px(34) + px(8));
            if (!assign) assert(e.assign.w == 0);
        }
    }
}

static ArcadeGameItem G(const char* title, const char* sys, const char* file) {
    ArcadeGameItem g;
    g.title = title; g.system_key = sys; g.system_label = sys; g.file_name = file;
    return g;
}

static void test_strip() {
    for (auto& r : kRes) {
        auto m = compute_layout(r[0], r[1]);
        auto px = [&](double v) { return std::max(1, int(v * m.scale + 0.5)); };
        const int hero_y = m.content_y + px(18);
        const int y0 = hero_y + px(136) + px(44);  // under the two hero buttons
        auto s = r3::continue_strip(m.margin, y0, m.dock_y, m.width - m.margin * 2, px(12), px(22), px(210), px(52), px(78), 5);
        std::printf("%dx%d strip tiles=%zu h=%d\n", r[0], r[1], s.tiles.size(), s.area.h);
        if (s.area.w == 0) {
            // no room: allowed only on the smallest screens
            assert(r[1] <= 768);
            continue;
        }
        assert(r3::inside(s.area, 0, y0, m.width, m.dock_y));
        for (auto& t : s.tiles) assert(r3::inside(t, m.margin, y0, m.width - m.margin, m.dock_y));
        for (size_t i = 1; i < s.tiles.size(); ++i) assert(!r3::overlap(s.tiles[i - 1], s.tiles[i]));
    }
    // 1920x1080 and 1366x768 must have the strip (the owner's TVs); 1024x600 may drop it.
    for (int k : {0, 2}) {
        auto m = compute_layout(kRes[k][0], kRes[k][1]);
        auto px = [&](double v) { return std::max(1, int(v * m.scale + 0.5)); };
        const int y0 = m.content_y + px(18) + px(136) + px(44);
        auto s = r3::continue_strip(m.margin, y0, m.dock_y, m.width - m.margin * 2, px(12), px(22), px(210), px(52), px(78), 5);
        assert(!s.tiles.empty());
    }
    // games: newest first, missing ROMs skipped, cut to n
    std::vector<ArcadeGameItem> games = {G("A", "nes", "a.nes"), G("B", "snes", "b.sfc"), G("C", "gb", "c.gb")};
    std::vector<RecentItem> rec;
    RecentItem r1; r1.system = "snes"; r1.file = "b.sfc"; rec.push_back(r1);
    RecentItem r2; r2.system = "x"; r2.file = "gone.bin"; rec.push_back(r2);
    RecentItem r3; r3.system = "nes"; r3.file = "a.nes"; rec.push_back(r3);
    auto v = r3::strip_games(rec, games, 5);
    assert(v.size() == 2 && v[0].file_name == "b.sfc" && v[1].file_name == "a.nes");
    assert(r3::strip_games(rec, games, 1).size() == 1);
    assert(r3::strip_games({}, games, 5).empty());
}

static void test_status_fields() {
    DaemonStatus st = parse_daemon_status(
        "{\"connected\":true,\"remote\":{\"connected_count\":1,\"paired_phones\":[{\"ip\":\"192.168.1.33\",\"since\":1},{\"ip\":\"192.168.1.34\",\"since\":2}]},"
        "\"arcade\":{\"games\":[{\"title\":\"A\",\"systemKey\":\"ps1\",\"fileName\":\"a.cue\",\"missingBios\":[\"scph5501.bin\"]},"
        "{\"title\":\"B\",\"systemKey\":\"segacd\",\"fileName\":\"b.cue\",\"missingBios\":[\"bios_CD_U.bin\"]},"
        "{\"title\":\"C\",\"systemKey\":\"nes\",\"fileName\":\"c.nes\"},{\"title\":\"D\",\"systemKey\":\"nes\",\"fileName\":\"d.nes\",\"missingBios\":[\"x\"]}],"
        "\"import\":{\"importing\":false,\"done\":true,\"unclassified\":[\"disc.cue\",\"x.iso\"],\"unclassified_paths\":[\"/mnt/usb/disc.cue\",\"/mnt/usb/x.iso\"]}},"
        "\"app_launch_error\":{\"seq\":3,\"code\":\"app_closed\",\"app_id\":\"netflix\",\"can_retry\":true,\"title\":\"La app se cerro\",\"msg\":\"m\"}}");
    assert(r3::bios_missing(st, "ps1") && r3::bios_missing(st, "segacd") && !r3::bios_missing(st, "nes"));
    assert(st.app_err_code == "app_closed" && st.app_err_app_id == "netflix" && r3::notice_has_retry(st));
    assert(r3::notice_seconds(st) == 15);
    st.app_err_code = "widevine_missing"; assert(r3::notice_seconds(st) == 14);
    st.app_err_can_retry = false; st.app_err_code = "hdmi_720p_failed"; assert(r3::notice_seconds(st) == 10 && !r3::notice_has_retry(st));
    assert(st.paired_phones == 2);
    const auto unc = r3::unclassified_of(st);
    assert(unc.size() == 2 && unc[0].first == "disc.cue" && unc[1].second == "/mnt/usb/x.iso");
    // fallback: import_progress.unclassified[] = {name, path}
    DaemonStatus fb = parse_daemon_status("{\"connected\":true,\"arcade\":{\"import_progress\":{\"active\":false,\"phase\":\"listo\",\"unclassified\":[{\"name\":\"q.cue\",\"path\":\"/q.cue\"}]}}}");
    assert(r3::unclassified_of(fb).size() == 1);
    DaemonStatus none = parse_daemon_status("{\"connected\":true}");
    assert(!r3::bios_missing(none, "ps1") && !r3::notice_has_retry(none));
    assert(r3::disc_systems().size() >= 4 && std::string(r3::disc_systems()[0].key) == "ps1");
}

static void test_address() {
    assert(r3::clean_server_address(" 192.168.1.5 : 8096/ ") == "192.168.1.5:8096");
    assert(r3::clean_server_address("   ").empty());
    assert(r3::clean_server_address(std::string(300, 'a')).empty());
    assert(r3::media_kind_ok("jellyfin") && r3::media_kind_ok("plex") && !r3::media_kind_ok("emby"));
}

static void test_i18n() {
    // every new text has an English version (the table is exact: a missing one comes back unchanged)
    const char* es[] = {"Energia", "Continuar jugando", "Falta BIOS", "Reintentar", "Agregar apps de streaming",
                        "Agregar Jellyfin", "Agregar Plex", "Direccion del servidor", "Que consola es este disco?",
                        "Servidor agregado", "Consola elegida", "Direccion del servidor:", "Agregando servidor...", "Aceptar: Reintentar  |  Volver: cerrar",
                        "Reintentando...", "Falta la direccion del servidor", "Volver"};
    i18n::set_language("en");
    for (const char* s : es) {
        std::string b;
        const std::string& t = i18n::tr(s, b);
        if (t == s) std::printf("MISSING EN: %s\n", s);
        assert(t != s);
    }
    std::string b2;
    assert(i18n::tr("Elegir consola (3)", b2) == "Choose console (3)");
    assert(i18n::tr("No se pudo agregar el servidor: x", b2) == "Could not add the server: x");
    i18n::set_language("es");
}

int main() {
    test_top();
    test_explorer();
    test_strip();
    test_status_fields();
    test_address();
    test_i18n();
    std::puts("test_r3_tv3 OK");
    return 0;
}
