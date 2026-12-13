#include "../src/status.hpp"

#include <cassert>
#include <iostream>

int main() {
    const std::string sample =
        R"({"ok":true,"cmd":"status","version":"0.6.0","phase":5,"uinput_ok":true,)"
        R"("state":{"boots":4,"restored":true,"setup_done":true,"osk_mode":"always","switch_hdmi_720p":true,"unlimited_retro_fps":false,"cursor_mode":"always","cursor_speed":4,"ui_theme":"emerald","show_qr_home":false,"show_top_clock":true,"show_app_tags":false,"ui_scale_pct":115,"resolution":"1280x720","bg_streaming":"/tmp/bgs.png","bg_arcade":"/tmp/bga.png","favorites":["neogeo:mslug.zip"],)"
        R"("recent_games":[{"system":"neogeo","file":"mslug.zip","title":"Metal Slug - Super Vehicle-001"}]},)"
        R"("sys":{"arch":"amd64","mem_total_mb":1994,"mem_free_mb":1800,"uptime_s":42},)"
        R"("remote":{"pin":"4821","ip":"10.0.2.15","connected_count":2,"qr_size":25,"qr_bits":"111"},)"
        R"("arcade":{"session":{"active":false},"games":[{"title":"Metal Slug - Super Vehicle-001","systemKey":"neogeo","systemLabel":"Neo Geo","coreName":"mame2003_plus_libretro.so","fileName":"mslug.zip","coverPath":"/mnt/sda1/arcade/covers/neogeo/mslug.png","hasCover":true}]},)"
        R"("apps":[{"id":"app_store","name":"Instalar Apps","short":"APP","tag":"Universal","color":"#38BDF8","kind":"app_store","url":"http://127.0.0.1:8765/apps","widevine_720p":false},)"
        R"({"id":"web_demo","name":"MiStream","short":"MIS","tag":"Web App","color":"#0EA5E9","kind":"webapp","url":"https://stream.example.org","icon_path":"/tmp/n.png","custom":true,"hidden":true,"widevine_720p":true}],)"
        R"JSON("hardware":{"cpu":"Intel Celeron J4105","gpu_driver":"i915","has_drm":true,"vaapi":"iHD (H264/HEVC)",)JSON"
        R"("wifi":{"available":true,"connected":true,"iface":"wlan0","ssid":"Casa5G","ip":"192.168.1.44","networks":[{"ssid":"Casa5G","signal_pct":92,"security":"WPA2","connected":true}]},)"
        R"("bt":{"available":true,"powered":true,"devices":[{"mac":"F4:93:9F:11:22:33","name":"Pad","paired":true,"connected":true}]},)"
        R"("audio":{"backend":"pipewire","active_id":"hdmi0","active_label":"HDMI Audio","volume_pct":85,"sinks":[{"id":"hdmi0","label":"HDMI Audio","kind":"hdmi","default":true}]}},)"
        R"("install":{"active":false,"done":false,"percent":0,"boot_dev":"/dev/sdb","disks":[{"device":"/dev/sda","model":"KINGSTON","size_label":"120.0 GB","transport":"SATA","removable":false}]},)"
        R"("active_app":{"active":false}})";

    auto st = aegis::parse_daemon_status(sample);
    assert(st.connected);
    assert(st.uinput_ok);
    assert(st.version == "0.6.0");
    assert(st.phase == 5);
    assert(st.hw_gpu == "i915" && st.hw_has_drm && st.wifi_connected && st.wifi_ssid == "Casa5G");
    assert(st.bt_devs.size() == 1 && st.audio_backend == "pipewire" && st.audio_vol_pct == 85 && st.audio_sinks.size() == 1);
    assert(st.boots == 4);
    assert(st.restored);
    assert(st.switch_hdmi_720p);
    assert(st.limit_retro_fps);
    assert(st.cursor_mode == "always" && st.cursor_speed == 4);
    assert(st.ui_theme == "emerald" && !st.show_qr_home && st.show_top_clock && !st.show_app_tags && st.ui_scale_pct == 115 && st.resolution == "1280x720");
    assert(st.setup_done && st.osk_mode == "always");
    // 0.8.7 palette (tests/test_palette.cpp checks contrast)
    assert(aegis::resolve_theme("emerald").primary.g == 191);
    assert(aegis::resolve_theme("amber").primary.r == 227);
    assert(aegis::resolve_theme("mono").primary.r == 201);
    assert(st.install_disks.size() == 1 && st.install_disks[0].device == "/dev/sda" && st.install_boot_dev == "/dev/sdb");
    assert(st.mem_total_mb == 1994);
    assert(st.mem_free_mb == 1800);
    assert(st.uptime_s == 42);
    assert(st.pin == "4821");
    assert(st.ip == "10.0.2.15");
    assert(st.connected_count == 2);
    assert(st.qr_size == 25);
    assert(st.games.size() == 1);
    assert(st.games[0].favorite);
    assert(st.recents.size() == 1);
    assert(st.apps.size() == 2);
    assert(st.apps[1].widevine_720p);
    assert(st.apps[1].custom);
    assert(st.apps[1].hidden);
    assert(st.apps[1].icon_path == "/tmp/n.png");
    assert(st.bg_streaming == "/tmp/bgs.png");
    assert(st.bg_arcade == "/tmp/bga.png");

    // Pending installs (USB bundles and links) and the PIN switch.
    {
        const std::string with_pending =
            R"({"ok":true,"cmd":"status","state":{"boots":1,"require_pin":true},)"
            R"("pending":[{"id":"ab12cd34","source":"USB: /mnt/sdb1/AegisBundle","bundle_name":"Pack Demo","apps":[{"name":"MiPlayer","kind":"native","target":"apps/myplayer"},{"name":"WebDemo","kind":"webapp","target":"https://x.example"}],"config_keys":["tema","Wi-Fi Casa"],"created":1}]})";
        auto ps = aegis::parse_daemon_status(with_pending);
        assert(ps.require_pin);
        assert(ps.pending.size() == 1);
        assert(ps.pending[0].id == "ab12cd34" && ps.pending[0].name == "Pack Demo");
        assert(ps.pending[0].source == "USB: /mnt/sdb1/AegisBundle");
        assert(ps.pending[0].summary == "MiPlayer (programa), WebDemo | Cambia: tema, Wi-Fi Casa");
        assert(!aegis::parse_daemon_status(R"({"ok":true,"state":{"boots":1}})").require_pin);
        assert(aegis::parse_daemon_status(R"({"ok":true,"state":{"boots":1}})").pending.empty());
    // A1: games_rev, and an answer without "games" (daemon says: unchanged)
    {
        auto full = aegis::parse_daemon_status(R"({"ok":true,"games_rev":7,"arcade":{"games":[{"fileName":"a.zip","systemKey":"neogeo"}]}})");
        assert(full.has_games_rev && full.games_rev == 7 && full.games_present && full.games.size() == 1);
        auto same = aegis::parse_daemon_status(R"({"ok":true,"games_rev":7,"arcade":{"session":{"active":false}}})");
        assert(same.has_games_rev && same.games_rev == 7 && !same.games_present && same.games.empty());
        // M-2: "count" tells an empty list from an omitted one
        assert(same.games_count == -1);
        assert(aegis::parse_daemon_status(R"({"ok":true,"games_rev":8,"arcade":{"count":0}})").games_count == 0);
        assert(aegis::parse_daemon_status(R"({"ok":true,"games_rev":8,"arcade":{"count":12}})").games_count == 12);
        auto old = aegis::parse_daemon_status(R"({"ok":true,"state":{"boots":1}})");
        assert(!old.has_games_rev && !old.games_present);
    }
    // Launch errors and needs_gpu
    {
        auto none = aegis::parse_daemon_status(R"({"ok":true,"arcade":{"count":0}})");
        assert(none.launch_seq == -1 && none.needs_gpu_systems.empty());
        auto e = aegis::parse_daemon_status(R"({"ok":true,"arcade":{"launch_error":{"seq":3,"code":"missing_bios","title":"Falta la BIOS","msg":"Pon neogeo.zip"},"needs_gpu_systems":["n64","psp"]}})");
        assert(e.connected && e.launch_seq == 3 && e.launch_code == "missing_bios");
        assert(e.launch_title == "Falta la BIOS" && e.launch_msg == "Pon neogeo.zip");
        assert(e.needs_gpu_systems.count("n64") && !e.needs_gpu_systems.count("nes"));
        long long seen = 0; bool inited = false;
        assert(!aegis::launch_error_due(e, seen, inited) && seen == 3);   // first status: ignored
        assert(!aegis::launch_error_due(e, seen, inited));                // same seq: no repeat
        e.launch_seq = 4;
        e.arcade_active = true;
        assert(!aegis::launch_error_due(e, seen, inited));                // game still running
        e.arcade_active = false;
        assert(aegis::launch_error_due(e, seen, inited) && seen == 4);    // back on the TV: show once
        assert(!aegis::launch_error_due(e, seen, inited));
        auto w = aegis::wrap_text("uno dos tres cuatro cinco seis siete ocho", 10, 2);
        assert(w.size() == 2 && w[1].size() <= 10 && w[1].substr(w[1].size() - 3) == "...");
        aegis::DaemonStatus g; g.hw_has_drm = true; g.hw_gpu = "i915";
        assert(!aegis::no_real_gpu(g));
        g.hw_gpu = "virtio_gpu";
        assert(aegis::no_real_gpu(g));
    }
    }

    // Wave 6: app_launch_error (top-level; "apps" stays the catalog list).
    {
        auto none = aegis::parse_daemon_status(R"({"ok":true,"apps":[]})");
        assert(none.app_err_seq == -1);
        auto e = aegis::parse_daemon_status(R"J({"ok":true,"app_launch_error":{"seq":900,"code":"browser_exited","title":"La app se cerro sola (Netflix)","msg":"Abre la app otra vez.","title_en":"The app closed by itself (Netflix)","msg_en":"Open the app again."},"apps":[]})J");
        assert(e.connected && e.app_err_seq == 900 && e.app_err_title_en == "The app closed by itself (Netflix)");
        std::string ti, ms;
        aegis::app_err_text(e, ti, ms);
        assert(ti == "La app se cerro sola (Netflix)" && ms == "Abre la app otra vez.");
        e.lang = "en";
        aegis::app_err_text(e, ti, ms);
        assert(ti == "The app closed by itself (Netflix)" && ms == "Open the app again.");
        long long seen = 0; bool inited = false;
        assert(!aegis::app_launch_error_due(e, seen, inited) && seen == 900);  // first status: ignored
        assert(!aegis::app_launch_error_due(e, seen, inited));                 // same seq: no repeat
        e.app_err_seq = 901;
        e.app_active = true;
        assert(!aegis::app_launch_error_due(e, seen, inited));                 // another app is running
        e.app_active = false;
        assert(aegis::app_launch_error_due(e, seen, inited) && seen == 901);   // show once
        assert(!aegis::app_launch_error_due(e, seen, inited));
    }
    // Screen arrangement answers.
    {
        const std::string disp =
            R"({"ok":true,"cmd":"display_set_mode","display":{"available":true,"layout":"extend","pending":true,"revert_in_sec":15,)"
            R"("outputs":[{"name":"HDMI-1","connected":true,"primary":true,"active":true,"x":0,"y":0,"mode":"1920x1080","rate":60,)"
            R"("modes":[{"size":"1920x1080","width":1920,"height":1080,"rates":[60,50],"current":true,"preferred":true},{"size":"1280x720","width":1280,"height":720,"rates":[60],"current":false,"preferred":false}]},)"
            R"({"name":"DP-1","connected":true,"primary":false,"active":true,"x":1920,"y":0,"mode":"1280x1024","modes":[{"size":"1280x1024","width":1280,"height":1024,"rates":[75],"current":true,"preferred":true}]},)"
            R"({"name":"HDMI-2","connected":false,"primary":false,"active":false,"x":0,"y":0}]},"state":{"boots":1}})";
        auto ds = aegis::parse_display(disp);
        assert(ds.ok && ds.available && ds.pending && ds.revert_in_sec == 15 && ds.layout == "extend");
        assert(ds.outputs.size() == 3);
        assert(ds.outputs[0].name == "HDMI-1" && ds.outputs[0].primary && ds.outputs[0].mode == "1920x1080");
        assert(ds.outputs[0].modes.size() == 2 && ds.outputs[0].modes[1] == "1280x720");
        assert(ds.outputs[1].name == "DP-1" && !ds.outputs[1].primary && ds.outputs[1].mode == "1280x1024");
        assert(!ds.outputs[2].connected && ds.outputs[2].modes.empty());

        auto bad = aegis::parse_display(R"({"ok":false,"error":"needs_second_display","display":{"available":true,"layout":"primary_only","pending":false,"outputs":[]}})");
        assert(!bad.ok && bad.error == "needs_second_display" && bad.layout == "primary_only" && !bad.pending);
        auto none = aegis::parse_display("");
        assert(!none.ok && !none.error.empty());
    }

    auto empty_st = aegis::parse_daemon_status("");
    assert(!empty_st.connected);
    assert(empty_st.boots == 0);

    for (auto res : {std::pair<int, int>{1024, 768}, {1280, 720}, {1280, 800}, {1920, 1080}}) {
        auto m = aegis::compute_layout(res.first, res.second);
        assert(m.content_y > m.top_y + m.pill_h);
        assert(m.dock_y + m.dock_h < m.hint_y);
        assert(m.hint_y + m.hint_h <= m.height);
        int visible_tiles_w = m.dock_visible * m.dock_tile_w + (m.dock_visible - 1) * m.dock_gap;
        assert(visible_tiles_w <= m.width - m.margin * 2);
        assert(m.wheel_x + m.wheel_w <= m.width - m.margin + 2);
    }

    auto vols = aegis::parse_explorer_volumes(R"({"explorer_volumes":[{"id":"primary","device":"primary","mount_point":"/mnt/sda3/arcade","label":"Disco Principal","fs_type":"ext4","size_label":"Principal","free_mb":950,"is_primary":true}]})");
    assert(vols.size() == 1 && vols[0].id == "primary" && vols[0].free_mb == 950 && vols[0].is_primary);

    std::string bp;
    auto ents = aegis::parse_explorer_browse(R"({"explorer_path":"/mnt/sdb1","explorer_entries":[{"name":"SNES","path":"/mnt/sdb1/SNES","is_dir":true,"kind":"dir"},{"name":"pack.7z","path":"/mnt/sdb1/pack.7z","is_dir":false,"kind":"archive","detected_sys":"snes"}]})", &bp);
    assert(bp == "/mnt/sdb1" && ents.size() == 2 && ents[0].is_dir && ents[1].kind == "archive" && ents[1].detected_sys == "snes");

    auto rep = aegis::parse_import_report(R"({"import_report":{"imported_roms":5,"extracted_packs":2,"copied_bios":1,"target_root":"/mnt/disk2/AegisArcade/roms","triggered_scraper":true}})");
    assert(rep.imported_roms == 5 && rep.extracted_packs == 2 && rep.copied_bios == 1 && rep.triggered_scraper);

    // Imported theme: some colors set, the rest keep the Aegis default.
    auto th = aegis::parse_daemon_status(R"({"ok":true,"state":{"ui_theme":"custom","custom_theme":{"name":"Neon","primary":"#ff00aa","bg_top":"#0a0a14cc","border":"rojo"}}})");
    assert(th.has_custom_theme && th.custom_theme_name == "Neon");
    auto tp = aegis::theme_of(th);
    assert(tp.primary.r == 255 && tp.primary.g == 0 && tp.primary.b == 170 && tp.primary.a == 255);
    assert(tp.bg_top.r == 10 && tp.bg_top.a == 204);
    assert(tp.arcade.r == aegis::ARCADE_BLUE.r && tp.border.r == aegis::CARD_BORDER.r);
    auto th2 = aegis::parse_daemon_status(R"({"ok":true,"state":{"ui_theme":"custom","custom_theme":{"name":"Neon","primary":"#ff00ab"}}})");
    assert(th2.theme_key != th.theme_key);
    auto nt = aegis::parse_daemon_status(R"({"ok":true,"state":{"ui_theme":"custom"}})");
    assert(!nt.has_custom_theme && aegis::theme_of(nt).primary.r == aegis::ACCENT.r);

    // Pad map and left stick.
    auto pm = aegis::parse_daemon_status(R"({"ok":true,"state":{"pad_map":{"accept":1,"back":0,"mode":3,"menu":99}}})");
    assert(pm.pad_custom && pm.pad_accept == 1 && pm.pad_back == 0 && pm.pad_mode == 3 && pm.pad_menu == 6);
    auto pd = aegis::parse_daemon_status(R"({"ok":true,"state":{"ui_theme":"aegis"}})");
    assert(!pd.pad_custom && pd.pad_accept == 0 && pd.pad_back == 1 && pd.pad_menu == 6);
    assert(pd.screen_off_min == 15);  // not saved yet: default
    auto so0 = aegis::parse_daemon_status(R"({"ok":true,"state":{"screen_off_min":0}})");
    assert(so0.screen_off_min == 0);  // "never" must not turn into the default
    auto so30 = aegis::parse_daemon_status(R"({"ok":true,"state":{"screen_off_min":30}})");
    assert(so30.screen_off_min == 30);
    auto so7 = aegis::parse_daemon_status(R"({"ok":true,"state":{"screen_off_min":7}})");
    assert(so7.screen_off_min == 15);
    aegis::StickNav sn;
    assert(sn.axis(1, 5000, 0).empty());           // inside the dead zone
    assert(sn.axis(1, 20000, 100) == "down");      // fires at once
    assert(sn.repeat(300).empty());                // too early
    assert(sn.repeat(500) == "down");              // first repeat after 400 ms
    assert(sn.repeat(560).empty() && sn.repeat(640) == "down");  // then every 140 ms
    assert(sn.axis(1, 10000, 700).empty() && sn.dir == "down");  // between 8000 and 16000 keeps the hold
    assert(sn.axis(1, 3000, 800).empty() && sn.dir.empty());     // released
    assert(sn.repeat(5000).empty());
    assert(sn.axis(0, -30000, 900) == "left");
    assert(sn.axis(1, 31000, 910) == "down");      // dominant axis changes, fires again
    assert(sn.axis(2, 30000, 920).empty());        // other axes (triggers, right stick) are ignored

    // Button names by pad family.
    using aegis::PadFamily;
    assert(aegis::pad_button_glyph(PadFamily::XBOX, 0) == "A" && aegis::pad_button_glyph(PadFamily::XBOX, 3) == "Y");
    assert(aegis::pad_button_glyph(PadFamily::PLAYSTATION, 0) == "X" && aegis::pad_button_glyph(PadFamily::PLAYSTATION, 3) == "T");
    assert(aegis::pad_button_glyph(PadFamily::NINTENDO, 6) == "+" && aegis::pad_button_glyph(PadFamily::XBOX, 6) == ">");
    assert(aegis::pad_button_glyph(PadFamily::GENERIC, 0) == "1" && aegis::pad_button_glyph(PadFamily::GENERIC, 6) == "7");
    assert(aegis::pad_button_name(PadFamily::PLAYSTATION, 1) == "Circulo (O)");
    assert(aegis::pad_button_name(PadFamily::XBOX, 6) == "Menu (Start)");
    assert(aegis::pad_button_name(PadFamily::GENERIC, 3) == "Boton 4");
    assert(aegis::pad_button_name(PadFamily::PLAYSTATION, 9) == "L1" && aegis::pad_button_name(PadFamily::XBOX, 31) == "Boton 32");

    // Language: Spanish passes through; English uses exact, prefix and suffix tables; unknown text stays.
    {
        std::string buf;
        aegis::i18n::set_language("es");
        assert(aegis::i18n::tr("Ajustes del Sistema", buf) == "Ajustes del Sistema");
        aegis::i18n::set_language("en");
        assert(aegis::i18n::tr("Ajustes del Sistema", buf) == "System Settings");
        assert(aegis::i18n::tr("3 mandos conectados", buf) == "3 pads connected");
        assert(aegis::i18n::tr("Pantalla se apaga a los 15 min sin actividad", buf) == "Screen turns off after 15 min with no activity");
        assert(aegis::i18n::tr("412 juegos", buf) == "412 games");
        assert(aegis::i18n::tr("Paso 2 de 4", buf) == "Step 2 of 4");
        assert(aegis::i18n::tr("Aceptar: Boton B", buf) == "Accept: Button B");
        assert(aegis::i18n::tr("Atras: Cruz (X)", buf) == "Back: Cross (X)");
        assert(aegis::i18n::tr("Tema: Esmeralda", buf) == "Theme: Emerald");
        assert(aegis::i18n::tr("Abrir Instalar Apps", buf) == "Open Instalar Apps");  // app name is data, not translated
        assert(aegis::i18n::tr("Texto que no existe en la tabla", buf) == "Texto que no existe en la tabla");
        assert(aegis::i18n::tr("", buf).empty());
        aegis::i18n::set_language("fr");  // unknown language = Spanish
        assert(aegis::i18n::language() == "es");
        assert(aegis::i18n::tr("Ajustes del Sistema", buf) == "Ajustes del Sistema");
        auto lg = aegis::parse_daemon_status(R"({"ok":true,"state":{"lang":"en"}})");
        assert(lg.lang == "en");
        assert(aegis::parse_daemon_status(R"({"ok":true,"state":{"lang":"xx"}})").lang == "es");
        assert(aegis::parse_daemon_status(R"({"ok":true,"state":{}})").lang == "es");
    }

    // Plain-words errors.
    assert(aegis::explain_error("write /mnt/sdb1/x: No space left on device") == "el disco esta lleno: libera espacio");
    assert(aegis::explain_error("open x: read-only file system") == "el disco esta en solo lectura: usa otro USB");
    assert(aegis::explain_error("needs_second_display") == "conecta una segunda pantalla");
    assert(aegis::explain_error("") == "algo salio mal: intenta de nuevo");
    assert(aegis::explain_error("error raro 42") == "error raro 42");

    // System status screen.
    {
        aegis::DaemonStatus hs;
        hs.eth_connected = true;
        hs.uinput_ok = true;
        hs.require_pin = true;
        hs.mem_total_mb = 2000;
        hs.mem_free_mb = 1500;
        aegis::AudioSinkItem sk;
        sk.id = "s1";
        hs.audio_sinks.push_back(sk);
        aegis::ArcadeGameItem g;
        hs.games.push_back(g);
        auto h = aegis::build_health(hs, 2);
        assert(h.size() == 7 && aegis::health_worst(h) == 0);
        assert(h[1].detail == "2 mandos conectados" && h[3].detail == "1500 MB libres" && h[5].detail == "1 juego");
        hs.eth_connected = false;
        hs.uinput_ok = false;
        hs.mem_free_mb = 60;
        auto h2 = aegis::build_health(hs, 0);
        assert(aegis::health_worst(h2) == 2);
        assert(h2[0].level == 1 && !h2[0].advice.empty());          // no network: advice given
        assert(h2[1].detail == "Ningun mando" && h2[1].level == 1);
        assert(h2[3].level == 2 && h2[4].level == 2);                // memory almost full, remote broken
    }

    // Text on filled buttons: dark on light colors, white on dark ones.
    {
        aegis::Color nord{0x88, 0xc0, 0xd0, 255}, amber{0xff, 0xb3, 0x47, 255}, red{0xef, 0x44, 0x44, 255}, navy{0x1e, 0x29, 0x3b, 255};
        assert(aegis::text_on(nord).r == aegis::DARK_TEXT.r);
        assert(aegis::text_on(amber).r == aegis::DARK_TEXT.r);
        assert(aegis::text_on(navy).r == aegis::TEXT.r);
        assert(aegis::color_contrast(aegis::text_on(red), red) >= 4.5);
        assert(aegis::color_contrast(aegis::TEXT, aegis::TEXT) < 1.01);
    }

    // Rows that react to left / right (the pad reset row says "(< reinicia)": left must reach it).
    assert(!aegis::settings_row_is_horizontal(1, 7));  // pad buttons: Enter only, Left goes back (review 090 M3)
    assert(aegis::settings_row_is_horizontal(1, 8) && aegis::settings_row_is_horizontal(1, 5) && aegis::settings_row_is_horizontal(1, 6));
    assert(aegis::settings_row_is_horizontal(0, 6) && aegis::settings_row_is_horizontal(0, 8));
    assert(aegis::settings_row_is_horizontal(3, 4) && !aegis::settings_row_is_horizontal(4, 7));  // PIN: Enter only (M2)
    assert(!aegis::settings_row_is_horizontal(1, 3) && !aegis::settings_row_is_horizontal(4, 5) && !aegis::settings_row_is_horizontal(0, 7));
    assert(!aegis::settings_row_is_horizontal(9, 0));

    // Free interface size: 80..130 in steps of 5, stops at the ends.
    assert(aegis::next_scale_pct(100, 1) == 105 && aegis::next_scale_pct(100, -1) == 95);
    assert(aegis::next_scale_pct(130, 1) == 130 && aegis::next_scale_pct(80, -1) == 80);
    assert(aegis::next_scale_pct(87, 0) == 85 && aegis::next_scale_pct(200, 0) == 130 && aegis::next_scale_pct(10, 0) == 80);
    assert(aegis::parse_daemon_status(R"({"ok":true,"state":{"ui_scale_pct":125}})").ui_scale_pct == 125);
    assert(aegis::parse_daemon_status(R"({"ok":true,"state":{"ui_scale_pct":115}})").ui_scale_pct == 115);
    {
        auto small = aegis::compute_layout(1280, 800, 80), big = aegis::compute_layout(1280, 800, 130);
        assert(big.margin > small.margin);
    }

    // Per-console backgrounds.
    {
        auto bs = aegis::parse_daemon_status(R"({"ok":true,"state":{"bg_per_system":false},
            "system_accents":{"nes":"#EF4444","snes":"#818CF8","bad":12},
            "system_backdrops":{"nes":"/mnt/sda1/wallpapers/systems/nes.png","q":"a\"b\\c"},"system_backdrops_rev":42})");
        assert(!bs.bg_per_system);
        assert(bs.system_accents.size() == 2 && bs.system_accents["nes"] == "#EF4444" && bs.system_accents["snes"] == "#818CF8");
        assert(bs.system_backdrops["nes"] == "/mnt/sda1/wallpapers/systems/nes.png");
        assert(bs.system_backdrops["q"] == "a\"b\\c");
        assert(bs.system_backdrops_rev == 42);
        auto bd = aegis::parse_daemon_status(R"({"ok":true,"state":{}})");
        assert(bd.bg_per_system && bd.system_accents.empty() && bd.system_backdrops.empty());
        assert(aegis::parse_string_map(R"({"m":{}})", "m").empty());
        assert(aegis::parse_string_map(R"({"m":{"a":{"x":"y"},"b":"ok"}})", "m").size() == 1);
    }

    // Wave 5: accessibility, pairing QR, wizard, errors.
    {
        // Safe margin: at 5 % of 1280x720 the margins are 64 / 36 px; it never goes below the design values; 0 = design.
        auto d = aegis::compute_layout(1280, 720, 100, 0), s5 = aegis::compute_layout(1280, 720, 100, 5);
        assert(s5.margin == 64 && s5.top_y == 36);
        assert(s5.margin >= d.margin && s5.top_y >= d.top_y);
        assert(s5.height - (s5.hint_y + s5.hint_h) >= 36);  // the legend stays inside the safe area
        // Wave 7 (review M-2): the TV margin rules when it is set, even below the accessibility margin (5 % by default).
    assert(aegis::effective_safe_pct(5, 0) == 5 && aegis::effective_safe_pct(5, 2) == 2 && aegis::effective_safe_pct(5, 8) == 8);
    assert(aegis::effective_safe_pct(0, 0) == 0 && aegis::effective_safe_pct(3, 99) == 15);
    auto s10 = aegis::compute_layout(1920, 1080, 100, 10);
        assert(s10.margin == 192 && s10.top_y == 108);
        assert(aegis::compute_layout(1280, 720, 100, 99).margin == aegis::compute_layout(1280, 720, 100, 15).margin);  // clamped
        assert(s5.content_h >= 240);

        // Thick focus: only borders of 2 px or more grow.
        assert(aegis::focus_border_px(2, true) == 4 && aegis::focus_border_px(1, true) == 1 && aegis::focus_border_px(2, false) == 2);

        // High contrast: white text on black fills and white borders pass 7:1 (WCAG AAA); the accent too.
        aegis::DaemonStatus hc = aegis::parse_daemon_status(R"({"ok":true,"state":{"ui_theme":"emerald"},"access":{"safe_pct":7,"high_contrast":true,"thick_focus":false}})");
        assert(hc.access_present && hc.access_safe_pct == 7 && hc.access_contrast && !hc.access_thick);
        auto p = aegis::theme_of(hc);
        assert(aegis::color_contrast(aegis::TEXT, p.card_bg) >= 7.0 && aegis::color_contrast(aegis::TEXT, p.pill_bg) >= 7.0);
        assert(aegis::color_contrast(aegis::MUTED, p.pill_bg) >= 7.0);
        assert(aegis::color_contrast(p.border, p.card_bg) >= 7.0 && aegis::color_contrast(p.arcade, p.card_bg) >= 7.0);
        // Without the block (older daemon) and with a bad value: safe defaults.
        auto old = aegis::parse_daemon_status(R"({"ok":true,"state":{}})");
        assert(!old.access_present && old.access_safe_pct == 5 && !old.access_contrast && old.access_thick);
        assert(aegis::parse_daemon_status(R"({"ok":true,"access":{"safe_pct":4}})").access_safe_pct == 5);
        assert(aegis::theme_of(old).bg_top.r != 0 && aegis::theme_of(old).border.r != 255);

        // Pairing QR and launch error "what to do".
        auto pr = aegis::parse_daemon_status(R"({"ok":true,"remote":{"pin":"4821","ip":"10.0.0.5","tcp_port":8766,"pair_url":"aegisremote://pair?host=10.0.0.5&port=8766&pin=4821","pair_qr_size":25,"pair_qr_bits":"101"}})");
        assert(pr.tcp_port == 8766 && pr.pair_qr_size == 25 && pr.pair_qr_bits == "101" && pr.pair_url.rfind("aegisremote://pair?", 0) == 0);
        assert(aegis::parse_daemon_status(R"({"ok":true,"remote":{"pin":"1"}})").pair_qr_bits.empty());
        auto le = aegis::parse_daemon_status(R"({"ok":true,"arcade":{"launch_error":{"seq":5,"code":"crash","title":"t","msg":"m","todo":"Que hacer: x"}}})");
        assert(le.launch_todo == "Que hacer: x");

        // Settings row 5 (accessibility) changes with left / right; the guide has 5 steps and every step has buttons.
        for (int r = 0; r < 3; ++r) assert(aegis::settings_row_is_horizontal(5, r));
        assert(aegis::kWizardSteps == 5);
        for (int s = 0; s < aegis::kWizardSteps; ++s) assert(aegis::wizard_button_count(s) >= 2);
        // W5 fix L-4: steps 4 and 5 have their own "Omitir" button.
        assert(aegis::wizard_button_count(3) == 6 && aegis::wizard_button_count(4) == 3);
        // W5 fix L-1: the address under the pair QR is the host of pair_url.
        assert(aegis::pair_host("aegisremote://pair?host=192.168.1.20&port=8766&pin=1234", "10.0.0.1") == "192.168.1.20");
        assert(aegis::pair_host("", "10.0.0.1") == "10.0.0.1");
        assert(aegis::pair_host("aegisremote://pair?host=", "10.0.0.1") == "10.0.0.1");

        // Why an app did not open: says what to do; unknown text passes through.
        assert(aegis::explain_app_error("browser_not_installed").find("navegador") != std::string::npos);
        assert(aegis::explain_app_error("unknown_app: x").find("quitala") != std::string::npos);
        assert(!aegis::explain_app_error("").empty());
        assert(aegis::explain_app_error("weird") == "weird");
        // A text with no table entry stays as written (never hidden), and a known one is translated.
        aegis::i18n::set_language("en");
        std::string b1, b2;
        assert(aegis::i18n::tr("Texto que no existe", b1) == "Texto que no existe");
        assert(aegis::i18n::tr("Margen seguro", b2) == "Safe margin");
        assert(aegis::i18n::translate_en("La app Netflix se cerro sola. Que hacer: abrela otra vez; si se repite, revisa la red.").find("The app Netflix closed by itself") == 0);
        aegis::i18n::set_language("es");
    }
    std::cout << "C++ Phase 4 layout and status parser tests passed.\n";
    return 0;
}
