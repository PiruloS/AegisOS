#pragma once
// A fake daemon for the wave 7 tests: records every request and answers when the test says so.
#include "../src/advpage.hpp"

#include <cassert>
#include <functional>
#include <string>
#include <vector>

struct Fake {
    std::vector<std::string> sent;
    std::function<void(const std::string&)> pending;
    std::string toast;
    aegis::backupui::Env env;
    Fake() {
        env.post = [this](const std::string& cmd, std::function<void(const std::string&)> cb) {
            if (pending) return false;
            sent.push_back(cmd);
            pending = cb;
            return true;
        };
        env.toast = [this](const std::string& m) { toast = m; };
        env.busy_toast = [](const std::string&) {};
        env.clear_toast = [this]() { toast.clear(); };
    }
    void answer(const std::string& raw) {
        auto cb = pending;
        pending = nullptr;
        assert(cb);
        cb(raw);
    }
    const std::string& last() const { return sent.back(); }
    bool sent_has(const std::string& part) const {
        for (const auto& s : sent)
            if (s.find(part) != std::string::npos) return true;
        return false;
    }
};

inline bool has_line(const std::vector<aegis::advui::Line>& v, const std::string& part) {
    for (const auto& l : v)
        if (l.text.find(part) != std::string::npos) return true;
    return false;
}

inline bool has_item(const std::vector<aegis::advui::Item>& v, const std::string& label) {
    for (const auto& i : v)
        if (i.label == label) return true;
    return false;
}
