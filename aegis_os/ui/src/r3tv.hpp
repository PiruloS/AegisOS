#pragma once
// 0.9.0 R3 TV-3: pure logic for the last TV pieces. No SDL here: tests/test_r3_tv3.cpp.
//  - top bar with the Energia button (power, settings, apps from the right edge)
//  - ROM explorer buttons in 2 rows
//  - Home: the "Continuar jugando" strip between the hero and the app dock (row 2 of 3)
//  - "Falta BIOS" badge, consoles for a disc that could not be classified
//  - web app notices (app_closed, widevine_missing, hdmi_720p_failed) and the Jellyfin / Plex address
// Daemon names used here are written in docs/handover/r3_tv3.md (section "Contrato").

#include <algorithm>
#include <string>
#include <utility>
#include <vector>

#include "homehub.hpp"
#include "importui.hpp"
#include "status.hpp"

namespace aegis {
namespace r3 {

struct Box {
    int x = 0, y = 0, w = 0, h = 0;
};

inline bool inside(const Box& b, int x0, int y0, int x1, int y1) { return b.w > 0 && b.h > 0 && b.x >= x0 && b.y >= y0 && b.x + b.w <= x1 && b.y + b.h <= y1; }
inline bool overlap(const Box& a, const Box& b) { return a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h; }

// ---- top bar: Energia (right edge), Ajustes, Apps. Same square size as the old two buttons.
struct TopBtns {
    Box power, gear, apps;
};
inline TopBtns top_buttons(int width, int margin, int top_y, int pill_h, int gap) {
    TopBtns t;
    t.power = {width - margin - pill_h, top_y, pill_h, pill_h};
    t.gear = {t.power.x - gap - pill_h, top_y, pill_h, pill_h};
    t.apps = {t.gear.x - gap - pill_h, top_y, pill_h, pill_h};
    return t;
}
// Highest top_focus: 0 Streaming, 1 Arcade, 2 Apps, 3 Ajustes, 4 Energia.
constexpr int kTopFocusMax = 4;

// ---- ROM explorer: 5 buttons in 2 rows, equal cells so a long Spanish/English label never pushes another one out.
struct ExplorerBtns {
    Box dest, imp, bios, scrape, assign;  // assign: only when a disc needs a console (w = 0 otherwise)
    int used_h = 0;
};
inline ExplorerBtns explorer_buttons(int x, int y, int inner_w, int btn_h, int gap, bool with_assign) {
    ExplorerBtns e;
    const int w1 = (inner_w - gap) / 2;            // row 1: Destino | Importar ROMs
    e.dest = {x, y, w1, btn_h};
    e.imp = {x + w1 + gap, y, inner_w - w1 - gap, btn_h};
    const int n = with_assign ? 3 : 2;             // row 2: BIOS | Caratulas | (Elegir consola)
    const int w2 = (inner_w - gap * (n - 1)) / n;
    const int y2 = y + btn_h + gap;
    e.bios = {x, y2, w2, btn_h};
    e.scrape = {x + w2 + gap, y2, w2, btn_h};
    if (with_assign) e.assign = {x + 2 * (w2 + gap), y2, inner_w - 2 * (w2 + gap), btn_h};
    e.used_h = 2 * btn_h + gap;
    return e;
}

// Focus ids as main.cpp uses them: 2 Destino, 3 Importar ROMs, 5 Importar BIOS, 4 Solo caratulas, 6 Elegir consola.
// Row 1: 2 | 3.  Row 2: 5 | 4 | 6.  Returns the new focus; 1 means "go down to the file list". Others keep the focus.
inline int explorer_move(int focus, const std::string& dir, bool with_assign) {
    const int row1[2] = {2, 3};
    const int row2[3] = {5, 4, 6};
    const int n2 = with_assign ? 3 : 2;
    int r = 0, c = 0;
    if (focus == 2 || focus == 3) { r = 1; c = focus == 3 ? 1 : 0; }
    else if (focus == 5 || focus == 4 || focus == 6) { r = 2; c = focus == 5 ? 0 : focus == 4 ? 1 : 2; }
    else return focus;
    if (dir == "left") c = std::max(0, c - 1);
    else if (dir == "right") c = std::min((r == 1 ? 2 : n2) - 1, c + 1);
    else if (dir == "down") { if (r == 2) return 1; r = 2; c = std::min(c, n2 - 1); }
    else if (dir == "up") { if (r == 2) { r = 1; c = std::min(c, 1); } }
    return r == 1 ? row1[c] : row2[c];
}
// ---- Home row 2: "Continuar jugando" strip. Tiles are the recent games (newest first), as many as fit.
struct Strip {
    Box area;                 // the whole strip (title line + tiles); w = 0 when there is no room
    int title_h = 0;
    std::vector<Box> tiles;
};
// y0: first free pixel under the hero buttons. y1: top of the dock. min_tile_h: smaller means "do not show".
inline Strip continue_strip(int x, int y0, int y1, int width_avail, int gap, int title_h, int tile_w, int min_tile_h, int max_tile_h, int max_tiles) {
    Strip s;
    const int free_h = y1 - y0 - gap;
    const int th = std::min(max_tile_h, free_h - title_h);
    if (th < min_tile_h || width_avail < tile_w || max_tiles <= 0) return s;
    const int n = std::min(max_tiles, (width_avail + gap) / (tile_w + gap));
    if (n <= 0) return s;
    s.title_h = title_h;
    s.area = {x, y0 + gap, n * tile_w + (n - 1) * gap, title_h + th};
    for (int i = 0; i < n; ++i) s.tiles.push_back({x + i * (tile_w + gap), y0 + gap + title_h, tile_w, th});
    return s;
}

// Games shown in the strip: recent games that still exist (hub::recent_games), cut to n.
inline std::vector<ArcadeGameItem> strip_games(const std::vector<RecentItem>& recents, const std::vector<ArcadeGameItem>& games, size_t n) {
    auto v = hub::recent_games(recents, games);
    if (v.size() > n) v.resize(n);
    return v;
}

// ---- "Falta BIOS": systems the daemon lists in arcade.bios_missing_systems.
inline bool bios_missing(const DaemonStatus& st, const std::string& system_key) { return st.bios_missing_systems.count(system_key) > 0; }

// ---- Disc that could not be classified. The consoles offered, in the order of the list on screen.
struct DiscSystem {
    const char* key;
    const char* label;
};
inline const std::vector<DiscSystem>& disc_systems() {
    static const std::vector<DiscSystem> v = {
        {"ps1", "PlayStation"}, {"segacd", "Sega CD"}, {"saturn", "Sega Saturn"},
        {"dreamcast", "Dreamcast"}, {"pce", "PC Engine CD"}, {"psp", "PSP"},
    };
    return v;
}

// ---- Web app notices. code: app_closed | widevine_missing | hdmi_720p_failed.
// The daemon sends title/msg (es and en); the TV only decides how long it stays and if "Reintentar" shows.
inline bool notice_has_retry(const DaemonStatus& st) { return st.app_err_can_retry && !st.app_err_app_id.empty(); }
inline int notice_seconds(const DaemonStatus& st) {
    if (st.app_err_code == "widevine_missing") return 14;  // the app keeps starting: it is a warning, give time to read
    if (st.app_err_code == "hdmi_720p_failed") return 10;
    return notice_has_retry(st) ? 15 : 12;
}

// ---- Jellyfin / Plex: the owner types "192.168.1.5" or "192.168.1.5:8096"; the daemon adds the port and scheme.
// Spaces are dropped and trailing slashes cut. Returns "" when empty or longer than a host name can be.
// Discs to classify as (name, full path): arcade.import.unclassified_paths first (contract e), else import_progress.
inline std::vector<std::pair<std::string, std::string>> unclassified_of(const DaemonStatus& st) {
    std::vector<std::pair<std::string, std::string>> v;
    for (size_t i = 0; i < st.import_unc_paths.size(); ++i)
        v.push_back({i < st.import_unc_names.size() ? st.import_unc_names[i] : st.import_unc_paths[i], st.import_unc_paths[i]});
    if (v.empty()) v = parse_import_progress(st.import_progress_json).unclassified;
    return v;
}

inline std::string clean_server_address(const std::string& in) {
    std::string s;
    for (char c : in) if (c != ' ' && c != '\t' && c != '\r' && c != '\n') s.push_back(c);
    while (!s.empty() && s.back() == '/') s.pop_back();
    if (s.size() > 253) return "";
    return s;
}
inline bool media_kind_ok(const std::string& k) { return k == "jellyfin" || k == "plex"; }

}  // namespace r3
}  // namespace aegis
