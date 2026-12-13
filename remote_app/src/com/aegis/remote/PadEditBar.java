package com.aegis.remote;

import android.app.Activity;
import android.app.AlertDialog;
import android.graphics.drawable.GradientDrawable;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.HorizontalScrollView;
import android.widget.LinearLayout;
import android.widget.TextView;

/**
 * Barra de herramientas del modo "Personalizar" del mando tactil: achicar, agrandar, ocultar, cambiar la funcion
 * de un boton, turbo, stick derecho y restablecer. Se dibuja encima del mando, abajo.
 */
final class PadEditBar {

    /** Botones del mando a los que se puede reasignar un boton (los que Aegis OS entiende: ver internal/uinput). */
    private String[] functionNames() {
        return new String[]{
                act.getString(R.string.pad_btn_b), act.getString(R.string.pad_btn_a), act.getString(R.string.pad_btn_y), act.getString(R.string.pad_btn_x),
                "L1", "R1", "L2", "R2", act.getString(R.string.pad_btn_l3), act.getString(R.string.pad_btn_r3),
                "Select / Coin", "Start", "Menu"
        };
    }
    private static final int[] FUNCTION_CODES = {304, 305, 308, 307, 310, 311, 312, 313, 317, 318, 314, 315, 316};

    private final Activity act;
    private final VirtualGamepadView pad;
    private final Runnable onExit;
    private final LinearLayout bar;
    private final TextView info;
    private final Button btnFunction;
    private final Button btnTurbo;
    private final Button btnRightStick;
    private final Button btnHide;

    PadEditBar(Activity act, VirtualGamepadView pad, Runnable onExit) {
        this.act = act;
        this.pad = pad;
        this.onExit = onExit;

        bar = new LinearLayout(act);
        bar.setOrientation(LinearLayout.VERTICAL);
        bar.setBackgroundColor(0xEE12141A);
        bar.setPadding(dp(10), dp(6), dp(10), dp(8));
        bar.setVisibility(View.GONE);

        info = new TextView(act);
        info.setTextColor(0xFFF2F0EB);
        info.setTextSize(12f);
        info.setPadding(dp(2), 0, 0, dp(4));
        bar.addView(info);

        LinearLayout row = new LinearLayout(act);
        row.setOrientation(LinearLayout.HORIZONTAL);
        HorizontalScrollView scroll = new HorizontalScrollView(act);
        scroll.setHorizontalScrollBarEnabled(false);
        scroll.addView(row);
        bar.addView(scroll);

        row.addView(chip(act.getString(R.string.edit_shrink), v -> pad.editScale(0.87f)));
        row.addView(chip(act.getString(R.string.edit_grow), v -> pad.editScale(1.15f)));
        btnHide = chip(act.getString(R.string.edit_hide), v -> pad.editToggleHidden());
        row.addView(btnHide);
        btnFunction = chip(act.getString(R.string.edit_function), v -> showFunctionPicker());
        row.addView(btnFunction);
        btnTurbo = chip("Turbo", v -> pad.editToggleTurbo());
        row.addView(btnTurbo);
        btnRightStick = chip(act.getString(R.string.edit_right_stick), v -> {
            pad.editToggleRightStick();
            refreshButtons(false);
        });
        row.addView(btnRightStick);
        row.addView(chip(act.getString(R.string.common_reset), v -> confirmReset()));
        row.addView(chip(act.getString(R.string.edit_done), v -> exit()));

        pad.setEditListener((description, isButton) -> {
            info.setText(description);
            refreshButtons(isButton);
        });
        refreshButtons(false);
    }

    /** Pone la barra sobre el mando (abajo). El mando debe estar dentro de un FrameLayout. */
    void attachTo(ViewGroup parent) {
        if (parent instanceof FrameLayout) {
            FrameLayout.LayoutParams lp = new FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM);
            parent.addView(bar, lp);
        }
    }

    boolean isShowing() {
        return bar.getVisibility() == View.VISIBLE;
    }

    void enter() {
        pad.setEditMode(true);
        bar.setVisibility(View.VISIBLE);
        info.setText(act.getString(R.string.pad_select_hint));
        refreshButtons(false);
    }

    void exit() {
        pad.setEditMode(false);
        bar.setVisibility(View.GONE);
        if (onExit != null) onExit.run();
    }

    private void refreshButtons(boolean isButton) {
        btnFunction.setEnabled(isButton);
        btnTurbo.setEnabled(isButton);
        btnFunction.setAlpha(isButton ? 1f : 0.4f);
        btnTurbo.setAlpha(isButton ? 1f : 0.4f);
        btnRightStick.setText(pad.isRightStickOn() ? act.getString(R.string.edit_remove_rstick) : act.getString(R.string.edit_add_rstick));
    }

    private void showFunctionPicker() {
        new AlertDialog.Builder(act)
                .setTitle(act.getString(R.string.edit_pick_fn))
                .setItems(functionNames(), (d, which) -> pad.editRemap(FUNCTION_CODES[which]))
                .setNegativeButton(act.getString(R.string.common_cancel), null)
                .show();
    }

    private void confirmReset() {
        new AlertDialog.Builder(act)
                .setTitle(act.getString(R.string.edit_reset_title))
                .setMessage(act.getString(R.string.edit_reset_msg))
                .setPositiveButton(act.getString(R.string.common_reset), (d, w) -> pad.editReset())
                .setNegativeButton(act.getString(R.string.common_cancel), null)
                .show();
    }

    private Button chip(String text, View.OnClickListener l) {
        Button b = new Button(act);
        b.setText(text);
        b.setAllCaps(false);
        b.setTextSize(12f);
        b.setTextColor(0xFFF2F0EB);
        b.setPadding(dp(12), 0, dp(12), 0);
        GradientDrawable bg = new GradientDrawable();
        bg.setColor(0xFF1A1E26);
        bg.setCornerRadius(dp(10));
        bg.setStroke(dp(1), 0xFF2A303B);
        b.setBackground(bg);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.WRAP_CONTENT, dp(38));
        lp.rightMargin = dp(6);
        b.setLayoutParams(lp);
        b.setOnClickListener(l);
        return b;
    }

    private int dp(float v) {
        return Math.round(v * act.getResources().getDisplayMetrics().density);
    }
}
