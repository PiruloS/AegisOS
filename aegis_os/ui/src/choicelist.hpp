#pragma once
// 0.8.5: one drop-down list for every setting with 3 or more values.
// Up/Down choose, Enter (Aceptar) applies, Esc/Back cancels, the current value is marked. No SDL here:
// the drawing is draw_choice() in advscreens.hpp and tests/test_choice.cpp checks the logic.
// Settings with 2 values (SI/NO) keep switching with one press and never open this list.

#include <algorithm>
#include <functional>
#include <string>
#include <vector>

namespace aegis {

struct ChoiceList {
    bool open = false;
    std::string title;
    std::vector<std::string> labels;
    int cur = 0;  // the value in use now (marked)
    int idx = 0;  // the row that has the focus
    std::function<void(int)> apply;

    // An empty list never opens.
    void show(const std::string& t, std::vector<std::string> l, int current, std::function<void(int)> on_pick) {
        if (l.empty()) return;
        title = t;
        labels = std::move(l);
        cur = std::clamp(current, 0, int(labels.size()) - 1);
        idx = cur;
        apply = std::move(on_pick);
        open = true;
    }

    void close() { open = false; apply = nullptr; }

    // While the list is open it takes every direction. Returns true when it used the key.
    bool nav(const std::string& dir) {
        if (!open) return false;
        const int n = int(labels.size());
        if (dir == "up") idx = (idx + n - 1) % n;
        else if (dir == "down") idx = (idx + 1) % n;
        else if (dir == "back") close();
        return true;
    }

    // Enter: apply the focused row and close. Picking the value already in use only closes.
    void accept() {
        if (!open) return;
        const int pick = idx;
        std::function<void(int)> f = std::move(apply);
        const bool changed = (pick != cur);
        close();
        if (changed && f) f(pick);
    }
};

// The row a mouse click on row i should accept.
inline void choice_click(ChoiceList& c, int i) {
    if (!c.open || i < 0 || i >= int(c.labels.size())) return;
    c.idx = i;
    c.accept();
}

}  // namespace aegis
