// 0.8.6: the resolution list with two screens, from fake `xrandr --query` texts of 2 outputs (the 4 layouts).
// g++ -std=c++17 -Iui/src ui/tests/test_reslist.cpp
// The TV gets display_info from aegisd (Go ParseXrandr + DetectLayout, tested in internal/hardware/reslist086_test.go
// with the same texts); here the fake text is turned into the same DisplayState with the same layout rule.
#include <cassert>
#include <cstdio>

#include "displayfit.hpp"
#include "reslist.hpp"

using aegis::DisplayState;
using aegis::ResPlan;

static const char* kHead = "Screen 0: minimum 320 x 200, current 3286 x 1080, maximum 16384 x 16384\n";

// eDP-1 (panel 1366x768, primary) and HDMI-1 (TV 1920x1080). Both offer 1280x720 and 1024x768.
static std::string fake(const char* edp_geom, const char* hdmi_geom) {
    std::string s = kHead;
    s += std::string("eDP-1 connected primary ") + edp_geom + " (normal left inverted right x axis y axis) 344mm x 193mm\n";
    s += std::string("   1366x768      60.00") + (*edp_geom ? "*" : " ") + "+\n   1280x720      60.00\n   1024x768      60.00\n";
    s += std::string("HDMI-1 connected ") + hdmi_geom + " (normal left inverted right x axis y axis) 600mm x 340mm\n";
    s += std::string("   1920x1080     60.00") + (*hdmi_geom ? "*" : " ") + "+\n   1280x720      60.00\n   1024x768      60.00\n   800x600       60.32\n";
    return s;
}

// Same rule as internal/hardware DetectLayout.
static DisplayState to_state(const std::string& text) {
    aegis::dfit::XrInfo xi = aegis::dfit::parse_xrandr(text);
    DisplayState d;
    d.ok = d.available = true;
    std::vector<const aegis::dfit::XrOutput*> lit;
    for (const auto& o : xi.outs) {
        aegis::DisplayOutputItem it;
        it.name = o.name;
        it.connected = o.connected;
        it.primary = o.primary;
        it.active = o.active;
        it.mode = o.active ? std::to_string(o.w) + "x" + std::to_string(o.h) : "";
        it.preferred = o.preferred;
        it.modes = o.modes;
        d.outputs.push_back(it);
        if (o.connected && o.active) lit.push_back(&o);
    }
    if (lit.size() == 1) d.layout = lit[0]->primary ? "primary_only" : "secondary_only";
    else if (lit.size() >= 2) d.layout = (lit[0]->x != lit[1]->x || lit[0]->y != lit[1]->y) ? "extend" : "duplicate";
    return d;
}

int main() {
    // primary_only: the panel lit, the TV connected and off -> choose a screen first
    {
        DisplayState d = to_state(fake("1366x768+0+0", ""));
        assert(d.layout == "primary_only");
        ResPlan p = aegis::plan_resolution(d);
        assert(p.kind == ResPlan::Kind::CHOOSE && p.outs.size() == 2);
        assert(aegis::screen_choice_label(d, p.outs[0]) == "Pantalla 1 (eDP-1): 1366x768");
        assert(aegis::screen_choice_label(d, p.outs[1]) == "Pantalla 2 (HDMI-1): apagada");
        assert(aegis::mode_list_title(d, p, p.outs[1]) == "Resolucion de Pantalla 2 (HDMI-1)");
    }
    // secondary_only: only the TV is lit -> the modes of the TV, not of the panel that is off
    {
        DisplayState d = to_state(fake("", "1920x1080+0+0"));
        assert(d.layout == "secondary_only");
        ResPlan p = aegis::plan_resolution(d);
        assert(p.kind == ResPlan::Kind::SINGLE && p.outs.size() == 1 && d.outputs[size_t(p.outs[0])].name == "HDMI-1");
        std::vector<std::string> labels, modes;
        int cur = aegis::mode_list(d.outputs[size_t(p.outs[0])], d.outputs[size_t(p.outs[0])].modes, &labels, &modes);
        assert(labels.size() == 5 && labels[0] == "Automatico (recomendado: 1920x1080)" && labels[1] == "1920x1080 (nativa)");
        assert(modes[4] == "800x600" && cur == 0);
        assert(aegis::mode_list_title(d, p, p.outs[0]) == "Resolucion de Pantalla 2 (HDMI-1)");
    }
    // extend: both lit side by side -> choose a screen, each row says its resolution
    {
        DisplayState d = to_state(fake("1366x768+0+0", "1920x1080+1366+0"));
        assert(d.layout == "extend");
        ResPlan p = aegis::plan_resolution(d);
        assert(p.kind == ResPlan::Kind::CHOOSE && p.outs.size() == 2);
        assert(aegis::screen_choice_label(d, p.outs[1]) == "Pantalla 2 (HDMI-1): 1920x1080");
        std::vector<std::string> labels, modes;
        int cur = aegis::mode_list(d.outputs[size_t(p.outs[0])], d.outputs[size_t(p.outs[0])].modes, &labels, &modes);
        assert(labels.size() == 4 && cur == 0 && modes[2] == "1280x720");
    }
    // duplicate: both lit at 0,0 -> only the modes both have
    {
        DisplayState d = to_state(fake("1280x720+0+0", "1280x720+0+0"));
        assert(d.layout == "duplicate");
        ResPlan p = aegis::plan_resolution(d);
        assert(p.kind == ResPlan::Kind::DUPLICATE && p.outs.size() == 2);
        assert(p.modes.size() == 2 && p.modes[0] == "1280x720" && p.modes[1] == "1024x768");
        assert(aegis::mode_list_title(d, p, p.outs[0]) == "Resolucion (Duplicado)");
        std::vector<std::string> labels, modes;
        int cur = aegis::mode_list(d.outputs[size_t(p.outs[0])], p.modes, &labels, &modes);
        assert(labels.size() == 3 && modes[1] == "1280x720" && cur == 1);  // 1280x720 in use, not the panel's native
    }
    // one screen only (no second connected) -> that screen, as in 0.8.5
    {
        DisplayState d = to_state(std::string(kHead) + "eDP-1 connected primary 1366x768+0+0 (normal) 344mm x 193mm\n   1366x768 60.00*+\n");
        ResPlan p = aegis::plan_resolution(d);
        assert(p.kind == ResPlan::Kind::SINGLE && d.outputs[size_t(p.outs[0])].name == "eDP-1");
    }
    // nothing connected -> no list
    {
        DisplayState d;
        assert(aegis::plan_resolution(d).kind == ResPlan::Kind::NONE);
    }
    std::puts("test_reslist ok");
    return 0;
}
