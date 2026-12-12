package com.aegis.remote;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.database.Cursor;
import android.net.Uri;
import android.provider.OpenableColumns;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.net.URLEncoder;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.Map;

/**
 * "Enviar a la TV": manda un juego (ROM), una BIOS o una foto de fondo desde el celular a Aegis OS por la web del
 * equipo (puerto 8765). El juego se manda sin consola y Aegis la detecta; si no puede (un .zip, por ejemplo),
 * se pregunta la consola y se manda otra vez. Con el PIN activado, primero se entra con el mismo PIN del control.
 */
final class FileSender {

    static final int REQ_ROM = 4101;
    static final int REQ_BIOS = 4102;
    static final int REQ_BG_HOME = 4103;
    static final int REQ_BG_ARCADE = 4104;
    static final int REQ_BG_CONSOLE = 4105;

    /** Limite de las fotos de fondo en Aegis OS (internal/apps). */
    private static final long MAX_IMAGE = 16L << 20;

    /** Consolas que se pueden elegir cuando Aegis no detecta la consola de un juego (claves de internal/arcade). */
    private static final String[][] CONSOLES = {
            {"arcade", "Arcade (FBNeo)"}, {"neogeo", "Neo Geo"}, {"nes", "NES"}, {"snes", "Super Nintendo"},
            {"n64", "Nintendo 64"}, {"gb", "Game Boy"}, {"gbc", "Game Boy Color"}, {"gba", "Game Boy Advance"},
            {"genesis", "Mega Drive / Genesis"}, {"sms", "Master System"}, {"gg", "Game Gear"}, {"segacd", "Sega CD"},
            {"sega32x", "Sega 32X"}, {"pce", "PC Engine"}, {"ps1", "PlayStation"}, {"psp", "PSP"},
            {"dreamcast", "Dreamcast"}, {"atari2600", "Atari 2600"}, {"atari7800", "Atari 7800"}, {"lynx", "Atari Lynx"},
            {"ngp", "Neo Geo Pocket"}, {"ngpc", "Neo Geo Pocket Color"}, {"wswan", "WonderSwan"}, {"msx", "MSX"},
    };

    private static volatile String sessionCookie = "";
    /** true si un login ya respondio sin cookie: la TV no pide PIN en la web. */
    private static volatile boolean noCookieNeeded = false;

    /** Al conectar con otra TV (o la misma) se olvida la sesion web anterior. */
    static void clearSession() {
        sessionCookie = "";
        noCookieNeeded = false;
    }

    private FileSender() {
    }

    /** Menu "Enviar a la TV". La opcion de fondo de consola solo aparece con un juego o consola en pantalla. */
    static void showMenu(final Activity a, final Runnable haptic) {
        final String console = RemoteClient.getInstance().getActiveConsole();
        final boolean hasConsole = console != null && !console.isEmpty() && !"tv".equals(console);
        String[] labels = hasConsole
                ? new String[]{a.getString(R.string.send_opt_rom), "BIOS", a.getString(R.string.send_opt_bg_home), a.getString(R.string.send_opt_bg_arcade), a.getString(R.string.send_opt_bg_console, console)}
                : new String[]{a.getString(R.string.send_opt_rom), "BIOS", a.getString(R.string.send_opt_bg_home), a.getString(R.string.send_opt_bg_arcade)};
        new AlertDialog.Builder(a)
                .setTitle(a.getString(R.string.send_title))
                .setItems(labels, (d, which) -> {
                    if (haptic != null) haptic.run();
                    switch (which) {
                        case 0: pick(a, REQ_ROM, "*/*"); break;
                        case 1: pick(a, REQ_BIOS, "*/*"); break;
                        case 2: pick(a, REQ_BG_HOME, "image/*"); break;
                        case 3: pick(a, REQ_BG_ARCADE, "image/*"); break;
                        default: pick(a, REQ_BG_CONSOLE, "image/*"); break;
                    }
                })
                .setNegativeButton(a.getString(R.string.common_cancel), null)
                .show();
    }

    private static void pick(Activity a, int req, String mime) {
        Intent i = new Intent(Intent.ACTION_OPEN_DOCUMENT);
        i.addCategory(Intent.CATEGORY_OPENABLE);
        i.setType(mime);
        try {
            a.startActivityForResult(i, req);
        } catch (ActivityNotFoundException ex) {
            Intent g = new Intent(Intent.ACTION_GET_CONTENT);
            g.addCategory(Intent.CATEGORY_OPENABLE);
            g.setType(mime);
            try {
                a.startActivityForResult(Intent.createChooser(g, a.getString(R.string.send_choose_file)), req);
            } catch (ActivityNotFoundException ex2) {
                Toast.makeText(a, a.getString(R.string.send_no_browser), Toast.LENGTH_LONG).show();
            }
        }
    }

    /** Llamar desde onActivityResult. Devuelve true si el resultado era de "Enviar a la TV". */
    static boolean handleResult(Activity a, int req, int res, Intent data) {
        if (req < REQ_ROM || req > REQ_BG_CONSOLE) return false;
        if (res != Activity.RESULT_OK || data == null || data.getData() == null) return true;
        String sys = null;
        if (req == REQ_BG_CONSOLE) sys = RemoteClient.getInstance().getActiveConsole();
        send(a, req, data.getData(), sys);
        return true;
    }

    private static final class Picked {
        String name;
        long size = -1;
    }

    private static Picked describe(Activity a, Uri uri) {
        Picked p = new Picked();
        try (Cursor c = a.getContentResolver().query(uri, null, null, null, null)) {
            if (c != null && c.moveToFirst()) {
                int ni = c.getColumnIndex(OpenableColumns.DISPLAY_NAME);
                int si = c.getColumnIndex(OpenableColumns.SIZE);
                if (ni >= 0 && !c.isNull(ni)) p.name = c.getString(ni);
                if (si >= 0 && !c.isNull(si)) p.size = c.getLong(si);
            }
        } catch (Throwable ignored) {
        }
        if (p.name == null || p.name.trim().isEmpty()) p.name = a.getString(R.string.send_default_name);
        return p;
    }

    /** Dialogo con barra de avance. */
    private static final class Progress {
        final AlertDialog dialog;
        final ProgressBar bar;
        final TextView text;
        volatile boolean cancelled = false;
        volatile HttpURLConnection conn;

        Progress(Activity a, String title) {
            float d = a.getResources().getDisplayMetrics().density;
            LinearLayout box = new LinearLayout(a);
            box.setOrientation(LinearLayout.VERTICAL);
            int pad = Math.round(20 * d);
            box.setPadding(pad, pad, pad, pad);
            bar = new ProgressBar(a, null, android.R.attr.progressBarStyleHorizontal);
            bar.setMax(1000);
            text = new TextView(a);
            text.setText(a.getString(R.string.send_preparing));
            box.addView(bar);
            box.addView(text);
            dialog = new AlertDialog.Builder(a).setTitle(title).setView(box).setCancelable(false)
                    .setNegativeButton(a.getString(R.string.common_cancel), (dlg, w) -> {
                        cancelled = true;
                        final HttpURLConnection cc = conn;
                        if (cc != null) {
                            // disconnect() fuera del hilo principal.
                            new Thread(() -> {
                                try {
                                    cc.disconnect();
                                } catch (Throwable ignored) {
                                }
                            }, "aegis-send-cancel").start();
                        }
                    }).create();
            dialog.show();
        }
    }

    private static void send(final Activity a, final int req, final Uri uri, final String system) {
        final Picked p = describe(a, uri);
        final boolean image = req >= REQ_BG_HOME;
        if (image && p.size > MAX_IMAGE) {
            Toast.makeText(a, a.getString(R.string.send_photo_big), Toast.LENGTH_LONG).show();
            return;
        }
        final Progress pr = new Progress(a, a.getString(R.string.send_sending, p.name));
        new Thread(() -> {
            Result r;
            try {
                // Con PIN activo, entrar antes del primer envio evita subir el archivo dos veces.
                // Si la TV no dio cookie (sin PIN activo), no se repite el login en cada envio.
                if (sessionCookie.isEmpty() && !noCookieNeeded) login();
                if (pr.cancelled) throw new java.io.IOException("cancelado");
                r = upload(a, req, uri, p, system, pr);
                if (r.code == 401) {
                    // El PIN esta activado: entrar con el PIN del control y probar una vez mas.
                    if (login()) r = upload(a, req, uri, p, system, pr);
                }
            } catch (Throwable ex) {
                r = new Result();
                r.code = -1;
                r.error = ex.getMessage() != null ? ex.getMessage() : ex.toString();
            }
            final Result fr = r;
            a.runOnUiThread(() -> {
                try {
                    pr.dialog.dismiss();
                } catch (Throwable ignored) {
                }
                if (a.isFinishing()) return; // la pantalla se cerro durante el envio
                if (pr.cancelled && fr.code != 200) {
                    Toast.makeText(a, a.getString(R.string.send_cancelled), Toast.LENGTH_SHORT).show();
                    return;
                }
                finish(a, req, uri, p, fr);
            });
        }, "aegis-send-file").start();
    }

    private static void finish(final Activity a, final int req, final Uri uri, Picked p, Result r) {
        if (r.code == 200 && r.json != null && r.json.optBoolean("ok", false)) {
            String msg;
            if (req == REQ_ROM) {
                String sys = r.json.optString("system", "");
                msg = "bios".equals(sys) ? a.getString(R.string.send_done_was_bios, p.name)
                        : (sys.isEmpty() ? a.getString(R.string.send_done, p.name) : a.getString(R.string.send_done_console, p.name, labelOf(sys)));
            } else if (req == REQ_BIOS) {
                msg = a.getString(R.string.send_bios_saved, p.name);
            } else {
                msg = a.getString(R.string.send_bg_changed);
            }
            Toast.makeText(a, msg, Toast.LENGTH_LONG).show();
            return;
        }
        if (req == REQ_ROM && r.json != null && "need_system".equals(r.json.optString("error"))) {
            String[] labels = new String[CONSOLES.length];
            for (int i = 0; i < CONSOLES.length; i++) labels[i] = CONSOLES[i][1];
            new AlertDialog.Builder(a)
                    .setTitle(a.getString(R.string.send_which_console, p.name))
                    .setItems(labels, (d, which) -> send(a, req, uri, CONSOLES[which][0]))
                    .setNegativeButton(a.getString(R.string.common_cancel), null)
                    .show();
            return;
        }
        Toast.makeText(a, a.getString(R.string.send_failed, explain(a, r)), Toast.LENGTH_LONG).show();
    }

    private static String labelOf(String key) {
        for (String[] c : CONSOLES) if (c[0].equals(key)) return c[1];
        return key;
    }

    private static String explain(Activity a, Result r) {
        if (r.code == 401) return a.getString(R.string.send_err_pin);
        if (r.code == -1) return a.getString(R.string.send_err_noconn, String.valueOf(r.error));
        String e = r.json != null ? r.json.optString("error", "") : "";
        if (e.isEmpty()) e = r.error != null ? r.error : a.getString(R.string.send_err_code, r.code);
        switch (e) {
            case "empty_upload": return a.getString(R.string.send_err_empty);
            case "invalid_filename": return a.getString(R.string.send_err_name);
            case "unknown_system": case "consola desconocida": return a.getString(R.string.send_err_system);
            case "file_too_big": return a.getString(R.string.send_err_big);
            default: return e;
        }
    }

    private static final class Result {
        int code;
        JSONObject json;
        String error;
    }

    private static String base() {
        return "http://" + RemoteClient.getInstance().getHostOnly() + ":8765";
    }

    private static String enc(String s) throws Exception {
        return URLEncoder.encode(s, "UTF-8").replace("+", "%20");
    }

    private static Result upload(Activity a, int req, Uri uri, Picked p, String system, Progress pr) throws Exception {
        String path;
        boolean multipart = false;
        String[][] fields = null;
        switch (req) {
            case REQ_ROM:
                path = "/api/arcade/upload?target=rom&system=" + enc(system == null ? "auto" : system);
                break;
            case REQ_BIOS:
                path = "/api/arcade/upload?target=bios&system=bios";
                break;
            case REQ_BG_HOME:
                path = "/api/apps/wallpaper";
                multipart = true;
                fields = new String[][]{{"mode", "streaming"}};
                break;
            case REQ_BG_ARCADE:
                path = "/api/apps/wallpaper";
                multipart = true;
                fields = new String[][]{{"mode", "arcade"}};
                break;
            default:
                path = "/api/theme/system_backdrop";
                multipart = true;
                fields = new String[][]{{"system", system == null ? "" : system}};
                break;
        }
        HttpURLConnection c = (HttpURLConnection) new URL(base() + path).openConnection();
        c.setConnectTimeout(5000);
        c.setReadTimeout(180000);
        pr.conn = c;
        c.setDoOutput(true);
        c.setRequestMethod("POST");
        if (!sessionCookie.isEmpty()) c.setRequestProperty("Cookie", sessionCookie);
        String boundary = "----aegis" + System.nanoTime();
        byte[] head = new byte[0];
        byte[] tail = new byte[0];
        if (multipart) {
            StringBuilder sb = new StringBuilder();
            for (String[] f : fields) {
                sb.append("--").append(boundary).append("\r\n")
                        .append("Content-Disposition: form-data; name=\"").append(f[0]).append("\"\r\n\r\n")
                        .append(f[1]).append("\r\n");
            }
            String safeName = p.name.replace("\"", "").replace("\r", "").replace("\n", "");
            sb.append("--").append(boundary).append("\r\n")
                    .append("Content-Disposition: form-data; name=\"file\"; filename=\"").append(safeName).append("\"\r\n")
                    .append("Content-Type: application/octet-stream\r\n\r\n");
            head = sb.toString().getBytes(StandardCharsets.UTF_8);
            tail = ("\r\n--" + boundary + "--\r\n").getBytes(StandardCharsets.UTF_8);
            c.setRequestProperty("Content-Type", "multipart/form-data; boundary=" + boundary);
        } else {
            c.setRequestProperty("Content-Type", "application/octet-stream");
            c.setRequestProperty("X-Filename", enc(p.name));
        }
        if (p.size >= 0) {
            c.setFixedLengthStreamingMode(p.size + head.length + tail.length);
        } else {
            c.setChunkedStreamingMode(64 * 1024);
        }
        long sent = 0;
        long lastUi = 0;
        try (InputStream in = a.getContentResolver().openInputStream(uri); OutputStream out = c.getOutputStream()) {
            if (in == null) throw new IllegalStateException(a.getString(R.string.send_err_open));
            out.write(head);
            byte[] buf = new byte[64 * 1024];
            int n;
            while ((n = in.read(buf)) > 0) {
                if (pr.cancelled) throw new java.io.IOException("cancelado");
                out.write(buf, 0, n);
                sent += n;
                long now = System.currentTimeMillis();
                if (now - lastUi > 200) {
                    lastUi = now;
                    final long fs = sent;
                    a.runOnUiThread(() -> {
                        if (a.isFinishing()) return;
                        if (p.size > 0) {
                            pr.bar.setProgress((int) Math.min(1000, fs * 1000 / p.size));
                            pr.text.setText(a.getString(R.string.send_progress, mb(fs), mb(p.size)));
                        } else {
                            pr.bar.setIndeterminate(true);
                            pr.text.setText(a.getString(R.string.send_progress_unknown, mb(fs)));
                        }
                    });
                }
            }
            out.write(tail);
        }
        Result r = new Result();
        r.code = c.getResponseCode();
        InputStream body = r.code >= 400 ? c.getErrorStream() : c.getInputStream();
        if (body != null) {
            String txt = readAll(body);
            try {
                r.json = new JSONObject(txt);
            } catch (Throwable ignored) {
                r.error = txt.length() > 120 ? txt.substring(0, 120) : txt;
            }
        }
        c.disconnect();
        return r;
    }

    /** Entra en la web de la TV con el PIN del control y guarda la cookie de sesion. */
    private static boolean login() {
        try {
            String pin = RemoteClient.getInstance().getPin();
            if (pin == null || pin.isEmpty()) return false;
            HttpURLConnection c = (HttpURLConnection) new URL(base() + "/login").openConnection();
            c.setInstanceFollowRedirects(false);
            c.setConnectTimeout(5000);
            c.setReadTimeout(10000);
            c.setDoOutput(true);
            c.setRequestMethod("POST");
            c.setRequestProperty("Content-Type", "application/x-www-form-urlencoded");
            byte[] form = ("pin=" + enc(pin) + "&next=%2F").getBytes(StandardCharsets.UTF_8);
            c.setFixedLengthStreamingMode(form.length);
            try (OutputStream out = c.getOutputStream()) {
                out.write(form);
            }
            int code = c.getResponseCode();
            Map<String, List<String>> hdr = c.getHeaderFields();
            c.disconnect();
            if (hdr == null) return false;
            for (Map.Entry<String, List<String>> e : hdr.entrySet()) {
                if (e.getKey() == null || !"set-cookie".equalsIgnoreCase(e.getKey())) continue;
                for (String v : e.getValue()) {
                    if (v != null && v.startsWith("aegis_session=")) {
                        int semi = v.indexOf(';');
                        sessionCookie = semi > 0 ? v.substring(0, semi) : v;
                        return true;
                    }
                }
            }
            // Respuesta normal (no error) y sin cookie: la web no pide PIN.
            if (code < 400) noCookieNeeded = true;
        } catch (Throwable ignored) {
        }
        return false;
    }

    /** GET simple a la TV (usa la cookie de la web si hace falta). Devuelve el texto o null. Llamar fuera del hilo de UI. */
    static String httpGet(String path) {
        for (int attempt = 0; attempt < 2; attempt++) {
            try {
                if (attempt == 1 || (sessionCookie.isEmpty() && !noCookieNeeded)) login();
                HttpURLConnection c = (HttpURLConnection) new URL(base() + path).openConnection();
                c.setConnectTimeout(5000);
                c.setReadTimeout(8000);
                if (!sessionCookie.isEmpty()) c.setRequestProperty("Cookie", sessionCookie);
                int code = c.getResponseCode();
                if (code == 401 || code == 403) {
                    c.disconnect();
                    continue;
                }
                if (code >= 400) {
                    c.disconnect();
                    return null;
                }
                return readAll(c.getInputStream());
            } catch (Throwable ignored) {
                return null;
            }
        }
        return null;
    }

    private static String readAll(InputStream in) throws Exception {
        ByteArrayOutputStream bo = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        int total = 0;
        while ((n = in.read(buf)) > 0 && total < 65536) {
            bo.write(buf, 0, n);
            total += n;
        }
        in.close();
        return new String(bo.toByteArray(), StandardCharsets.UTF_8);
    }

    private static String mb(long bytes) {
        if (bytes < 1024 * 1024) return (bytes / 1024) + " KB";
        return String.format(java.util.Locale.US, "%.1f MB", bytes / 1048576.0);
    }
}
