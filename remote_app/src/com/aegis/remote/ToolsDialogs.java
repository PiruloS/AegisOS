package com.aegis.remote;

import android.app.Activity;
import android.app.AlertDialog;
import android.graphics.drawable.GradientDrawable;
import android.view.Gravity;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import java.util.Arrays;
import java.util.HashSet;
import java.util.Set;

/**
 * Paneles de botones extra del control remoto: herramientas de RetroArch (estados, velocidad, discos, menu...)
 * y controles web (atras, pestanas, zoom, teclas de video). Cada boton manda una accion con nombre a Aegis OS,
 * que solo acepta las que estan en su lista (ver internal/remote/actions.go).
 */
final class ToolsDialogs {

    private ToolsDialogs() {
    }

    private static final class Section {
        final int title;
        final Item[] items;

        Section(int title, Item... items) {
            this.title = title;
            this.items = items;
        }
    }

    private static final class Item {
        final int label;
        final String action;

        Item(int label, String action) {
            this.label = label;
            this.action = action;
        }
    }

    private static Item b(int label, String action) {
        return new Item(label, action);
    }

    /** Acciones que cierran o reinician el juego: piden confirmacion antes de enviarse. */
    private static final Set<String> CONFIRM = new HashSet<>(Arrays.asList("QUIT", "CLOSE_CONTENT", "RESET"));

    private static final Section[] EMULATOR = {
            new Section(R.string.tools_partida,
                    b(R.string.tools_pausa, "PAUSE_TOGGLE"), b(R.string.tools_avanzar_1_cuadro, "FRAMEADVANCE"), b(R.string.tools_reiniciar, "RESET"),
                    b(R.string.tools_cerrar_juego, "CLOSE_CONTENT"), b(R.string.tools_salir_de_retroarch, "QUIT")),
            new Section(R.string.tools_estados_guardados,
                    b(R.string.tools_guardar_estado, "SAVE_STATE"), b(R.string.tools_cargar_estado, "LOAD_STATE"), b(R.string.tools_guardar_partida_sram, "SAVE_FILES"),
                    b(R.string.tools_slot_plus, "STATE_SLOT_PLUS"), b(R.string.tools_slot_minus, "STATE_SLOT_MINUS")),
            new Section(R.string.tools_velocidad,
                    b(R.string.tools_avance_rapido, "FAST_FORWARD"), b(R.string.tools_camara_lenta, "SLOWMOTION"), b(R.string.tools_rebobinar, "REWIND")),
            new Section(R.string.tools_discos_juegos_de_varios_discos,
                    b(R.string.tools_expulsar_insertar, "DISK_EJECT_TOGGLE"), b(R.string.tools_disco_siguiente, "DISK_NEXT"), b(R.string.tools_disco_anterior, "DISK_PREV")),
            new Section(R.string.tools_menu_de_retroarch,
                    b(R.string.tools_abrir_cerrar_menu, "MENU_TOGGLE"), b(R.string.tools_arriba, "MENU_UP"), b(R.string.tools_abajo, "MENU_DOWN"),
                    b(R.string.tools_izquierda, "MENU_LEFT"), b(R.string.tools_derecha, "MENU_RIGHT"), b(R.string.tools_aceptar, "MENU_A"), b(R.string.tools_atras, "MENU_B")),
            new Section(R.string.tools_imagen_y_sonido,
                    b(R.string.tools_captura_de_pantalla, "SCREENSHOT"), b(R.string.tools_silenciar, "MUTE"), b(R.string.tools_volume_plus, "VOLUME_UP"), b(R.string.tools_volume_minus, "VOLUME_DOWN"),
                    b(R.string.tools_shader_on_off, "SHADER_TOGGLE"), b(R.string.tools_shader_siguiente, "SHADER_NEXT"), b(R.string.tools_shader_anterior, "SHADER_PREV"),
                    b(R.string.tools_mostrar_fps, "FPS_TOGGLE"), b(R.string.tools_cambiar_overlay, "OVERLAY_NEXT")),
            new Section(R.string.tools_extras,
                    b(R.string.tools_turbo, "TURBO_FIRE_TOGGLE"), b(R.string.tools_truco_on_off, "CHEAT_TOGGLE"), b(R.string.tools_truco_siguiente, "CHEAT_INDEX_PLUS"),
                    b(R.string.tools_truco_anterior, "CHEAT_INDEX_MINUS"), b(R.string.tools_foco_del_juego, "GAME_FOCUS_TOGGLE"))
    };

    private static final Section[] BROWSER = {
            new Section(R.string.tools_navegacion,
                    b(R.string.tools_atras, "back"), b(R.string.tools_adelante, "forward"), b(R.string.tools_recargar, "reload"),
                    b(R.string.tools_barra_de_direcciones, "address"), b(R.string.tools_buscar_en_la_pagina, "find"), b(R.string.tools_pantalla_completa, "fullscreen")),
            new Section(R.string.tools_pestanas,
                    b(R.string.tools_nueva, "new_tab"), b(R.string.tools_cerrar, "close_tab"), b(R.string.tools_siguiente, "next_tab"), b(R.string.tools_anterior, "prev_tab")),
            new Section(R.string.tools_pagina,
                    b(R.string.tools_subir_pagina, "page_up"), b(R.string.tools_bajar_pagina, "page_down"), b(R.string.tools_inicio, "top"), b(R.string.tools_final, "bottom"),
                    b(R.string.tools_zoom_plus, "zoom_in"), b(R.string.tools_zoom_minus, "zoom_out"), b(R.string.tools_zoom_100, "zoom_reset")),
            new Section(R.string.tools_video_youtube_y_similares,
                    b(R.string.tools_play_pausa, "video_play"), b(R.string.tools_minus_10s, "video_back"), b(R.string.tools_plus_10s, "video_fwd"),
                    b(R.string.tools_subtitulos, "video_captions"), b(R.string.tools_silenciar, "video_mute"), b(R.string.tools_pantalla_completa, "video_fullscreen"),
                    b(R.string.tools_mas_rapido, "video_faster"), b(R.string.tools_mas_lento, "video_slower"),
                    b(R.string.tools_video_siguiente, "video_next"), b(R.string.tools_video_anterior, "video_prev"))
    };

    static void showEmulatorTools(Activity act, Runnable haptic) {
        show(act, act.getString(R.string.tools_emulator_title), EMULATOR, true, haptic);
    }

    static void showBrowserTools(Activity act, Runnable haptic) {
        show(act, act.getString(R.string.web_controls), BROWSER, false, haptic);
    }

    private static int dp(Activity act, float v) {
        return Math.round(v * act.getResources().getDisplayMetrics().density);
    }

    private static void show(final Activity act, String title, Section[] sections, final boolean retro, final Runnable haptic) {
        ScrollView scroll = new ScrollView(act);
        LinearLayout root = new LinearLayout(act);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setPadding(dp(act, 12), dp(act, 8), dp(act, 12), dp(act, 12));
        root.setBackgroundColor(0xFF0B1220);
        scroll.addView(root);

        final int columns = 3;
        for (Section sec : sections) {
            TextView head = new TextView(act);
            head.setText(act.getString(sec.title).toUpperCase(java.util.Locale.getDefault()));
            head.setTextColor(0xFF94A3B8);
            head.setTextSize(11f);
            head.setPadding(dp(act, 4), dp(act, 14), 0, dp(act, 4));
            root.addView(head);

            LinearLayout row = null;
            int inRow = 0;
            for (final Item item : sec.items) {
                if (row == null || inRow == columns) {
                    row = new LinearLayout(act);
                    row.setOrientation(LinearLayout.HORIZONTAL);
                    root.addView(row);
                    inRow = 0;
                }
                row.addView(makeButton(act, act.getString(item.label), item.action, retro, haptic));
                inRow++;
            }
            // Relleno invisible para que los botones de la ultima fila no se estiren.
            while (row != null && inRow < columns) {
                View pad = new View(act);
                pad.setLayoutParams(new LinearLayout.LayoutParams(0, dp(act, 44), 1f));
                row.addView(pad);
                inRow++;
            }
        }

        new AlertDialog.Builder(act)
                .setTitle(title)
                .setView(scroll)
                .setNegativeButton(act.getString(R.string.common_close), null)
                .show();
    }

    private static Button makeButton(final Activity act, final String label, final String action, final boolean retro, final Runnable haptic) {
        Button btn = new Button(act);
        btn.setText(label);
        btn.setAllCaps(false);
        btn.setTextColor(0xFFF1F5F9);
        btn.setTextSize(12f);
        btn.setGravity(Gravity.CENTER);
        btn.setPadding(dp(act, 4), 0, dp(act, 4), 0);
        GradientDrawable bg = new GradientDrawable();
        bg.setColor(0xFF1E293B);
        bg.setCornerRadius(dp(act, 10));
        bg.setStroke(dp(act, 1), 0xFF334155);
        btn.setBackground(bg);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(0, dp(act, 44), 1f);
        lp.setMargins(dp(act, 3), dp(act, 3), dp(act, 3), dp(act, 3));
        btn.setLayoutParams(lp);
        btn.setOnClickListener(v -> {
            if (haptic != null) haptic.run();
            if (retro && CONFIRM.contains(action)) {
                new AlertDialog.Builder(act)
                        .setTitle(label + "?")
                        .setMessage(act.getString(R.string.tools_confirm_msg))
                        .setPositiveButton(act.getString(R.string.common_yes), (d, w) -> send(act, action, true))
                        .setNegativeButton(act.getString(R.string.common_no), null)
                        .show();
            } else {
                send(act, action, retro);
            }
        });
        return btn;
    }

    private static void send(Activity act, String action, boolean retro) {
        RemoteClient client = RemoteClient.getInstance();
        if (!client.isConnected()) {
            Toast.makeText(act, act.getString(R.string.no_conn_aegis), Toast.LENGTH_SHORT).show();
            return;
        }
        if (retro) {
            client.sendRetro(action);
        } else {
            client.sendBrowser(action);
        }
    }
}
