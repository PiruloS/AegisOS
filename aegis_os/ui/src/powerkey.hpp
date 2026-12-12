#pragma once
// 0.8.1: the power key question and the fixed "Apagando..." screen.
//   PowerKeyCtl  asks aegisd power_key every ~500 ms. When aegisd says asking for a new seq, the TV shows
//                "Apagar el equipo?" and sends power_key_ack at once. Yes = power_action poweroff, No =
//                power_key_cancel (contract: docs/handover/fix_apagado_081.md; 0.8.2: no answer = aegisd powers off). An old aegisd answers an error:
//                the TV then stops asking.
//   ShutScreen   once the TV asks to turn off or restart, a fixed screen says so. It does not need the cursor.
//                If the PC is still on after 90 s, the screen goes away and says it did not work.

#include "advpage.hpp"

namespace aegis {
namespace advui {

class PowerKeyCtl {
public:
    bool showing = false;    // the question is on screen
    int seconds_left = 0;
    bool supported = true;   // false after an error answer (old aegisd): no more asking
    long long seen_seq = 0;  // the last seq the TV showed
    int devices = 0;         // power buttons aegisd reads (0.8.2: then the TV ignores SDLK_POWER, see reads_button)

    // 0.8.2: aegisd reads the button itself. The same press also reaches the TV as SDLK_POWER through X: the TV must
    // not handle it again (in 0.8.1 that second copy closed the question as "No" at once).
    bool reads_button() const { return supported && devices > 0; }

    // Called every frame.
    void watch(long long now_ms, Env& e) {
        if (!supported || polling || now_ms < poll_at) return;
        poll_at = now_ms + 500;
        send(e, R"({"cmd":"power_key"})");
    }

    // The user said yes: the TV powers off (same command as the settings row). Returns the command to send.
    std::string yes() {
        showing = false;
        return R"({"cmd":"power_action","action":"poweroff"})";
    }

    void no(Env& e) {
        showing = false;
        send(e, R"({"cmd":"power_key_cancel"})");
    }

    // Exposed for the tests: read one answer.
    void take(const std::string& raw, Env& e) {
        if (raw.empty()) return;  // no answer: keep what we know
        if (!reply_ok(raw)) {
            const std::string err = reply_error(raw);
            if (err.find("unknown") != std::string::npos || err.find("invalid") != std::string::npos) supported = false;
            return;
        }
        const std::string p = detail::extract_slice(raw, "power_key", '{', '}');
        if (p.empty()) return;
        const long long seq = detail::extract_int(p, "seq", 0);
        const bool asking = detail::extract_bool(p, "asking", false);
        seconds_left = int(detail::extract_int(p, "seconds_left", 0));
        devices = int(detail::extract_int(p, "devices", 0));
        if (asking && seq != seen_seq) {
            seen_seq = seq;
            showing = true;
            send(e, R"({"cmd":"power_key_ack"})");
        } else if (!asking) {
            showing = false;  // timed out, cancelled, or the daemon turned off on its own
        }
    }

private:
    bool polling = false;
    long long poll_at = 0;

    void send(Env& e, const std::string& cmd) {
        auto on = [this, &e](const std::string& raw) {
            polling = false;
            take(raw, e);
        };
        if (!e.post) { polling = true; on(e.rpc ? e.rpc(cmd) : ""); return; }
        polling = true;
        if (!e.post(cmd, on)) polling = false;
    }
};

class ShutScreen {
public:
    enum class What { NONE, POWEROFF, REBOOT };
    What what = What::NONE;
    long long since_ms = 0;

    void start(What w, long long now_ms) {
        what = w;
        since_ms = now_ms;
    }
    bool on() const { return what != What::NONE; }
    std::string title() const { return what == What::REBOOT ? "Reiniciando..." : "Apagando..."; }
    std::string note() const { return "Espera unos segundos. No hace falta tocar nada."; }

    // Called every frame. Returns true when it gave up (the PC is still on after 90 s).
    bool expired(long long now_ms) {
        if (!on() || now_ms - since_ms < kGiveUpMs) return false;
        what = What::NONE;
        return true;
    }

    static constexpr long long kGiveUpMs = 90000;
};

}  // namespace advui
}  // namespace aegis
