#pragma once

#include "i18n.hpp"

#include <algorithm>
#include <cctype>
#include <cmath>
#include <cstdlib>
#include <map>
#include <set>
#include <string>
#include <vector>

namespace aegis {

struct Color {
    unsigned char r;
    unsigned char g;
    unsigned char b;
    unsigned char a;
};

// 0.8.7 (Big Update): one calm palette. Background #12141A (not pure black), surface #1A1E26, border #2A303B,
// text #F2F0EB, secondary #A8ADB8, ONE accent #E07A5F (warm coral), ok #6BBF8A, warning #E3B341, error #D96C6C,
// info #6CA6D9. The old names stay so the screens do not change: STREAM_RED is now the error color (it was also the
// alarm red), ARCADE_BLUE is the accent (focus and selection), GOLD_FAV the warning amber.
constexpr Color BG_TOP{18, 20, 26, 255};
constexpr Color BG_BOTTOM{14, 16, 21, 255};
constexpr Color TEXT{242, 240, 235, 255};
constexpr Color MUTED{168, 173, 184, 255};
constexpr Color ACCENT{224, 122, 95, 255};
constexpr Color STREAM_RED{217, 108, 108, 255};
constexpr Color STREAM_RED_SOFT{217, 108, 108, 60};
constexpr Color ARCADE_BLUE{224, 122, 95, 255};
constexpr Color ARCADE_BLUE_SOFT{224, 122, 95, 60};
constexpr Color CARD_BG{26, 30, 38, 230};
constexpr Color PANEL_BG{26, 30, 38, 215};
constexpr Color CARD_BORDER{42, 48, 59, 255};
constexpr Color PILL_BG{26, 30, 38, 236};
constexpr Color DARK_TEXT{18, 20, 26, 255};
constexpr Color OK_GREEN{107, 191, 138, 255};
constexpr Color GOLD_FAV{227, 179, 65, 255};
constexpr Color WARN_AMBER{227, 179, 65, 255};
constexpr Color ERROR_RED{217, 108, 108, 255};
constexpr Color INFO_BLUE{108, 166, 217, 255};
struct ThemePalette {
    Color bg_top;
    Color bg_bot;
    Color primary;
    Color arcade;
    Color card_bg;
    Color panel_bg;
    Color pill_bg;
    Color border;
};

// 0.8.7: the 4 themes share the same shape: one accent (primary = arcade), a dark surface that is not pure black and
// text that reads at 4.5:1 or more (tests/test_palette.cpp checks it with the WCAG formula).
inline ThemePalette resolve_theme(const std::string& name) {
    if (name == "emerald") {
        return ThemePalette{
            Color{17, 24, 22, 255}, Color{13, 19, 17, 255},
            Color{95, 191, 149, 255}, Color{95, 191, 149, 255},
            Color{24, 34, 31, 230}, Color{24, 34, 31, 215},
            Color{24, 34, 31, 236}, Color{40, 54, 50, 255}
        };
    }
    if (name == "amber") {
        return ThemePalette{
            Color{23, 20, 15, 255}, Color{18, 16, 12, 255},
            Color{227, 165, 65, 255}, Color{227, 165, 65, 255},
            Color{33, 28, 21, 230}, Color{33, 28, 21, 215},
            Color{33, 28, 21, 236}, Color{58, 50, 38, 255}
        };
    }
    if (name == "mono") {
        return ThemePalette{
            Color{20, 21, 24, 255}, Color{16, 17, 20, 255},
            Color{201, 205, 212, 255}, Color{201, 205, 212, 255},
            Color{28, 30, 34, 230}, Color{28, 30, 34, 215},
            Color{28, 30, 34, 236}, Color{48, 51, 58, 255}
        };
    }
    return ThemePalette{
        BG_TOP, BG_BOTTOM,
        ACCENT, ACCENT,
        CARD_BG, PANEL_BG,
        PILL_BG, CARD_BORDER
    };
}
// "#RRGGBB" or "#RRGGBBAA". Returns false and leaves out untouched when the text is not a color.
inline bool parse_theme_hex(const std::string& s, Color& out) {
    if (s.size() != 7 && s.size() != 9) return false;
    if (s[0] != '#') return false;
    unsigned v[4] = {0, 0, 0, 255};
    for (size_t i = 0; i < (s.size() - 1) / 2; ++i) {
        unsigned n = 0;
        for (int k = 0; k < 2; ++k) {
            char c = s[1 + i * 2 + k];
            unsigned d;
            if (c >= '0' && c <= '9') d = unsigned(c - '0');
            else if (c >= 'a' && c <= 'f') d = unsigned(c - 'a' + 10);
            else if (c >= 'A' && c <= 'F') d = unsigned(c - 'A' + 10);
            else return false;
            n = n * 16 + d;
        }
        v[i] = n;
    }
    out = Color{(unsigned char)v[0], (unsigned char)v[1], (unsigned char)v[2], (unsigned char)v[3]};
    return true;
}

struct AppItem {
    std::string id;
    std::string name;
    std::string short_label;
    std::string tag;
    std::string color_hex;
    std::string kind;
    std::string url;
    std::string icon_path;
    bool custom = false;
    bool hidden = false;
    bool widevine_720p = false;
};

struct ArcadeGameItem {
    std::string title;
    std::string system_key;
    std::string system_label;
    std::string core_name;
    std::string rom_path;
    std::string file_name;
    std::string cover_path;
    std::string backdrop_path;
    bool has_cover = false;
    bool favorite = false;
    bool missing_bios = false;  // 0.9.0 R3: games[].missingBios is not empty (r3_contract.md d)
    int players = 1;            // 0.9.1: most players (1..4); only meaningful when players_known
    bool players_known = false; // false: the daemon has no data (or an old daemon): show "sin datos"
};

struct RecentItem {
    std::string system;
    std::string file;
    std::string title;
};

struct SystemItem {
    std::string key;
    std::string label;
    std::string short_core;
    int count = 0;
};

struct RemoteEventItem {
    std::string type;
    std::string value;
    std::string extra;
};

struct WiFiNetItem {
    std::string ssid;
    int signal_pct = 0;
    std::string security;
    bool connected = false;
};

struct BTDevItem {
    std::string mac;
    std::string name;
    bool paired = false;
    bool connected = false;
};

struct AudioSinkItem {
    std::string id;
    std::string label;
    std::string kind;
    bool is_default = false;
};

struct ExplorerVolItem {
    std::string id;
    std::string device;
    std::string mount_point;
    std::string label;
    std::string fs_type;
    std::string size_label;
    long long free_mb = 0;
    bool removable = false;
    bool read_only = false;
    bool is_primary = false;
};

struct ExplorerEntryItem {
    std::string name;
    std::string path;
    bool is_dir = false;
    std::string kind;
    std::string detected_sys;
};

struct ImportSummaryItem {
    int imported_roms = 0;
    int extracted_packs = 0;
    int copied_bios = 0;
    std::string target_root;
    bool triggered_scraper = false;
};

struct InstallDiskItem {
    std::string device;
    std::string model;
    std::string size_label;
    std::string transport;
    bool removable = false;
    bool existing = false;      // 0.9.1: the disk already holds AegisOS (aegisd refuses to wipe it without confirm_wipe)
    std::string ex_version;
};

// An install or settings change from a USB drive or a link that waits for the TV screen to accept it.
struct PendingItem {
    std::string id;
    std::string name;     // bundle name
    std::string source;   // "USB: /mnt/sdb1/AegisBundle" or "enlace: https://..."
    std::string summary;  // apps and settings in one line
};

struct DisplayOutputItem {
    std::string name;
    bool connected = false;
    bool primary = false;
    bool active = false;
    std::string mode;                // current resolution, "1920x1080"
    std::string preferred;           // the mode the panel itself prefers (xrandr "+"), "" when unknown
    std::vector<std::string> modes;  // resolutions the screen offers
};

// Answer of the display_* commands (screen arrangement and resolution). Kept apart from DaemonStatus: it only
// changes when the user touches the screen settings, and the periodic status poll must not wipe it.
struct DisplayState {
    bool ok = false;
    bool available = false;
    bool pending = false;       // a change waits for "keep it" before it reverts by itself
    int revert_in_sec = 0;
    std::string layout;         // primary_only, duplicate, extend, secondary_only or ""
    std::string error;
    std::vector<DisplayOutputItem> outputs;
};

struct DaemonStatus {
    bool connected = false;
    bool require_pin = false;
    // status.safe_mode: {"active": true, "reason": "crash_loop"} while the daemon sees /tmp/aegis_safe_mode (wave 4a).
    bool safe_mode = false;
    std::string safe_reason;
    // status.update: {"state": "idle|pending_reboot|testing|failed", ...} (wave 4b). "failed": the new version did not start.
    std::string update_state = "idle";
    // status.update_auto (0.9.1): the check for a new version at power-on
    bool ua_present = false, ua_enabled = true, ua_checking = false, ua_checked = false, ua_newer = false;
    std::string ua_latest, ua_error;
    std::vector<PendingItem> pending;
    bool uinput_ok = false;
    std::string version = "1.0.0";
    int phase = 7;
    int boots = 0;
    bool restored = false;
    bool switch_hdmi_720p = false;
    bool limit_retro_fps = true;
    std::string cursor_mode = "auto";
    int cursor_speed = 3;
    std::string ui_theme = "aegis";
    // Buttons (SDL numbers) the TV menus use. Defaults match the old fixed ones; the pad wizard changes them.
    int pad_accept = 0;
    int pad_back = 1;
    int pad_mode = 3;
    int pad_menu = 6;
    bool pad_custom = false;
    int screen_off_min = 15;             // minutes without input before the screen turns off; 0 = never
    // Wave 7: state.ui_overscan (0 to 10 % extra margin on every side) and state.power (power_set).
    int ui_overscan = 0;
    int power_idle_off_min = 0;          // minutes without input before the PC turns itself off; 0 = never
    std::string power_profile;           // "", "saver", "balanced" or "performance"
    bool power_wol = false;
    std::string lang = "es";             // interface language: "es" or "en"
    bool bg_per_system = true;           // each console has its own arcade background
    std::map<std::string, std::string> system_accents;    // console key -> "#RRGGBB"
    std::map<std::string, std::string> system_backdrops;  // console key -> image path (only consoles with one)
    long long system_backdrops_rev = 0;  // changes when any console image is added, replaced or removed
    bool has_custom_theme = false;       // an imported palette is stored (ui_theme may be "custom")
    ThemePalette custom_pal = resolve_theme("aegis");
    std::string custom_theme_name;
    std::string theme_key = "aegis|";    // changes when the theme name or any custom color changes
    bool show_qr_home = true;
    int paired_phones = 0;  // 0.9.0 (E6): phones paired with the TV (state.paired_phones; 0 when the daemon does not say)
    bool show_top_clock = true;
    bool show_app_tags = true;
    int ui_scale_pct = 100;
    std::string resolution;
    bool setup_done = false;
    std::string osk_mode = "auto";
    int mem_total_mb = 0;
    int mem_free_mb = 0;
    long long uptime_s = 0;
    std::string pin = "----";
    std::string ip = "127.0.0.1";
    int connected_count = 0;
    int qr_size = 0;
    std::string qr_bits;
    // Optional fields from the server (older servers do not send them; then nothing is shown or warned).
    std::string apk_url;        // "apk_url": where the phone downloads AegisRemote.apk
    int apk_qr_size = 0;        // "apk_qr_size"/"apk_qr_bits": a QR of apk_url, if the server makes one
    std::string apk_qr_bits;
    // Wave 5: the pairing QR. "pair_url" is "<ip>:<tcp port>" (what the APK 1.1.0 asks for by hand); the PIN is
    // not inside it, the screen shows it beside the QR. Empty with an older daemon: then no second QR is drawn.
    std::string pair_url;      // aegisremote://pair?host=..&port=..&pin=.. (what the QR holds)
    int tcp_port = 0;          // "tcp_port" of "remote": the port the app connects to by hand
    int pair_qr_size = 0;
    std::string pair_qr_bits;
    // Wave 5, accessibility (status.access). Without the block (older daemon): 5 % margin, thick focus, normal contrast.
    bool access_present = false;   // the answer carried an "access" block
    int access_safe_pct = 5;
    bool access_contrast = false;
    bool access_thick = true;
    int http_port = 0;          // "http_port" of "remote": the real web port (0 = the server did not say)
    bool pin_known = false;     // true only when the server sent "pin_enabled"
    bool pin_enabled = true;
    bool arcade_active = false;
    std::string arcade_title;
    bool arcade_scraping = false;
    int scrape_done = 0;
    int scrape_total = 0;
    int scrape_downloaded = 0;
    std::string scrape_current;
    bool arcade_importing = false;
    bool arcade_import_done = false;
    int import_roms = 0;
    int import_packs = 0;
    int import_bios = 0;
    std::string import_target;
    std::string import_progress_json;  // 0.8.7: {"import_progress":{...}} or "" (old aegisd)
    std::string import_err;
    bool app_active = false;
    std::string app_name;
    bool hdmi_720p_active = false;
    std::vector<std::string> favorites;
    std::vector<RecentItem> recents;
    std::string bg_streaming;
    std::string bg_arcade;
    std::vector<ArcadeGameItem> games;
    long long games_rev = 0;       // revision of the game list the daemon reports (A1)
    bool has_games_rev = false;    // false with an older daemon: it always sends the full list
    bool games_present = false;    // true when this answer carried the "games" key
    long long games_count = -1;    // "count" from the daemon's arcade block; -1 when absent (M-2)
    // Last launch failure the daemon reports (arcade.launch_error). seq -1 = field absent (older daemon).
    long long launch_seq = -1;
    std::string launch_code;       // missing_bios|core_failed|needs_gpu|missing_core|crash
    std::string launch_title;
    std::string launch_msg;
    std::string launch_todo;       // "Que hacer: ..." (one sentence per code, wave 5)
    // Last web app that closed by itself (top-level app_launch_error, wave 6). seq -1 = absent (older daemon).
    long long app_err_seq = -1;
    std::string app_err_title, app_err_msg, app_err_title_en, app_err_msg_en;
    std::string app_err_code, app_err_app_id;  // 0.9.0 R3: app_closed | widevine_missing | hdmi_720p_failed; the app to relaunch
    bool app_err_can_retry = false;
    std::set<std::string> bios_missing_systems;  // 0.9.0 R3: consoles where EVERY game has missingBios (computed from games[])
    std::vector<std::string> import_unc_names, import_unc_paths;  // arcade.import.unclassified / unclassified_paths (same order)
    std::set<std::string> needs_gpu_systems;  // system keys the daemon marks needs_gpu (arcade.needs_gpu_systems[], list of strings)
    std::vector<AppItem> apps;
    std::string hw_cpu = "x86_64";
    std::string hw_gpu = "vesa";
    bool hw_has_drm = false;
    std::string hw_vaapi = "inactivo";
    bool wifi_available = false;
    bool wifi_connected = false;
    bool eth_connected = false;
    std::string eth_iface;
    std::string eth_ip;
    std::string wifi_iface;
    std::string wifi_ssid;
    std::string wifi_ip;
    std::vector<WiFiNetItem> wifi_nets;
    bool bt_available = false;
    bool bt_powered = false;
    std::vector<BTDevItem> bt_devs;
    // State of the last Bluetooth scan / pair / connect (daemon field bt.op). Code is stable ("bt_failed_timeout").
    std::string bt_op_code;
    std::string bt_op_name;
    long long bt_op_seq = 0;
    std::string audio_backend = "alsa";
    std::string audio_active_id;
    std::string audio_active_label;
    int audio_vol_pct = 100;
    bool audio_muted = false;
    std::vector<AudioSinkItem> audio_sinks;
    bool install_active = false;
    bool install_done = false;
    int install_percent = 0;
    std::string install_step;
    std::string install_err;
    std::string install_warning;
    std::string install_target;
    std::string install_boot_dev;
    std::vector<InstallDiskItem> install_disks;
};

struct LayoutMetrics {
    int width;
    int height;
    double scale;
    int margin;
    int top_y;
    int top_h;
    int logo_h;
    int pill_w;
    int pill_h;
    int pill_gap;
    int hint_h;
    int hint_y;
    int content_y;
    int content_h;
    int dock_h;
    int dock_y;
    int dock_tile_w;
    int dock_tile_h;
    int dock_gap;
    int dock_visible;
    int qr_card_w;
    int qr_card_h;
    int qr_box;
    int wheel_x;
    int wheel_w;
    int wheel_row_h;
    int carousel_h;
    int cover_w;
    int cover_h;
    int radius;
};

// Text on a filled button: white (TEXT) or near-black (DARK_TEXT), whichever reads better on that fill.
// Same WCAG formula as state.CheckThemeContrast in Go. A light theme color (Nord blue, amber) gets dark text.
inline double color_luminance(Color c) {
    auto f = [](double x) {
        x /= 255.0;
        return x <= 0.03928 ? x / 12.92 : std::pow((x + 0.055) / 1.055, 2.4);
    };
    return 0.2126 * f(c.r) + 0.7152 * f(c.g) + 0.0722 * f(c.b);
}
inline double color_contrast(Color a, Color b) {
    double la = color_luminance(a), lb = color_luminance(b);
    if (la < lb) std::swap(la, lb);
    return (la + 0.05) / (lb + 0.05);
}
inline Color text_on(Color fill) {
    return color_contrast(TEXT, fill) >= color_contrast(DARK_TEXT, fill) ? TEXT : DARK_TEXT;
}
// The dimmed (not focused) version of a theme color used by the big buttons.
inline Color dim3_4(Color c) {
    return Color{(unsigned char)(c.r * 3 / 4), (unsigned char)(c.g * 3 / 4), (unsigned char)(c.b * 3 / 4), 255};
}

// Settings rows that change with left / right instead of leaving the row list.
//   cat 0: theme, streaming and arcade background, size, language
//   cat 1: cursor mode, gyro, resolution, screens, main screen resolution, pad buttons (left = reset), screen off
//   cat 2: volume, input volume, mute microphone          cat 3: background per console          cat 4: ask for PIN
//   cat 5 (accessibility, wave 5): safe margin, high contrast, thick focus
inline bool settings_row_is_horizontal(int cat, int row) {
    switch (cat) {
        case 0: return row <= 2 || row == 6 || row == 8;
        case 1: return row <= 2 || row == 5 || row == 6 || row == 8 || row == 9;  // 7 (pad buttons) is Enter only; 9: TV margin, wave 7
        case 2: return row == 2 || row == 8 || row == 9;  // 0.9.1: output volume, input volume, mute microphone
        case 3: return row == 4;
        case 5: return row <= 2;
        case 6: return row == 0 || row == 1 || row == 3;  // wave 7 "Hora e idioma": zone, 12/24 h, language
        default: return false;
    }
}

// Wave 7: the TV margin of the owner (state.ui_overscan) keeps the picture inside the visible part of the screen. When it
// is set (1 to 10) it is THE margin; at 0 the accessibility margin ("Margen seguro", 5 % by default) stays in charge.
// (A "bigger of the two" rule would make a TV margin below 5 % do nothing.)
inline int effective_safe_pct(int access_safe_pct, int ui_overscan) {
    return std::clamp(ui_overscan > 0 ? ui_overscan : access_safe_pct, 0, 15);
}

// Interface size: 80..130 percent in steps of 5 (same rule as normalizeScalePct in Go). dir -1/+1 moves one
// step and stops at the ends (it does not wrap: jumping from huge to tiny would be confusing); 0 only cleans.
inline int next_scale_pct(int cur, int dir) {
    int v = std::clamp(cur, 80, 130);
    v = ((v + 2) / 5) * 5;
    v += dir * 5;
    return std::clamp(v, 80, 130);
}

// safe_pct: free margin around the picture in percent of the screen (TVs cut the edges). It only ever makes the
// margins bigger than the design values, never smaller. 0 = the design values.
inline LayoutMetrics compute_layout(int width, int height, int scale_pct = 100, int safe_pct = 0) {
    LayoutMetrics m{};
    m.width = std::max(640, width);
    m.height = std::max(480, height);
    const double fit_scale = std::min(double(m.height) / 800.0, double(m.width) / 1280.0);
    m.scale = fit_scale * double(std::clamp(scale_pct, 80, 130)) / 100.0;
    // 0.8.5: the 0.68 floor keeps text readable, but on a small screen (under about 870 px high) it pushed the bottom
    // of the menus outside the screen. The floor never goes above what fits.
    if (m.scale < 0.68) m.scale = std::min(0.68, fit_scale);
    // 0.8.5: the user scale (up to 130 %) never makes the picture bigger than the screen on a small panel.
    if (m.scale > fit_scale * 1.0 && fit_scale < 0.9) m.scale = fit_scale;
    auto px = [&](double v) -> int { return std::max(1, int(v * m.scale + 0.5)); };

    const int safe_x = std::clamp(safe_pct, 0, 15) * m.width / 100;
    const int safe_y = std::clamp(safe_pct, 0, 15) * m.height / 100;
    m.margin = std::max(px(38), safe_x);
    m.top_y = std::max(px(20), safe_y);
    m.top_h = px(48);
    m.logo_h = px(38);
    m.pill_w = px(140);
    m.pill_h = px(38);
    m.pill_gap = px(8);

    m.hint_h = px(36);
    m.hint_y = m.height - std::max(px(16), safe_y) - m.hint_h;
    m.content_y = m.top_y + m.top_h + px(18);
    m.content_h = std::max(240, m.hint_y - px(12) - m.content_y);

    m.dock_h = px(148);
    m.dock_y = m.content_y + m.content_h - m.dock_h;
    m.dock_tile_w = px(152);
    m.dock_tile_h = px(94);
    m.dock_gap = px(12);
    int inner_w = m.width - m.margin * 2 - px(32);
    m.dock_visible = std::max(4, (inner_w + m.dock_gap) / (m.dock_tile_w + m.dock_gap));

    m.qr_box = px(142);
    m.qr_card_w = px(214);
    m.qr_card_h = px(236);

    m.wheel_w = std::min(px(450), int((m.width - m.margin * 2) * 0.42));
    m.wheel_x = m.width - m.margin - m.wheel_w - px(28);
    m.wheel_row_h = px(60);

    m.carousel_h = px(164);
    m.cover_w = px(144);
    m.cover_h = px(182);
    m.radius = px(18);
    return m;
}

inline Color parse_hex_color(const std::string& hex, Color fallback) {
    if (hex.size() != 7 || hex[0] != '#') return fallback;
    char* end = nullptr;
    unsigned long v = std::strtoul(hex.c_str() + 1, &end, 16);
    if (!end || *end != '\0') return fallback;
    return Color{
        static_cast<unsigned char>((v >> 16) & 0xFF),
        static_cast<unsigned char>((v >> 8) & 0xFF),
        static_cast<unsigned char>(v & 0xFF),
        255,
    };
}

namespace detail {

inline size_t find_key(const std::string& json, const std::string& key, size_t from = 0) {
    std::string pat = "\"" + key + "\"";
    size_t pos = json.find(pat, from);
    while (pos != std::string::npos) {
        size_t after = pos + pat.size();
        while (after < json.size() && std::isspace(static_cast<unsigned char>(json[after]))) ++after;
        if (after < json.size() && json[after] == ':') {
            ++after;
            while (after < json.size() && std::isspace(static_cast<unsigned char>(json[after]))) ++after;
            return after;
        }
        pos = json.find(pat, after);
    }
    return std::string::npos;
}

inline std::string extract_str(const std::string& json, const std::string& key, const std::string& def, size_t from = 0) {
    size_t pos = find_key(json, key, from);
    if (pos == std::string::npos || pos >= json.size() || json[pos] != '"') return def;
    ++pos;
    std::string out;
    while (pos < json.size() && json[pos] != '"') {
        if (json[pos] == '\\' && pos + 1 < json.size()) {
            if (pos + 5 < json.size() && json.compare(pos, 6, "\\u0026") == 0) {
                out.push_back('&');
                pos += 6;
                continue;
            }
            if (pos + 5 < json.size() && json.compare(pos, 6, "\\u003c") == 0) {
                out.push_back('<');
                pos += 6;
                continue;
            }
            if (pos + 5 < json.size() && json.compare(pos, 6, "\\u003e") == 0) {
                out.push_back('>');
                pos += 6;
                continue;
            }
            ++pos;
        }
        out.push_back(json[pos++]);
    }
    return out;
}

inline long long extract_int(const std::string& json, const std::string& key, long long def, size_t from = 0) {
    size_t pos = find_key(json, key, from);
    if (pos == std::string::npos || pos >= json.size()) return def;
    char* end = nullptr;
    long long v = std::strtoll(json.c_str() + pos, &end, 10);
    return (end != json.c_str() + pos) ? v : def;
}

inline bool extract_bool(const std::string& json, const std::string& key, bool def, size_t from = 0) {
    size_t pos = find_key(json, key, from);
    if (pos == std::string::npos) return def;
    if (json.compare(pos, 4, "true") == 0) return true;
    if (json.compare(pos, 5, "false") == 0) return false;
    return def;
}

inline std::string extract_slice(const std::string& json, const std::string& key, char open_ch, char close_ch) {
    size_t pos = find_key(json, key);
    if (pos == std::string::npos || pos >= json.size() || json[pos] != open_ch) return "";
    int depth = 0;
    bool in_str = false;
    for (size_t i = pos; i < json.size(); ++i) {
        char c = json[i];
        if (in_str) {
            if (c == '\\') { ++i; continue; }
            if (c == '"') in_str = false;
            continue;
        }
        if (c == '"') { in_str = true; continue; }
        if (c == open_ch) ++depth;
        else if (c == close_ch) {
            --depth;
            if (depth == 0) return json.substr(pos, i - pos + 1);
        }
    }
    return "";
}

inline std::vector<std::string> split_objects(const std::string& arr_json) {
    std::vector<std::string> objs;
    bool in_str = false;
    int depth = 0;
    size_t start = std::string::npos;
    for (size_t i = 0; i < arr_json.size(); ++i) {
        char c = arr_json[i];
        if (in_str) {
            if (c == '\\') { ++i; continue; }
            if (c == '"') in_str = false;
            continue;
        }
        if (c == '"') { in_str = true; continue; }
        if (c == '{') {
            if (depth == 0) start = i;
            ++depth;
        } else if (c == '}') {
            --depth;
            if (depth == 0 && start != std::string::npos) {
                objs.push_back(arr_json.substr(start, i - start + 1));
                start = std::string::npos;
            }
        }
    }
    return objs;
}

inline std::vector<std::string> split_strings(const std::string& arr_json) {
    std::vector<std::string> out;
    bool in_str = false;
    std::string cur;
    for (size_t i = 0; i < arr_json.size(); ++i) {
        char c = arr_json[i];
        if (!in_str) {
            if (c == '"') { in_str = true; cur.clear(); }
        } else {
            if (c == '\\' && i + 1 < arr_json.size()) { cur.push_back(arr_json[++i]); continue; }
            if (c == '"') { in_str = false; out.push_back(cur); }
            else cur.push_back(c);
        }
    }
    return out;
}

}  // namespace detail

inline std::vector<RemoteEventItem> parse_events(const std::string& json) {
    std::vector<RemoteEventItem> out;
    std::string arr = detail::extract_slice(json, "events", '[', ']');
    for (const auto& obj : detail::split_objects(arr)) {
        RemoteEventItem ev;
        ev.type = detail::extract_str(obj, "type", "");
        ev.value = detail::extract_str(obj, "value", "");
        ev.extra = detail::extract_str(obj, "extra", "");
        if (!ev.type.empty()) out.push_back(ev);
    }
    return out;
}

// Left stick as menu arrows. Press point 16000 of 32767, release point 8000 (so a shaky stick does not flicker).
// A direction fires at once, then repeats after 400 ms every 140 ms while the stick is held.
struct StickNav {
    int x = 0;
    int y = 0;
    std::string dir;
    long long next_ms = 0;

    static std::string pick(int x, int y, const std::string& cur) {
        const int on = 16000, off = 8000;
        int ax = x < 0 ? -x : x, ay = y < 0 ? -y : y;
        int limit = cur.empty() ? on : off;
        if (ax < limit && ay < limit) return "";
        if (ax >= ay) return x < 0 ? "left" : "right";
        return y < 0 ? "up" : "down";
    }
    // axis 0 = horizontal, 1 = vertical. Returns the direction to move now, or "".
    std::string axis(int axis_index, int value, long long now_ms) {
        if (axis_index == 0) x = value;
        else if (axis_index == 1) y = value;
        else return "";
        std::string nd = pick(x, y, dir);
        if (nd == dir) return "";
        dir = nd;
        if (dir.empty()) return "";
        next_ms = now_ms + 400;
        return dir;
    }
    // Call every loop turn. Returns the direction to move again while the stick is held.
    std::string repeat(long long now_ms) {
        if (dir.empty() || now_ms < next_ms) return "";
        next_ms = now_ms + 140;
        return dir;
    }
};

// Button names per pad family. Numbers follow SDL_GameControllerButton (A=0, B=1, X=2, Y=3, Back=4, Guide=5,
// Start=6, L3=7, R3=8, LB=9, RB=10, dpad 11-14). A pad that SDL does not know (GENERIC) only has raw numbers.
enum class PadFamily { GENERIC = 0, XBOX, PLAYSTATION, NINTENDO };

// One character for the round key icon in the bottom bar.
inline std::string pad_button_glyph(PadFamily f, int b) {
    if (f == PadFamily::GENERIC) return std::to_string(b + 1);
    if (f == PadFamily::PLAYSTATION) {
        switch (b) {
            case 0: return "X";  // Cruz
            case 1: return "O";  // Circulo
            case 2: return "C";  // Cuadrado
            case 3: return "T";  // Triangulo
            default: break;
        }
    } else {
        switch (b) {
            case 0: return "A";
            case 1: return "B";
            case 2: return "X";
            case 3: return "Y";
            default: break;
        }
    }
    switch (b) {
        case 4: return f == PadFamily::NINTENDO ? "-" : "<";
        case 6: return f == PadFamily::NINTENDO ? "+" : ">";
        case 9: return "L";
        case 10: return "R";
        case 7: return "L3";
        case 8: return "R3";
        default: return "?";
    }
}

// Full name in plain Spanish for the screens ("Cruz", "Boton A", "Start").
inline std::string pad_button_name(PadFamily f, int b) {
    if (f == PadFamily::GENERIC) return "Boton " + std::to_string(b + 1);
    if (f == PadFamily::PLAYSTATION) {
        switch (b) {
            case 0: return "Cruz (X)";
            case 1: return "Circulo (O)";
            case 2: return "Cuadrado";
            case 3: return "Triangulo";
            case 4: return "Share";
            case 6: return "Options";
            default: break;
        }
    } else {
        switch (b) {
            case 0: return "Boton A";
            case 1: return "Boton B";
            case 2: return "Boton X";
            case 3: return "Boton Y";
            case 4: return f == PadFamily::NINTENDO ? "Boton -" : "View (Select)";
            case 6: return f == PadFamily::NINTENDO ? "Boton +" : "Menu (Start)";
            default: break;
        }
    }
    switch (b) {
        case 5: return "Guia";
        case 7: return "Palanca izq. (L3)";
        case 8: return "Palanca der. (R3)";
        case 9: return f == PadFamily::PLAYSTATION ? "L1" : "Gatillo LB";
        case 10: return f == PadFamily::PLAYSTATION ? "R1" : "Gatillo RB";
        default: return "Boton " + std::to_string(b + 1);
    }
}

// Reads a flat JSON object of strings ({"nes":"#EF4444","snes":"/mnt/..."}) found under key. Escaped quotes,
// backslashes and slashes are read back; any other value type is skipped. At most 256 entries.
inline std::map<std::string, std::string> parse_string_map(const std::string& json, const std::string& key) {
    std::map<std::string, std::string> out;
    std::string obj = detail::extract_slice(json, key, '{', '}');
    if (obj.size() < 2) return out;
    size_t i = 1;
    auto read_str = [&](std::string& dst) -> bool {
        while (i < obj.size() && obj[i] != '"') {
            if (obj[i] == '}' ) return false;
            ++i;
        }
        if (i >= obj.size()) return false;
        ++i;
        dst.clear();
        while (i < obj.size() && obj[i] != '"') {
            if (obj[i] == '\\' && i + 1 < obj.size()) {
                char n = obj[i + 1];
                dst += (n == 'n') ? '\n' : (n == 't') ? '\t' : n;
                i += 2;
                continue;
            }
            dst += obj[i++];
        }
        if (i >= obj.size()) return false;
        ++i;
        return true;
    };
    while (i < obj.size() && out.size() < 256) {
        std::string k, v;
        if (!read_str(k)) break;
        while (i < obj.size() && (obj[i] == ' ' || obj[i] == ':')) ++i;
        if (i >= obj.size() || obj[i] != '"') {
            // Not a string value: skip to the next comma at this level.
            int depth = 0;
            while (i < obj.size()) {
                char c = obj[i];
                if (c == '{' || c == '[') ++depth;
                else if (c == '}' || c == ']') { if (depth == 0) break; --depth; }
                else if (c == ',' && depth == 0) break;
                ++i;
            }
            continue;
        }
        if (!read_str(v)) break;
        out[k] = v;
    }
    return out;
}

// "System status" screen: one line per thing a person cares about, with a plain advice when it is not fine.
struct HealthItem {
    std::string label;
    int level = 0;  // 0 fine, 1 look at it, 2 broken
    std::string detail;
    std::string advice;
};

inline std::vector<HealthItem> build_health(const DaemonStatus& st, int pads_connected) {
    std::vector<HealthItem> v;
    {
        bool up = st.eth_connected || st.wifi_connected;
        v.push_back({"Red", up ? 0 : 1, up ? "Conectado" : "Sin red", up ? "" : "Conecta un cable o configura el Wi-Fi en Ajustes"});
    }
    {
        std::string d = pads_connected == 1 ? "1 mando conectado" : (pads_connected > 1 ? std::to_string(pads_connected) + " mandos conectados" : "Ningun mando");
        v.push_back({"Mandos", pads_connected > 0 ? 0 : 1, d,
                     pads_connected > 0 ? "" : "Usa el celular (AegisRemote) o conecta un mando USB o Bluetooth"});
    }
    {
        bool ok = !st.audio_sinks.empty();
        v.push_back({"Audio", ok ? 0 : 1, ok ? "Salida lista" : "Sin salida de audio",
                     ok ? "" : "Revisa el cable HDMI o elige otra salida en Ajustes > Conectividad y Audio"});
    }
    {
        int free_mb = st.mem_free_mb;
        int lvl = (st.mem_total_mb > 0 && free_mb < 100) ? 2 : (st.mem_total_mb > 0 && free_mb < 250 ? 1 : 0);
        std::string d = lvl == 2 ? "Memoria casi llena" : (lvl == 1 ? "Poca memoria libre" : "Libre");
        if (lvl == 0 && st.mem_total_mb > 0) d = std::to_string(free_mb) + " MB libres";
        v.push_back({"Memoria", lvl, d, lvl == 0 ? "" : "Cierra apps o reinicia el equipo"});
    }
    v.push_back({"Control del celular", st.uinput_ok ? 0 : 2, st.uinput_ok ? "Listo" : "No funciona",
                 st.uinput_ok ? "" : "Reinicia el equipo; si sigue igual, guarda el diagnostico"});
    {
        bool has = !st.games.empty();
        v.push_back({"Juegos (ROMs)", has ? 0 : 1, has ? (st.games.size() == 1 ? std::string("1 juego") : std::to_string(st.games.size()) + " juegos") : "Sin juegos",
                     has ? "" : "Importa ROMs por USB o desde la web"});
    }
    v.push_back({"Seguridad", st.require_pin ? 0 : 1, st.require_pin ? "PIN activado" : "PIN apagado",
                 st.require_pin ? "" : "Cualquiera en tu red puede controlar el equipo. Puedes activarlo en Ajustes"});
    return v;
}

// Worst level of a health list.
inline int health_worst(const std::vector<HealthItem>& v) {
    int w = 0;
    for (const auto& h : v) w = h.level > w ? h.level : w;
    return w;
}

// First-start guide (wave 5): 0 language, 1 pad, 2 network, 3 screen and keyboard, 4 ready (two QR codes).
// The number of buttons of each step; the guide wraps around inside it.
constexpr int kWizardSteps = 5;
inline int wizard_button_count(int step) {
    switch (step) {
        case 0: return 3;  // language, next, skip
        case 1: return 4;  // map pads, next, back, skip
        case 2: return 4;  // network, next, back, skip
        case 3: return 6;  // size, theme, keyboard, next, back, skip
        default: return 3; // finish, back, skip
    }
}

// L-1: the address written under the pair QR is the host of pair_url (the same card the QR carries); fallback = ip.
inline std::string pair_host(const std::string& pair_url, const std::string& fallback_ip) {
    const size_t h = pair_url.find("host=");
    if (h == std::string::npos) return fallback_ip;
    const size_t b = h + 5;
    const size_t e = pair_url.find('&', b);
    const std::string v = pair_url.substr(b, e == std::string::npos ? std::string::npos : e - b);
    return v.empty() ? fallback_ip : v;
}
// Why an app (web app, browser) did not open: what happened, then what to do. Unknown errors pass through.
inline std::string explain_app_error(const std::string& raw) {
    std::string e;
    for (char c : raw) e += (c >= 'A' && c <= 'Z') ? char(c - 'A' + 'a') : c;
    auto has = [&](const char* s) { return e.find(s) != std::string::npos; };
    if (e.empty()) return "el servicio no contesto: espera unos segundos y prueba otra vez";
    if (has("browser_not_installed")) return "este equipo no tiene navegador: instala Brave desde Instalar Apps";
    if (has("unknown_app")) return "esa app ya no existe: quitala y agregala otra vez";
    if (has("app_launcher_disabled")) return "el lanzador de apps esta apagado: reinicia la interfaz";
    if (has("mpv_not_installed")) return "falta el reproductor de video: instala mpv";
    if (has("empty_url")) return "la app no tiene direccion: editala y escribe la URL";
    if (has("url_requires_https")) return "la direccion debe empezar con https://";
    if (has("invalid_url")) return "la direccion de la app no es valida: editala";
    if (has("invalid_kind")) return "el tipo de app no es valido: editala";
    return raw;
}

// Turns a technical error from the daemon into a sentence that says what to do. Unknown errors pass through.
inline std::string explain_error(const std::string& raw) {
    std::string e;
    for (char c : raw) e += (c >= 'A' && c <= 'Z') ? char(c - 'A' + 'a') : c;
    auto has = [&](const char* s) { return e.find(s) != std::string::npos; };
    if (e.empty()) return "algo salio mal: intenta de nuevo";
    if (has("needs_second_display")) return "conecta una segunda pantalla";
    if (has("no space") || has("disk full") || has("quota")) return "el disco esta lleno: libera espacio";
    if (has("read-only") || has("read only")) return "el disco esta en solo lectura: usa otro USB";
    if (has("permission denied") || has("operation not permitted")) return "sin permiso para escribir ahi: usa otro USB";
    if (has("no such file") || has("not found") || has("no_usb")) return "no se encontro: revisa que el USB siga conectado";
    if (has("timeout") || has("timed out") || has("i/o timeout")) return "tardo demasiado: revisa la red";
    if (has("invalid_pin")) return "PIN incorrecto: mira el PIN en la pantalla de Inicio";
    if (has("no_backup")) return "no hay copia para deshacer";
    // Codes of wave 4a (backup, restore, bundle checks): "porque ...: haz ..." in one line.
    if (has("no_space")) return "no hay espacio libre: libera espacio o usa otro USB";
    if (has("bad_checksum") || has("missing_file") || has("bad_backup")) return "el paquete esta danado: usa otro o copialo de nuevo";
    if (has("not_allowed")) return "ese lugar no esta permitido: usa un USB conectado";
    return raw;
}

// Wave 5, thick focus: a border of 2 px or more is the focus mark of an item. With the setting on it is drawn
// 2 px wider (4 px at design size). 1 px borders (items without focus) stay thin.
inline bool& thick_focus() {
    static bool v = true;
    return v;
}
inline void set_thick_focus(bool v) { thick_focus() = v; }
inline int focus_border_px(int border_px, bool thick) { return (thick && border_px >= 2) ? border_px + 2 : border_px; }

// High contrast: black panels, white borders, a bright accent. Text is already near white on these fills.
inline ThemePalette high_contrast_of(ThemePalette p) {
    p.bg_top = Color{0, 0, 0, 255};
    p.bg_bot = Color{0, 0, 0, 255};
    p.card_bg = Color{0, 0, 0, 255};
    p.panel_bg = Color{0, 0, 0, 255};
    p.pill_bg = Color{0, 0, 0, 255};
    p.border = Color{255, 255, 255, 255};
    p.arcade = Color{255, 221, 0, 255};
    p.primary = Color{255, 96, 96, 255};
    return p;
}

inline ThemePalette theme_of(const DaemonStatus& st) {
    ThemePalette p = (st.ui_theme == "custom" && st.has_custom_theme) ? st.custom_pal : resolve_theme(st.ui_theme);
    return st.access_contrast ? high_contrast_of(p) : p;
}

// True when the screen has no real GPU (no DRM, or a software/virtual driver): heavy systems may not run.
inline bool no_real_gpu(const DaemonStatus& st) {
    if (!st.hw_has_drm) return true;
    std::string g = st.hw_gpu;
    for (auto& c : g) c = static_cast<char>(std::tolower(static_cast<unsigned char>(c)));
    for (const char* v : {"vesa", "fbdev", "swrast", "llvmpipe", "virtio", "vmware", "vbox", "qxl", "bochs", "cirrus"})
        if (g.find(v) != std::string::npos) return true;
    return false;
}

// The launch error to show now, or nullptr. `seen` is the last seq already handled (-1 = not initialised yet:
// the first status only records its seq, so an old error is not replayed at boot). Updates `seen`.
// Shown only when no game/app is running, so it appears when the session returns to the TV.
inline bool launch_error_due(const DaemonStatus& st, long long& seen, bool& inited) {
    if (!st.connected) return false;
    if (!inited) {
        inited = true;
        seen = std::max(0LL, st.launch_seq);
        return false;
    }
    if (st.launch_seq <= seen) return false;
    if (st.arcade_active || st.app_active) return false;  // wait until the game is closed
    seen = st.launch_seq;
    return !(st.launch_title.empty() && st.launch_msg.empty());
}

// Same rule as launch_error_due for app_launch_error: the first status only records its seq; a higher seq is shown once,
// after the app is closed. Pick the texts with app_err_text.
inline bool app_launch_error_due(const DaemonStatus& st, long long& seen, bool& inited) {
    if (!st.connected) return false;
    if (!inited) {
        inited = true;
        seen = std::max(0LL, st.app_err_seq);
        return false;
    }
    if (st.app_err_seq <= seen) return false;
    if (st.arcade_active || st.app_active) return false;
    seen = st.app_err_seq;
    return !(st.app_err_title.empty() && st.app_err_msg.empty());
}

// Title and message of the app error in the TV language; falls back to Spanish when the English text is missing.
inline void app_err_text(const DaemonStatus& st, std::string& title, std::string& msg) {
    const bool en = st.lang == "en";
    title = (en && !st.app_err_title_en.empty()) ? st.app_err_title_en : st.app_err_title;
    msg = (en && !st.app_err_msg_en.empty()) ? st.app_err_msg_en : st.app_err_msg;
}

// Greedy word wrap by character count (the TV font has no cheap width probe here). Extra text ends with "...".
inline std::vector<std::string> wrap_text(const std::string& s, size_t max_chars, size_t max_lines) {
    std::vector<std::string> lines;
    std::string cur, word;
    auto flush_word = [&]() {
        if (word.empty()) return;
        if (!cur.empty() && cur.size() + 1 + word.size() > max_chars) { lines.push_back(cur); cur.clear(); }
        cur += (cur.empty() ? "" : " ") + word;
        word.clear();
    };
    for (char c : s) {
        if (c == ' ' || c == '\n') flush_word(); else word.push_back(c);
    }
    flush_word();
    if (!cur.empty()) lines.push_back(cur);
    if (max_chars < 4) max_chars = 4;
    if (lines.size() > max_lines) {
        lines.resize(max_lines);
        std::string& l = lines.back();
        if (l.size() > max_chars - 3) l.resize(max_chars - 3);
        l += "...";
    }
    return lines;
}

inline DaemonStatus parse_daemon_status(const std::string& json) {
    DaemonStatus st;
    if (json.empty()) return st;
    st.connected = detail::extract_bool(json, "ok", false);
    st.uinput_ok = detail::extract_bool(json, "uinput_ok", false);
    {
        std::string sm = detail::extract_slice(json, "safe_mode", '{', '}');
        st.safe_mode = detail::extract_bool(sm, "active", false);
        st.safe_reason = st.safe_mode ? detail::extract_str(sm, "reason", "unknown") : "";
    }
    {
        std::string up = detail::extract_slice(json, "update", '{', '}');
        st.update_state = up.empty() ? "idle" : detail::extract_str(up, "state", "idle");
        // 0.9.1: the check at power-on (status.update_auto); nothing is downloaded by it
        std::string ua = detail::extract_slice(json, "update_auto", '{', '}');
        if (!ua.empty()) {
            st.ua_present = true;
            st.ua_enabled = detail::extract_bool(ua, "enabled", true);
            st.ua_checking = detail::extract_bool(ua, "checking", false);
            st.ua_checked = detail::extract_bool(ua, "checked", false);
            st.ua_newer = detail::extract_bool(ua, "newer", false);
            st.ua_latest = detail::extract_str(ua, "latest", "");
            st.ua_error = detail::extract_str(ua, "error", "");
        }
    }
    st.version = detail::extract_str(json, "version", st.version);
    st.phase = int(detail::extract_int(json, "phase", st.phase));

    std::string st_obj = detail::extract_slice(json, "state", '{', '}');
    if (!st_obj.empty()) {
        st.boots = int(detail::extract_int(st_obj, "boots", st.boots));
        st.restored = detail::extract_bool(st_obj, "restored", st.restored);
        st.switch_hdmi_720p = detail::extract_bool(st_obj, "switch_hdmi_720p", false);
        st.limit_retro_fps = !detail::extract_bool(st_obj, "unlimited_retro_fps", false);
        st.cursor_mode = detail::extract_str(st_obj, "cursor_mode", "auto");
        st.cursor_speed = int(detail::extract_int(st_obj, "cursor_speed", 3));
        if (st.cursor_speed < 1 || st.cursor_speed > 5) st.cursor_speed = 3;
        st.ui_theme = detail::extract_str(st_obj, "ui_theme", "aegis");
        st.lang = detail::extract_str(st_obj, "lang", "es") == "en" ? "en" : "es";
        st.bg_per_system = detail::extract_bool(st_obj, "bg_per_system", true);
        {
            st.ui_overscan = std::clamp(int(detail::extract_int(st_obj, "ui_overscan", 0)), 0, 15);
            std::string pw = detail::extract_slice(st_obj, "power", '{', '}');
            int im = int(detail::extract_int(pw, "idle_off_min", 0));
            st.power_idle_off_min = (im == 30 || im == 60 || im == 120 || im == 240) ? im : 0;
            st.power_profile = detail::extract_str(pw, "profile", "");
            st.power_wol = detail::extract_bool(pw, "wol", false);
        }
        {
            int so = int(detail::extract_int(st_obj, "screen_off_min", 15));
            st.screen_off_min = (so == 0 || so == 5 || so == 10 || so == 15 || so == 30 || so == 60) ? so : 15;
        }
        {
            std::string pm = detail::extract_slice(st_obj, "pad_map", '{', '}');
            st.pad_custom = !pm.empty();
            auto pick = [&](const char* key, int def) {
                int v = int(detail::extract_int(pm, key, def));
                return (v >= 0 && v <= 31) ? v : def;
            };
            st.pad_accept = pick("accept", 0);
            st.pad_back = pick("back", 1);
            st.pad_mode = pick("mode", 3);
            st.pad_menu = pick("menu", 6);
        }
        {
            std::string ct = detail::extract_slice(st_obj, "custom_theme", '{', '}');
            st.has_custom_theme = !ct.empty();
            st.theme_key = st.ui_theme + "|" + ct;
            if (st.has_custom_theme) {
                ThemePalette base = resolve_theme("aegis");
                st.custom_theme_name = detail::extract_str(ct, "name", "");
                Color* slots[8] = {&base.bg_top, &base.bg_bot, &base.primary, &base.arcade,
                                   &base.card_bg, &base.panel_bg, &base.pill_bg, &base.border};
                const char* keys[8] = {"bg_top", "bg_bottom", "primary", "arcade", "card_bg", "panel_bg", "pill_bg", "border"};
                for (int i = 0; i < 8; ++i) parse_theme_hex(detail::extract_str(ct, keys[i], ""), *slots[i]);
                st.custom_pal = base;
            }
        }
        st.show_qr_home = detail::extract_bool(st_obj, "show_qr_home", true);
    st.paired_phones = std::clamp(int(detail::extract_int(st_obj, "paired_phones", 0)), 0, 99);
        st.show_top_clock = detail::extract_bool(st_obj, "show_top_clock", true);
        st.show_app_tags = detail::extract_bool(st_obj, "show_app_tags", true);
        st.ui_scale_pct = int(detail::extract_int(st_obj, "ui_scale_pct", 100));
        st.ui_scale_pct = next_scale_pct(st.ui_scale_pct, 0);
        st.resolution = detail::extract_str(st_obj, "resolution", "");
        st.setup_done = detail::extract_bool(st_obj, "setup_done", false);
        st.osk_mode = detail::extract_str(st_obj, "osk_mode", "auto");
        st.bg_streaming = detail::extract_str(st_obj, "bg_streaming", "");
        st.bg_arcade = detail::extract_str(st_obj, "bg_arcade", "");
        st.favorites = detail::split_strings(detail::extract_slice(st_obj, "favorites", '[', ']'));
        for (const auto& r_obj : detail::split_objects(detail::extract_slice(st_obj, "recent_games", '[', ']'))) {
            RecentItem ri;
            ri.system = detail::extract_str(r_obj, "system", "");
            ri.file = detail::extract_str(r_obj, "file", "");
            ri.title = detail::extract_str(r_obj, "title", "");
            if (!ri.system.empty() && !ri.file.empty()) st.recents.push_back(ri);
        }
    }

    st.mem_total_mb = int(detail::extract_int(json, "mem_total_mb", st.mem_total_mb));
    st.mem_free_mb = int(detail::extract_int(json, "mem_free_mb", st.mem_free_mb));
    st.uptime_s = detail::extract_int(json, "uptime_s", st.uptime_s);

    if (json.find("\"games_rev\"") != std::string::npos) {
        st.has_games_rev = true;
        st.games_rev = detail::extract_int(json, "games_rev", 0);
    }

    std::string rem_obj = detail::extract_slice(json, "remote", '{', '}');
    if (!rem_obj.empty()) {
        st.pin = detail::extract_str(rem_obj, "pin", st.pin);
        st.ip = detail::extract_str(rem_obj, "ip", st.ip);
        st.connected_count = int(detail::extract_int(rem_obj, "connected_count", st.connected_count));
        {  // 0.9.0 R3 (contract c): remote.paired_phones is a list of {ip, since}; absent = none
            const std::string pp = detail::extract_slice(rem_obj, "paired_phones", '[', ']');
            if (!pp.empty()) st.paired_phones = std::clamp(int(detail::split_objects(pp).size()), 0, 99);
        }
        st.qr_size = int(detail::extract_int(rem_obj, "qr_size", 0));
        st.qr_bits = detail::extract_str(rem_obj, "qr_bits", "");
        st.http_port = int(detail::extract_int(rem_obj, "http_port", 0));
        st.apk_url = detail::extract_str(rem_obj, "apk_url", "");
        st.apk_qr_size = int(detail::extract_int(rem_obj, "apk_qr_size", 0));
        st.apk_qr_bits = detail::extract_str(rem_obj, "apk_qr_bits", "");
        st.pair_url = detail::extract_str(rem_obj, "pair_url", "");
        st.tcp_port = int(detail::extract_int(rem_obj, "tcp_port", 0));
        st.pair_qr_size = int(detail::extract_int(rem_obj, "pair_qr_size", 0));
        st.pair_qr_bits = detail::extract_str(rem_obj, "pair_qr_bits", "");
    }
    {
        std::string acc = detail::extract_slice(json, "access", '{', '}');
        if (!acc.empty()) {
            st.access_present = true;
            int sp = int(detail::extract_int(acc, "safe_pct", 5));
            st.access_safe_pct = (sp == 0 || sp == 3 || sp == 5 || sp == 7 || sp == 10) ? sp : 5;
            st.access_contrast = detail::extract_bool(acc, "high_contrast", false);
            st.access_thick = detail::extract_bool(acc, "thick_focus", true);
        }
    }
    // "pin_enabled" may sit in "remote" or at the top level; if it is missing, the TV does not warn.
    if (detail::find_key(rem_obj, "pin_enabled") != std::string::npos) {
        st.pin_known = true;
        st.pin_enabled = detail::extract_bool(rem_obj, "pin_enabled", true);
    } else if (detail::find_key(json, "pin_enabled") != std::string::npos) {
        st.pin_known = true;
        st.pin_enabled = detail::extract_bool(json, "pin_enabled", true);
    }

    std::string app_sess = detail::extract_slice(json, "active_app", '{', '}');
    if (!app_sess.empty()) {
        st.app_active = detail::extract_bool(app_sess, "active", false);
        st.app_name = detail::extract_str(app_sess, "name", "");
        st.hdmi_720p_active = detail::extract_bool(app_sess, "hdmi_720p_active", false);
    }

    std::string arc_obj = detail::extract_slice(json, "arcade", '{', '}');
    if (!arc_obj.empty()) {
        std::string sess_obj = detail::extract_slice(arc_obj, "session", '{', '}');
        if (!sess_obj.empty()) {
            st.arcade_active = detail::extract_bool(sess_obj, "active", false);
            st.arcade_title = detail::extract_str(sess_obj, "title", "");
        }
        std::string sc_obj = detail::extract_slice(arc_obj, "scrape", '{', '}');
        if (!sc_obj.empty()) {
            st.arcade_scraping = detail::extract_bool(sc_obj, "scraping", false);
            st.scrape_done = int(detail::extract_int(sc_obj, "done", 0));
            st.scrape_total = int(detail::extract_int(sc_obj, "total", 0));
            st.scrape_downloaded = int(detail::extract_int(sc_obj, "downloaded", 0));
            st.scrape_current = detail::extract_str(sc_obj, "current", "");
        }
        std::string imp_obj = detail::extract_slice(arc_obj, "import", '{', '}');
        if (!imp_obj.empty()) {
            st.arcade_importing = detail::extract_bool(imp_obj, "importing", false);
            st.arcade_import_done = detail::extract_bool(imp_obj, "done", false);
            st.import_roms = int(detail::extract_int(imp_obj, "imported_roms", 0));
            st.import_packs = int(detail::extract_int(imp_obj, "extracted_packs", 0));
            st.import_bios = int(detail::extract_int(imp_obj, "copied_bios", 0));
            st.import_target = detail::extract_str(imp_obj, "target_root", "");
            st.import_err = detail::extract_str(imp_obj, "error", "");
        st.import_unc_names = detail::split_strings(detail::extract_slice(imp_obj, "unclassified", '[', ']'));
        st.import_unc_paths = detail::split_strings(detail::extract_slice(imp_obj, "unclassified_paths", '[', ']'));
        }
        // 0.8.7: the progress bar of an import (importui.hpp parses it; kept as text so a change redraws the TV)
        {
            const std::string ip = detail::extract_slice(arc_obj, "import_progress", '{', '}');
            st.import_progress_json = ip.empty() ? std::string() : "{\"import_progress\":" + ip + "}";
        }
        std::string le_obj = detail::extract_slice(arc_obj, "launch_error", '{', '}');
        if (!le_obj.empty()) {
            st.launch_seq = detail::extract_int(le_obj, "seq", -1);
            st.launch_code = detail::extract_str(le_obj, "code", "");
            st.launch_title = detail::extract_str(le_obj, "title", "");
            st.launch_msg = detail::extract_str(le_obj, "msg", "");
            st.launch_todo = detail::extract_str(le_obj, "todo", "");
        }
        {  // 0.9.0 R3: arcade.bios_missing_systems: ["ps1",...] (plain ASCII keys)
            const std::string arr = detail::extract_slice(arc_obj, "bios_missing_systems", '[', ']');
            size_t i = 0;
            while ((i = arr.find('"', i)) != std::string::npos) {
                size_t j = arr.find('"', i + 1);
                if (j == std::string::npos) break;
                if (j > i + 1) st.bios_missing_systems.insert(arr.substr(i + 1, j - i - 1));
                i = j + 1;
            }
        }
        // arcade.needs_gpu_systems: ["n64","psp",...] (only present without a real GPU). Keys are plain ASCII, no escapes.
        {
            std::string arr = detail::extract_slice(arc_obj, "needs_gpu_systems", '[', ']');
            size_t i = 0;
            while ((i = arr.find('"', i)) != std::string::npos) {
                size_t j = arr.find('"', i + 1);
                if (j == std::string::npos) break;
                if (j > i + 1) st.needs_gpu_systems.insert(arr.substr(i + 1, j - i - 1));
                i = j + 1;
            }
        }
        st.games_present = arc_obj.find("\"games\"") != std::string::npos;
        if (arc_obj.find("\"count\"") != std::string::npos) st.games_count = detail::extract_int(arc_obj, "count", -1);
        for (const auto& g_obj : detail::split_objects(detail::extract_slice(arc_obj, "games", '[', ']'))) {
            ArcadeGameItem g;
            g.title = detail::extract_str(g_obj, "title", "");
            g.system_key = detail::extract_str(g_obj, "systemKey", "");
            g.system_label = detail::extract_str(g_obj, "systemLabel", "");
            g.core_name = detail::extract_str(g_obj, "coreName", "");
            g.rom_path = detail::extract_str(g_obj, "romPath", "");
            g.file_name = detail::extract_str(g_obj, "fileName", "");
            g.cover_path = detail::extract_str(g_obj, "coverPath", "");
            g.backdrop_path = detail::extract_str(g_obj, "backdropPath", "");
            g.has_cover = detail::extract_bool(g_obj, "hasCover", false);
            g.missing_bios = detail::extract_slice(g_obj, "missingBios", '[', ']').find('"') != std::string::npos;
            g.players_known = detail::extract_bool(g_obj, "playersKnown", false);
            g.players = g.players_known ? int(std::clamp<long long>(detail::extract_int(g_obj, "players", 1), 1, 4)) : 1;
            std::string fkey = g.system_key + ":" + g.file_name;
            g.favorite = std::find(st.favorites.begin(), st.favorites.end(), fkey) != st.favorites.end();
            if (!g.file_name.empty()) st.games.push_back(g);
        }
        {  // a console shows "Falta BIOS" only when none of its games can start
            std::map<std::string, std::pair<int, int>> per;  // system -> {games, games missing a BIOS}
            for (const auto& g : st.games) { auto& c = per[g.system_key]; ++c.first; if (g.missing_bios) ++c.second; }
            for (const auto& kv : per) if (kv.second.first > 0 && kv.second.first == kv.second.second) st.bios_missing_systems.insert(kv.first);
        }
    }

    {
        std::string ae = detail::extract_slice(json, "app_launch_error", '{', '}');
        if (!ae.empty()) {
            st.app_err_seq = detail::extract_int(ae, "seq", -1);
            st.app_err_title = detail::extract_str(ae, "title", "");
            st.app_err_msg = detail::extract_str(ae, "msg", "");
            st.app_err_title_en = detail::extract_str(ae, "title_en", "");
            st.app_err_msg_en = detail::extract_str(ae, "msg_en", "");
            st.app_err_code = detail::extract_str(ae, "code", "");
            st.app_err_app_id = detail::extract_str(ae, "app_id", "");
            st.app_err_can_retry = detail::extract_bool(ae, "can_retry", false);
        }
    }

    std::string apps_arr = detail::extract_slice(json, "apps", '[', ']');
    for (const auto& a_obj : detail::split_objects(apps_arr)) {
        AppItem a;
        a.id = detail::extract_str(a_obj, "id", "");
        a.name = detail::extract_str(a_obj, "name", "");
        a.short_label = detail::extract_str(a_obj, "short", "");
        a.tag = detail::extract_str(a_obj, "tag", "");
        a.color_hex = detail::extract_str(a_obj, "color", "#E07A5F");  // 0.8.7: default = the accent, not alarm red
        a.kind = detail::extract_str(a_obj, "kind", "");
        a.url = detail::extract_str(a_obj, "url", "");
        a.icon_path = detail::extract_str(a_obj, "icon_path", "");
        a.custom = detail::extract_bool(a_obj, "custom", false);
        a.hidden = detail::extract_bool(a_obj, "hidden", false);
        a.widevine_720p = detail::extract_bool(a_obj, "widevine_720p", false);
        if (!a.id.empty()) st.apps.push_back(a);
    }

    std::string hw_obj = detail::extract_slice(json, "hardware", '{', '}');
    if (!hw_obj.empty()) {
        st.hw_cpu = detail::extract_str(hw_obj, "cpu", st.hw_cpu);
        st.hw_gpu = detail::extract_str(hw_obj, "gpu_driver", st.hw_gpu);
        st.hw_has_drm = detail::extract_bool(hw_obj, "has_drm", false);
        st.hw_vaapi = detail::extract_str(hw_obj, "vaapi", st.hw_vaapi);
        st.eth_connected = detail::extract_bool(hw_obj, "eth_connected", false);
        st.eth_iface = detail::extract_str(hw_obj, "eth_iface", "");
        st.eth_ip = detail::extract_str(hw_obj, "eth_ip", "");

        std::string wf = detail::extract_slice(hw_obj, "wifi", '{', '}');
        if (!wf.empty()) {
            st.wifi_available = detail::extract_bool(wf, "available", false);
            st.wifi_connected = detail::extract_bool(wf, "connected", false);
            st.wifi_iface = detail::extract_str(wf, "iface", "");
            st.wifi_ssid = detail::extract_str(wf, "ssid", "");
            st.wifi_ip = detail::extract_str(wf, "ip", "");
            for (const auto& o : detail::split_objects(detail::extract_slice(wf, "networks", '[', ']'))) {
                WiFiNetItem wn;
                wn.ssid = detail::extract_str(o, "ssid", "");
                wn.signal_pct = int(detail::extract_int(o, "signal_pct", 0));
                wn.security = detail::extract_str(o, "security", "OPEN");
                wn.connected = detail::extract_bool(o, "connected", false);
                if (!wn.ssid.empty()) st.wifi_nets.push_back(wn);
            }
        }

        std::string bt = detail::extract_slice(hw_obj, "bt", '{', '}');
        if (!bt.empty()) {
            st.bt_available = detail::extract_bool(bt, "available", false);
            st.bt_powered = detail::extract_bool(bt, "powered", false);
            std::string bop = detail::extract_slice(bt, "op", '{', '}');
            if (!bop.empty()) {
                st.bt_op_code = detail::extract_str(bop, "code", "");
                st.bt_op_name = detail::extract_str(bop, "name", "");
                st.bt_op_seq = detail::extract_int(bop, "seq", 0);
            }
            for (const auto& o : detail::split_objects(detail::extract_slice(bt, "devices", '[', ']'))) {
                BTDevItem bd;
                bd.mac = detail::extract_str(o, "mac", "");
                bd.name = detail::extract_str(o, "name", "");
                bd.paired = detail::extract_bool(o, "paired", false);
                bd.connected = detail::extract_bool(o, "connected", false);
                if (!bd.mac.empty()) st.bt_devs.push_back(bd);
            }
        }

        std::string au = detail::extract_slice(hw_obj, "audio", '{', '}');
        if (!au.empty()) {
            st.audio_backend = detail::extract_str(au, "backend", st.audio_backend);
            st.audio_active_id = detail::extract_str(au, "active_id", "");
            st.audio_active_label = detail::extract_str(au, "active_label", "");
            st.audio_vol_pct = int(detail::extract_int(au, "volume_pct", 100));
            {
                std::string top = au;
                std::string sk = detail::extract_slice(au, "sinks", '[', ']');
                size_t at = sk.empty() ? std::string::npos : top.find(sk);
                if (at != std::string::npos) top.erase(at, sk.size());
                st.audio_muted = detail::extract_bool(top, "muted", false);  // wave 7: hw_audio_mute
            }
            for (const auto& o : detail::split_objects(detail::extract_slice(au, "sinks", '[', ']'))) {
                AudioSinkItem sk;
                sk.id = detail::extract_str(o, "id", "");
                sk.label = detail::extract_str(o, "label", "");
                sk.kind = detail::extract_str(o, "kind", "other");
                sk.is_default = detail::extract_bool(o, "default", false);
                if (!sk.id.empty()) st.audio_sinks.push_back(sk);
            }
        }
    }

    std::string ins_obj = detail::extract_slice(json, "install", '{', '}');
    if (!ins_obj.empty()) {
        st.install_active = detail::extract_bool(ins_obj, "active", false);
        st.install_done = detail::extract_bool(ins_obj, "done", false);
        st.install_percent = int(detail::extract_int(ins_obj, "percent", 0));
        st.install_step = detail::extract_str(ins_obj, "step", "");
        st.install_err = detail::extract_str(ins_obj, "error", "");
        st.install_warning = detail::extract_str(ins_obj, "warning", "");
        st.install_target = detail::extract_str(ins_obj, "target", "");
        st.install_boot_dev = detail::extract_str(ins_obj, "boot_dev", "");
        for (const auto& o : detail::split_objects(detail::extract_slice(ins_obj, "disks", '[', ']'))) {
            InstallDiskItem d;
            d.device = detail::extract_str(o, "device", "");
            d.model = detail::extract_str(o, "model", "");
            d.size_label = detail::extract_str(o, "size_label", "");
            d.transport = detail::extract_str(o, "transport", "");
            d.removable = detail::extract_bool(o, "removable", false);
            std::string ex = detail::extract_slice(o, "existing", '{', '}');
            d.existing = !ex.empty();
            d.ex_version = detail::extract_str(ex, "version", "");
            if (!d.device.empty()) st.install_disks.push_back(d);
        }
    }

    st.require_pin = detail::extract_bool(st_obj, "require_pin", false);
    st.system_accents = parse_string_map(json, "system_accents");
    st.system_backdrops = parse_string_map(json, "system_backdrops");
    st.system_backdrops_rev = detail::extract_int(json, "system_backdrops_rev", 0);
    for (const auto& po : detail::split_objects(detail::extract_slice(json, "pending", '[', ']'))) {
        PendingItem it;
        it.id = detail::extract_str(po, "id", "");
        it.name = detail::extract_str(po, "bundle_name", "");
        it.source = detail::extract_str(po, "source", "");
        std::string apps_txt;
        for (const auto& ao : detail::split_objects(detail::extract_slice(po, "apps", '[', ']'))) {
            std::string an = detail::extract_str(ao, "name", "");
            if (an.empty()) continue;
            if (!apps_txt.empty()) apps_txt += ", ";
            apps_txt += an;
            if (detail::extract_str(ao, "kind", "") == "native") apps_txt += " (programa)";
        }
        std::string keys_txt;
        for (const auto& k : detail::split_strings(detail::extract_slice(po, "config_keys", '[', ']'))) {
            if (!keys_txt.empty()) keys_txt += ", ";
            keys_txt += k;
        }
        it.summary = apps_txt;
        if (!keys_txt.empty()) it.summary += std::string(it.summary.empty() ? "" : " | ") + "Cambia: " + keys_txt;
        if (!it.id.empty()) st.pending.push_back(it);
    }
    return st;
}

// Reads the "display" object of a display_* answer (see internal/hardware/display.go). ok and error come from the
// top level of the answer.
inline DisplayState parse_display(const std::string& json) {
    DisplayState ds;
    if (json.empty()) {
        ds.error = "sin respuesta";
        return ds;
    }
    ds.ok = detail::extract_bool(json, "ok", false);
    ds.error = detail::extract_str(json, "error", "");
    std::string d = detail::extract_slice(json, "display", '{', '}');
    if (d.empty()) return ds;
    ds.available = detail::extract_bool(d, "available", false);
    ds.pending = detail::extract_bool(d, "pending", false);
    ds.revert_in_sec = int(detail::extract_int(d, "revert_in_sec", 0));
    ds.layout = detail::extract_str(d, "layout", "");
    for (const auto& oo : detail::split_objects(detail::extract_slice(d, "outputs", '[', ']'))) {
        DisplayOutputItem o;
        o.name = detail::extract_str(oo, "name", "");
        o.connected = detail::extract_bool(oo, "connected", false);
        o.primary = detail::extract_bool(oo, "primary", false);
        o.active = detail::extract_bool(oo, "active", false);
        o.mode = detail::extract_str(oo, "mode", "");
        for (const auto& mo : detail::split_objects(detail::extract_slice(oo, "modes", '[', ']'))) {
            std::string sz = detail::extract_str(mo, "size", "");
            if (!sz.empty()) o.modes.push_back(sz);
            if (!sz.empty() && detail::extract_bool(mo, "preferred", false) && o.preferred.empty()) o.preferred = sz;
        }
        if (!o.name.empty()) ds.outputs.push_back(o);
    }
    return ds;
}

inline std::vector<ExplorerVolItem> parse_explorer_volumes(const std::string& json) {
    std::vector<ExplorerVolItem> out;
    for (const auto& o : detail::split_objects(detail::extract_slice(json, "explorer_volumes", '[', ']'))) {
        ExplorerVolItem v;
        v.id = detail::extract_str(o, "id", "");
        v.device = detail::extract_str(o, "device", "");
        v.mount_point = detail::extract_str(o, "mount_point", "");
        v.label = detail::extract_str(o, "label", "");
        v.fs_type = detail::extract_str(o, "fs_type", "");
        v.size_label = detail::extract_str(o, "size_label", "");
        v.free_mb = detail::extract_int(o, "free_mb", 0);
        v.removable = detail::extract_bool(o, "removable", false);
        v.read_only = detail::extract_bool(o, "read_only", false);
        v.is_primary = detail::extract_bool(o, "is_primary", false);
        if (!v.mount_point.empty()) out.push_back(v);
    }
    return out;
}

inline std::vector<ExplorerEntryItem> parse_explorer_browse(const std::string& json, std::string* cur_path = nullptr) {
    if (cur_path) *cur_path = detail::extract_str(json, "explorer_path", "");
    std::vector<ExplorerEntryItem> out;
    for (const auto& o : detail::split_objects(detail::extract_slice(json, "explorer_entries", '[', ']'))) {
        ExplorerEntryItem e;
        e.name = detail::extract_str(o, "name", "");
        e.path = detail::extract_str(o, "path", "");
        e.is_dir = detail::extract_bool(o, "is_dir", false);
        e.kind = detail::extract_str(o, "kind", "");
        e.detected_sys = detail::extract_str(o, "detected_sys", "");
        if (!e.name.empty()) out.push_back(e);
    }
    return out;
}

inline ImportSummaryItem parse_import_report(const std::string& json) {
    ImportSummaryItem r;
    std::string obj = detail::extract_slice(json, "import_report", '{', '}');
    if (obj.empty()) return r;
    r.imported_roms = int(detail::extract_int(obj, "imported_roms", 0));
    r.extracted_packs = int(detail::extract_int(obj, "extracted_packs", 0));
    r.copied_bios = int(detail::extract_int(obj, "copied_bios", 0));
    r.target_root = detail::extract_str(obj, "target_root", "");
    r.triggered_scraper = detail::extract_bool(obj, "triggered_scraper", false);
    return r;
}

}  // namespace aegis
