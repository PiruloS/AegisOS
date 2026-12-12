package com.aegis.remote;

import android.content.Context;
import android.content.SharedPreferences;
import android.net.ConnectivityManager;
import android.net.LinkAddress;
import android.net.LinkProperties;
import android.net.Network;

import org.json.JSONObject;

import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.Inet4Address;
import java.net.InetAddress;
import java.util.LinkedHashSet;
import java.util.Set;

/** Guarda por equipo (IP) la MAC y el broadcast de su red, y manda el paquete de Wake-on-LAN. */
final class WolStore {
    private static final String PREFS = "aegis_remote_wol";

    private WolStore() {
    }

    private static SharedPreferences sp(Context c) {
        return c.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
    }

    /** MAC guardada para ese equipo ("" si no hay). */
    static String macFor(Context c, String host) {
        return Wol.normalizeMac(sp(c).getString("mac_" + host, ""));
    }

    /**
     * Al conectar: lee /api/status y, si trae power.mac y power.wol_enabled, guarda MAC y broadcast.
     * Campos opcionales: con un sistema viejo no hay nada y no pasa nada. Llamar fuera del hilo de UI.
     */
    static void learnFromStatus(Context c, String host) {
        try {
            String txt = FileSender.httpGet("/api/status");
            if (txt == null) return;
            JSONObject power = new JSONObject(txt).optJSONObject("power");
            if (power == null || !power.optBoolean("wol_enabled", false)) return;
            String mac = Wol.normalizeMac(power.optString("mac", ""));
            if (mac.isEmpty()) return;
            SharedPreferences.Editor e = sp(c).edit().putString("mac_" + host, mac);
            String bc = currentBroadcast(c);
            if (bc != null) e.putString("bc_" + host, bc);
            e.apply();
        } catch (Throwable ignored) {
        }
    }

    /** Broadcast de la red Wi-Fi activa (IPv4) o null. */
    static String currentBroadcast(Context c) {
        try {
            ConnectivityManager cm = (ConnectivityManager) c.getSystemService(Context.CONNECTIVITY_SERVICE);
            if (cm == null) return null;
            Network n = cm.getActiveNetwork();
            if (n == null) return null;
            LinkProperties lp = cm.getLinkProperties(n);
            if (lp == null) return null;
            for (LinkAddress la : lp.getLinkAddresses()) {
                if (la.getAddress() instanceof Inet4Address) {
                    String b = Wol.broadcast(la.getAddress().getAddress(), la.getPrefixLength());
                    if (b != null) return b;
                }
            }
        } catch (Throwable ignored) {
        }
        return null;
    }

    /** Manda el paquete magico (puertos 9 y 7, 3 veces) al broadcast de la red actual y a 255.255.255.255. Fuera del hilo de UI. */
    static boolean send(Context c, String host) {
        byte[] pkt = Wol.magicPacket(Wol.parseMac(macFor(c, host)));
        if (pkt == null) return false;
        Set<String> targets = new LinkedHashSet<>();
        String bc = currentBroadcast(c);
        if (bc == null) bc = sp(c).getString("bc_" + host, null);
        if (bc != null) targets.add(bc);
        targets.add("255.255.255.255");
        boolean sent = false;
        try (DatagramSocket s = new DatagramSocket()) {
            s.setBroadcast(true);
            for (int i = 0; i < Wol.REPEATS; i++) {
                for (String t : targets) {
                    for (int port : Wol.PORTS) {
                        try {
                            s.send(new DatagramPacket(pkt, pkt.length, InetAddress.getByName(t), port));
                            sent = true;
                        } catch (Throwable ignored) {
                        }
                    }
                }
                try {
                    Thread.sleep(150);
                } catch (InterruptedException ie) {
                    break;
                }
            }
        } catch (Throwable ignored) {
        }
        return sent;
    }
}
