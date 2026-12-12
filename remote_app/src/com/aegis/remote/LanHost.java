package com.aegis.remote;

/** G-1 / M-1 / M-5: que direcciones valen como "una TV de mi red local". Logica pura. */
public final class LanHost {
    private LanHost() {
    }

    /**
     * true solo para IPv4 en forma a.b.c.d (cada parte 0..255, sin ceros de relleno raros) y privada:
     * 10/8, 172.16/12, 192.168/16 o 169.254/16. Nunca loopback, 0.0.0.0, nombres ni IPv6.
     */
    public static boolean isPrivateIpv4(String h) {
        if (h == null) return false;
        String[] p = h.trim().split("\\.", -1);
        if (p.length != 4) return false;
        int[] v = new int[4];
        for (int i = 0; i < 4; i++) {
            if (!p[i].matches("[0-9]{1,3}")) return false;
            v[i] = Integer.parseInt(p[i]);
            if (v[i] > 255) return false;
        }
        if (v[0] == 10) return true;
        if (v[0] == 172 && v[1] >= 16 && v[1] <= 31) return true;
        if (v[0] == 192 && v[1] == 168) return true;
        return v[0] == 169 && v[1] == 254;
    }

    /** M-1: se puede autoconectar solo si es exactamente el ultimo host:puerto con el que ya se conecto. */
    public static boolean isLastConnected(String lastHost, int lastPort, String host, int port) {
        return lastHost != null && !lastHost.isEmpty() && lastHost.equals(host) && lastPort == port && port > 0;
    }
}
