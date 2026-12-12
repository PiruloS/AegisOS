package com.aegis.remote;

import android.app.Activity;
import android.view.View;
import android.view.ViewGroup;

/**
 * En una tableta en vertical, el control queda en una columna centrada de 600 dp en vez de estirarse a todo el
 * ancho (botones enormes y lejos del pulgar). En horizontal (mando de juego) y en celulares no cambia nada.
 */
final class TabletLayout {

    static final int MAX_WIDTH_DP = 600;

    private TabletLayout() {
    }

    /** Padding a cada lado para centrar una columna de maxPx dentro de widthPx. 0 si cabe o en horizontal. */
    static int sidePadding(int widthPx, int heightPx, int maxPx) {
        if (widthPx <= maxPx || widthPx > heightPx) return 0;
        return (widthPx - maxPx) / 2;
    }

    static void apply(Activity a) {
        final ViewGroup content = a.findViewById(android.R.id.content);
        if (content == null || content.getChildCount() == 0) return;
        final View root = content.getChildAt(0);
        final int maxPx = Math.round(MAX_WIDTH_DP * a.getResources().getDisplayMetrics().density);
        final int baseLeft = root.getPaddingLeft();
        final int baseRight = root.getPaddingRight();
        content.addOnLayoutChangeListener((v, l, t, r, b, ol, ot, or, ob) -> {
            int side = sidePadding(r - l, b - t, maxPx);
            int wantL = baseLeft + side;
            int wantR = baseRight + side;
            if (root.getPaddingLeft() != wantL || root.getPaddingRight() != wantR) {
                root.post(() -> root.setPadding(wantL, root.getPaddingTop(), wantR, root.getPaddingBottom()));
            }
        });
    }
}
