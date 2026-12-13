#pragma once
// 0.9.1: sound input (microphone) for the Settings > Sound rows. No SDL here: tests/test_audioin.cpp checks the logic
// with a fake daemon. Daemon commands (docs/bigupdate/audio_io_091.md): audio_sources, audio_source_set,
// audio_input_volume, audio_input_mute, audio_input_test.
//   Privacy: the TV only asks the daemon to listen (audio_input_test) when the owner presses "Probar microfono".
//   Listing, choosing, volume and mute never open the microphone.

#include "advpage.hpp"

#include <algorithm>
#include <chrono>
#include <functional>
#include <string>
#include <vector>

namespace aegis {
namespace audioin {

using advui::Env;

struct Source {
    std::string id, label;
    bool is_default = false;
};

struct Info {
    bool loaded = false;     // an answer of the daemon arrived
    bool available = false;  // at least one microphone
    std::string backend, active_id, active_label;
    int volume_pct = 100;
    bool muted = false;
    std::vector<Source> sources;
};

inline Info parse_info(const std::string& raw) {
    Info in;
    const std::string au = detail::extract_slice(raw, "audio_in", '{', '}');
    if (au.empty()) return in;
    in.loaded = true;
    in.available = detail::extract_bool(au, "available", false);
    in.backend = detail::extract_str(au, "backend", "");
    in.active_id = detail::extract_str(au, "active_id", "");
    in.active_label = detail::extract_str(au, "active_label", "");
    in.volume_pct = int(detail::extract_int(au, "volume_pct", 100));
    {  // "muted" of the whole answer, not of a source
        std::string top = au;
        const std::string sk = detail::extract_slice(au, "sources", '[', ']');
        const size_t at = sk.empty() ? std::string::npos : top.find(sk);
        if (at != std::string::npos) top.erase(at, sk.size());
        in.muted = detail::extract_bool(top, "muted", false);
    }
    for (const auto& o : detail::split_objects(detail::extract_slice(au, "sources", '[', ']'))) {
        Source s;
        s.id = detail::extract_str(o, "id", "");
        s.label = detail::extract_str(o, "label", "");
        s.is_default = detail::extract_bool(o, "default", false);
        if (!s.id.empty()) in.sources.push_back(s);
    }
    if (in.sources.empty()) in.available = false;
    return in;
}

// What the "Entrada de sonido" row shows.
inline std::string value_text(const Info& in) {
    if (!in.loaded) return "Mirando...";
    if (!in.available) return "Sin microfono";
    return in.active_label.empty() ? in.active_id : in.active_label;
}

struct Test {
    bool done = false, ok = false;
    std::string error;
    std::vector<int> levels;
    int peak = 0;
    bool heard = false;
};

inline Test parse_test(const std::string& raw) {
    Test t;
    t.done = true;
    if (raw.empty()) { t.error = "no_answer"; return t; }
    t.ok = detail::extract_bool(raw, "ok", false);
    if (!t.ok) { t.error = detail::extract_str(raw, "error", "failed"); return t; }
    const std::string o = detail::extract_slice(raw, "test", '{', '}');
    t.peak = int(detail::extract_int(o, "peak", 0));
    t.heard = detail::extract_bool(o, "heard", false);
    std::string arr = detail::extract_slice(o, "levels", '[', ']');
    size_t i = 0;
    while (i < arr.size()) {
        while (i < arr.size() && (arr[i] < '0' || arr[i] > '9')) ++i;
        int v = 0;
        bool any = false;
        while (i < arr.size() && arr[i] >= '0' && arr[i] <= '9') { v = v * 10 + (arr[i] - '0'); ++i; any = true; }
        if (any) t.levels.push_back(std::min(100, v));
    }
    return t;
}

// The 30 levels as one line of plain characters (a small wave) that every font can draw.
inline std::string wave_text(const std::vector<int>& levels) {
    static const char kRamp[] = " .:-=+*#%@";  // 10 steps
    std::string s;
    for (int v : levels) s.push_back(kRamp[std::clamp(v, 0, 99) * 10 / 100]);
    return s;
}

// A bar "[#####.....]" 20 wide for a level 0..100.
inline std::string bar_text(int pct) {
    const int n = std::clamp(pct, 0, 100) * 20 / 100;
    return "[" + std::string(size_t(n), '#') + std::string(size_t(20 - n), '.') + "]";
}

inline std::string verdict_text(int peak) {
    if (peak >= 10) return "Se oye bien";
    if (peak >= 3) return "Se oye muy bajo";
    return "No se oye nada";
}

inline std::string error_text(const std::string& code) {
    if (code == "no_source") return "Sin microfono";
    if (code == "unknown_source") return "Ese microfono ya no esta";
    if (code == "bad_percent") return "Ese volumen no se acepta";
    return advui::error_text(code);
}

// The state of the microphone rows and the calls they make. One object for the whole life of the TV.
class Ctl {
public:
    Info info;
    Test test;
    bool testing = false;
    std::function<void()> on_change;  // the screen must be drawn again

    // Asks the daemon for the list when it is older than 5 s. Only listing: the microphone is not opened.
    void refresh_if_stale(Env& e, long long now_ms = steady_ms()) {
        if (asking_ || (info.loaded && now_ms - last_ms_ < 5000)) return;
        refresh(e, now_ms);
    }

    void refresh(Env& e, long long now_ms = steady_ms()) {
        last_ms_ = now_ms;
        call(e, R"({"cmd":"audio_sources"})", nullptr);
    }

    // Labels of the drop-down list and the one in use.
    std::vector<std::string> labels(int* cur) const {
        std::vector<std::string> l;
        *cur = 0;
        for (size_t i = 0; i < info.sources.size(); ++i) {
            l.push_back(info.sources[i].label.empty() ? info.sources[i].id : info.sources[i].label);
            if (info.sources[i].id == info.active_id) *cur = int(i);
        }
        return l;
    }

    void choose(Env& e, int idx) {
        if (idx < 0 || idx >= int(info.sources.size())) return;
        call(e, "{\"cmd\":\"audio_source_set\",\"id\":\"" + advui::esc(info.sources[size_t(idx)].id) + "\"}", [this, &e](bool ok) {
            if (ok) say(e, "Entrada: " + value_text(info));
        });
    }

    void set_volume(Env& e, int pct) {
        pct = std::clamp(pct, 0, 100);
        call(e, "{\"cmd\":\"audio_input_volume\",\"percent\":" + std::to_string(pct) + "}", [this, &e](bool ok) {
            if (ok) say(e, "Volumen de entrada: " + std::to_string(info.volume_pct) + "%");
        });
    }

    // Left / right: 10 points.
    void step_volume(Env& e, int dir) { set_volume(e, info.volume_pct + (dir < 0 ? -10 : 10)); }

    void toggle_mute(Env& e) {
        call(e, std::string("{\"cmd\":\"audio_input_mute\",\"mute\":") + (info.muted ? "false" : "true") + "}", [this, &e](bool ok) {
            if (ok) say(e, info.muted ? "Microfono silenciado" : "Microfono activado");
        });
    }

    // The ONLY place that asks the daemon to listen. 3 s, nothing is saved.
    bool start_test(Env& e) {
        if (testing) return false;
        if (info.loaded && !info.available) {
            test = Test{};
            test.done = true;
            test.error = "no_source";
            return false;
        }
        testing = true;
        test = Test{};
        if (!e.post) {
            finish_test(e.rpc ? e.rpc(R"({"cmd":"audio_input_test"})") : "");
            return true;
        }
        if (!e.post(R"({"cmd":"audio_input_test"})", [this](const std::string& raw) { finish_test(raw); })) testing = false;
        return testing;
    }

private:
    static long long steady_ms() {
        return std::chrono::duration_cast<std::chrono::milliseconds>(std::chrono::steady_clock::now().time_since_epoch()).count();
    }

    void say(Env& e, const std::string& m) {
        if (e.toast) e.toast(m);
    }

    void finish_test(const std::string& raw) {
        testing = false;
        test = parse_test(raw);
        const Info got = parse_info(raw);
        if (got.loaded) info = got;
        if (on_change) on_change();
    }

    // Sends a command whose answer carries "audio_in". after(ok) runs when it arrives.
    void call(Env& e, const std::string& cmd, std::function<void(bool)> after) {
        auto done = [this, &e, after](const std::string& raw) {
            asking_ = false;
            const Info got = parse_info(raw);
            const bool ok = advui::reply_ok(raw);
            if (got.loaded) info = got;  // no answer: keep what we know
            if (!ok && !raw.empty()) say(e, error_text(advui::reply_error(raw)));
            if (after) after(ok);
            if (on_change) on_change();
        };
        asking_ = true;
        if (!e.post) {
            done(e.rpc ? e.rpc(cmd) : "");
            return;
        }
        if (!e.post(cmd, done)) asking_ = false;
    }

    bool asking_ = false;
    long long last_ms_ = 0;
};

// "Probar microfono": listens 3 s when the page opens (the owner pressed the row) and again when asked.
class MicTestPage : public advui::Page {
public:
    void start(Env& e, Ctl* c) {
        ctl_ = c;
        foc = 0;
        c->start_test(e);
    }

    std::string title() const override { return "Probar microfono"; }
    std::string subtitle() const override { return ctl_ && ctl_->testing ? "Habla ahora... 3 s" : ""; }
    std::string note() const override { return "El microfono solo se enciende cuando pulsas Probar o una app lo pide."; }
    std::vector<advui::Item> items() const override {
        return {{"Probar de nuevo", "", ctl_ && ctl_->testing}, {"Volver", "", false}};
    }
    std::vector<advui::Line> body() const override {
        std::vector<advui::Line> v;
        if (!ctl_) return v;
        if (ctl_->testing) { v.push_back({"Escuchando...", 1}); return v; }
        const Test& t = ctl_->test;
        if (!t.done) return v;
        if (!t.ok) { v.push_back({error_text(t.error), 2}); return v; }
        v.push_back({"Nivel " + bar_text(t.peak), t.heard ? 3 : 1});
        v.push_back({wave_text(t.levels), 0});
        v.push_back({verdict_text(t.peak), t.peak >= 10 ? 3 : (t.peak >= 3 ? 1 : 2)});
        return v;
    }
    bool on_accept(Env& e) override {
        if (foc == 0) { if (ctl_) ctl_->start_test(e); return false; }
        return true;
    }

private:
    Ctl* ctl_ = nullptr;
};

}  // namespace audioin
}  // namespace aegis
