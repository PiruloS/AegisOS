#pragma once
// 0.8.7: size of the two QR codes of "Paso 5: Control remoto con el celular" (the APK download and the pairing).
// A phone reads a QR well from the sofa at 180 px or more; 0.8.6 drew it at 124 * scale (99 px at 1024x768).
// The box of that step is as tall as the screen allows, the QR takes what is left after the texts and the buttons,
// and the address goes under the QR (beside it, a long address was cut). No SDL here: tests/test_qrlayout.cpp.

#include <algorithm>

namespace aegis {

struct QrLayout {
    int qs = 0;      // side of each QR in px
    int text_y = 0;  // the address line, under the QR
    int pin_y = 0;   // the PIN line (pairing column)
    int end_y = 0;   // where the note and the buttons start
};

constexpr int kQrWant = 180;

// The height of the box of step 5: as tall as the screen, keeping a small border.
inline int wizard_qr_box_h(int screen_h, int normal_h, double scale) {
    return std::max(normal_h, screen_h - std::max(16, int(40 * scale + 0.5)));
}

// qy: top of the QR. box_bottom: bottom of the box. col_w: width of one column. rows: buttons under it.
inline QrLayout wizard_qr_layout(int qy, int box_bottom, int col_w, double scale, int rows) {
    auto px = [&](double v) { return std::max(1, int(v * scale + 0.5)); };
    const int under = px(4) + px(20) + px(34);                 // address line + PIN line
    const int after = px(8) + px(30) + rows * px(52) + px(12);  // note + buttons + bottom padding
    const int avail = box_bottom - qy - under - after;
    QrLayout l;
    l.qs = std::min({std::max(kQrWant, px(170)), avail, col_w - px(12)});
    l.qs = std::max(l.qs, px(90));
    l.text_y = qy + l.qs + px(4);
    l.pin_y = l.text_y + px(20);
    l.end_y = qy + l.qs + under;
    return l;
}

}  // namespace aegis
