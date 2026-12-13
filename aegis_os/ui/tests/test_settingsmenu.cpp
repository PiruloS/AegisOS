// 0.9.0 TV-1: the Settings menu as data (settingsmenu.hpp). g++ -std=c++17 -Iui/src ui/tests/test_settingsmenu.cpp
#include <cassert>
#include <cstdio>
#include <set>
#include <string>

#include "i18n.hpp"
#include "settingsmenu.hpp"
#include "status.hpp"

using namespace aegis::smenu;

int main() {
    // A#19: 6 categories, 1..12 rows each, ids unique, no old row listed twice
    assert(kCats == 6);
    std::set<std::string> ids;
    std::set<int> legacy;
    int total = 0;
    for (int c = 0; c < kCats; ++c) {
        assert(row_count(c) >= 1 && row_count(c) <= kMaxRows);
        for (int i = 0; i < row_count(c); ++i) {
            const Row* r = row_at(c, i);
            assert(r && ids.insert(r->id).second);
            assert(legacy.insert(r->cat * 100 + r->row).second);
            assert(r->label[0] && r->help[0]);
            ++total;
        }
    }
    assert(total == 51);  // 0.9.1: +4 microphone rows. 0.9.0 R2: "Margen de seguridad" is gone (one setting, "Ajustar a la pantalla")
    // A#5/A#6: language once, resolution once (the old "Resolucion Pantalla" row 1/2 and the language row 0/8 are gone)
    assert(!legacy.count(102) && !legacy.count(8) && legacy.count(106) && legacy.count(603));
    // A#4: reboot and power off are not rows (one "power" entry); row ids, not numbers
    assert(!legacy.count(406) && is_id(4, 0, "power") && legacy.count(405));
    // sliders and switches react to Left/Right in the old handlers
    for (int c = 0; c < kCats; ++c) {
        for (int i = 0; i < row_count(c); ++i) {
            const Row* r = row_at(c, i);
            if (r->kind == Kind::SLIDER) assert(aegis::settings_row_is_horizontal(r->cat, r->row));
        }
    }

    // install row: hidden when running from the disk, never selected, not counted
    int inst = -1;
    for (int i = 0; i < row_count(4); ++i) if (is_id(4, i, "install")) inst = i;
    assert(inst >= 0 && skipped(4, inst, true) && !skipped(4, inst, false) && !skipped(3, 0, true));
    assert(step_row(4, inst - 1, 1, true) == inst + 1 && step_row(4, inst - 1, 1, false) == inst);
    assert(step_row(4, 0, -1, false) == row_count(4) - 1);
    assert(counter(4, 0, false) == "1/8" && counter(4, 0, true) == "1/7" && counter(4, row_count(4) - 1, true) == "7/7");
    assert(first_visible(4, true) == 0);

    // A#16: slider fill
    assert(slider_pct("scale", 80) == 0 && slider_pct("scale", 130) == 100 && slider_pct("scale", 105) == 50);
    assert(slider_pct("cursor_speed", 3) == 50 && slider_pct("tv_margin", 99) == 100 && slider_pct("safe_margin", -4) == 0);
    assert(slider_pct("volume", 70) == 70);

    // A#18: layout from measured widths, at four screen sizes (row width = most of the modal)
    const int widths[] = {1024 * 6 / 10, 1366 * 6 / 10, 1920 * 6 / 10, 3840 * 6 / 10};
    for (int w : widths) {
        const int k = w / 640 + 1;  // rough scale: pad, gap and text grow with the screen
        for (int ctl : {0, 46 * k, 84 * k}) {
            for (int lab : {60 * k, 300 * k, 900 * k}) {
                for (int val : {0, 40 * k, 200 * k, 900 * k}) {
                    RowLayout L = row_layout(w, 14 * k, 12 * k, ctl, lab, val);
                    const int right = w - 14 * k;
                    assert(L.label_max >= 0 && L.val_max >= 0);
                    if (ctl > 0) assert(L.val_x + L.val_max <= L.ctl_x);
                    assert(L.val_x + L.val_max <= right);
                    if (val > 0 && L.val_max > 0) assert(14 * k + L.label_max + 12 * k <= L.val_x + 1);  // label and value never overlap
                    assert(L.ctl_x + ctl <= right);
                    if (lab + val + 12 * k <= w - 28 * k - ctl - (ctl ? 12 * k : 0)) assert(L.label_max >= lab && L.val_max == val);  // all fits: nothing cut
                }
            }
        }
    }

    // English texts exist for every row, help line and category (i18n.hpp block "0.9.0 TV-1")
    for (int c = 0; c < kCats; ++c) {
        assert(aegis::i18n::translate_en(cat_name(c).es) == cat_name(c).en);
        for (int i = 0; i < row_count(c); ++i) {
            const Row* r = row_at(c, i);
            assert(std::string(r->label) == r->label_en || aegis::i18n::translate_en(r->label) == r->label_en);
            assert(aegis::i18n::translate_en(r->help) == r->help_en);
        }
    }
    for (const auto& p : power_choices()) assert(aegis::i18n::translate_en(p.label) == p.label_en);
    assert(power_choices().size() == 4 && std::string(power_choices().back().id) == "cancel");

    std::puts("test_settingsmenu ok");
    return 0;
}
