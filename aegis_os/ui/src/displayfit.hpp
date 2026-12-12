#pragma once
// 0.8.5: the TV window must match the mode the panel really shows (xrandr), never the virtual screen size.
// In 0.8.4 the window took "current WxH" of the X screen. If that screen is bigger than the panel mode (virtual size,
// panning, a mode left from another monitor) only a corner of the TV was visible. This header parses `xrandr --query`
// and says which output to use and, when needed, the command that shrinks the screen to the panel.

#include <algorithm>
#include <cstdio>
#include <sstream>
#include <string>
#include <vector>

namespace aegis {
namespace dfit {

struct XrOutput {
    std::string name;
    bool connected = false;
    bool primary = false;
    bool active = false;  // has WxH+X+Y on its line
    int x = 0, y = 0, w = 0, h = 0;
    std::string preferred;  // mode marked with '+'
    std::string current;    // mode marked with '*'
    std::vector<std::string> modes;
};

struct XrInfo {
    int screen_w = 0, screen_h = 0;  // "current W x H" of the X screen
    std::vector<XrOutput> outs;
};

// "1366x768+0+0" -> true
inline bool parse_geom(const std::string& tok, int* w, int* h, int* x, int* y) {
    int a = 0, b = 0, c = 0, d = 0, n = 0;
    if (std::sscanf(tok.c_str(), "%dx%d+%d+%d%n", &a, &b, &c, &d, &n) == 4 && n == int(tok.size()) && a > 0 && b > 0) {
        *w = a; *h = b; *x = c; *y = d;
        return true;
    }
    return false;
}

inline bool parse_wxh(const std::string& tok, int* w, int* h) {
    int a = 0, b = 0, n = 0;
    if (std::sscanf(tok.c_str(), "%dx%d%n", &a, &b, &n) == 2 && n == int(tok.size()) && a > 0 && b > 0) {
        *w = a; *h = b;
        return true;
    }
    return false;
}

inline XrInfo parse_xrandr(const std::string& text) {
    XrInfo info;
    std::istringstream in(text);
    std::string line;
    while (std::getline(in, line)) {
        if (!line.empty() && line.back() == '\r') line.pop_back();
        if (line.empty()) continue;
        if (line[0] == 'S' && line.compare(1, 5, "creen") == 0) {
            const size_t p = line.find("current ");
            if (p != std::string::npos) std::sscanf(line.c_str() + p, "current %d x %d", &info.screen_w, &info.screen_h);
            continue;
        }
        if (line[0] != ' ' && line[0] != '\t') {
            std::istringstream ls(line);
            std::string tok;
            XrOutput o;
            ls >> o.name >> tok;
            if (o.name.empty()) continue;
            o.connected = (tok == "connected");
            std::string t;
            while (ls >> t) {
                if (t == "primary") { o.primary = true; continue; }
                if (t[0] == '(') break;
                if (parse_geom(t, &o.w, &o.h, &o.x, &o.y)) { o.active = true; break; }
            }
            info.outs.push_back(o);
            continue;
        }
        if (info.outs.empty()) continue;
        std::istringstream ls(line);
        std::string mode, tok;
        ls >> mode;
        int w = 0, h = 0;
        if (!parse_wxh(mode, &w, &h)) continue;
        XrOutput& o = info.outs.back();
        o.modes.push_back(mode);
        while (ls >> tok) {
            if (tok.find('*') != std::string::npos) o.current = mode;
            if (tok.find('+') != std::string::npos) o.preferred = mode;
        }
    }
    return info;
}

struct Fit {
    bool ok = false;      // an output with a real mode was found
    std::string output;
    int x = 0, y = 0, w = 0, h = 0;  // where the window goes
    bool need_fix = false;           // the X screen is not the panel mode
    std::string fix_args;            // arguments for xrandr that fix it ("" = nothing to run)
};

// Pick the screen the TV draws on: the primary connected output with a mode, else the first one.
inline Fit choose_fit(const XrInfo& info) {
    Fit f;
    const XrOutput* best = nullptr;
    int active_count = 0;
    for (const auto& o : info.outs) {
        if (!o.connected || !o.active) continue;
        ++active_count;
        if (!best || (o.primary && !best->primary)) best = &o;
    }
    if (!best) {
        // Connected but dark (no CRTC): ask for its preferred mode.
        for (const auto& o : info.outs) {
            if (o.connected) {
                f.output = o.name;
                f.need_fix = true;
                f.fix_args = "--output " + o.name + ' ' + "--auto";
                return f;
            }
        }
        return f;
    }
    f.ok = true;
    f.output = best->name;
    f.x = best->x; f.y = best->y; f.w = best->w; f.h = best->h;
    if (info.screen_w > 0 && info.screen_h > 0 && (info.screen_w != best->x + best->w || info.screen_h != best->y + best->h)) {
        f.need_fix = true;
        // Only one screen lit: shrink the X screen to it and switch panning off. Several screens: leave them alone.
        if (active_count == 1) {
            const std::string wh = std::to_string(best->w) + "x" + std::to_string(best->h);
            f.fix_args = "--fb " + wh + ' ' + "--output " + best->name + ' ' + "--mode " + wh + ' ' + "--pos 0x0 --panning 0x0";
            f.x = 0; f.y = 0;
        }
    }
    return f;
}

// Same size on screen as the mode? (used after the window exists)
inline bool window_fits(int win_w, int win_h, const Fit& f) { return f.ok && win_w == f.w && win_h == f.h; }

// One line for the USB diagnostic (/tmp/aegis_ui.log).
inline std::string describe(const XrInfo& info, const Fit& f, int win_w, int win_h, int out_w, int out_h, int lw, int lh, double scale) {
    auto sp = [](std::string& s, const std::string& k) { s += ' '; s += k; };
    std::string s = "aegis-ui display: xscreen=" + std::to_string(info.screen_w) + "x" + std::to_string(info.screen_h);
    for (const auto& o : info.outs) {
        if (!o.connected) continue;
        sp(s, "out=" + o.name + (o.primary ? "(primary)" : ""));
        sp(s, "active=" + (o.active ? std::to_string(o.w) + "x" + std::to_string(o.h) + "+" + std::to_string(o.x) + "+" + std::to_string(o.y) : std::string("no")));
        sp(s, "cur=" + o.current);
        sp(s, "pref=" + o.preferred);
    }
    sp(s, "fit=" + std::to_string(f.w) + "x" + std::to_string(f.h));
    sp(s, "fix=" + (f.need_fix ? (f.fix_args.empty() ? std::string("skipped") : f.fix_args) : std::string("no")));
    sp(s, "window=" + std::to_string(win_w) + "x" + std::to_string(win_h));
    sp(s, "renderer=" + std::to_string(out_w) + "x" + std::to_string(out_h));
    sp(s, "logical=" + std::to_string(lw) + "x" + std::to_string(lh));
    sp(s, "scale=" + std::to_string(scale));
    return s;
}

}  // namespace dfit
}  // namespace aegis