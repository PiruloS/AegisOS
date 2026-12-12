package com.aegis.remote;

/** Wake-on-LAN: lectura de la MAC, paquete magico y direccion de broadcast. Logica pura (se prueba sin Android). */
final class Wol {
    static final int[] PORTS = {9, 7};
    static final int REPEATS = 3;
    /** Tiempo que se reintenta conectar despues de mandar el paquete. */
    static final long RETRY_WINDOW_MS = 60000L;

    private Wol() {
    }

    /** "aa:bb:cc:dd:ee:ff" (o con '-') -> 6 bytes. null si no es una MAC valida o es toda ceros / toda FF. */
    static byte[] parseMac(String s) {
        if (s == null) return null;
        String t = s.trim();
        if (!t.matches("[0-9A-Fa-f]{2}([:-][0-9A-Fa-f]{2}){5}")) return null;
        byte[] mac = new byte[6];
        boolean zero = true;
        boolean ones = true;
        for (int i = 0; i < 6; i++) {
            int v = Integer.parseInt(t.substring(i * 3, i * 3 + 2), 16);
            mac[i] = (byte) v;
            if (v != 0) zero = false;
            if (v != 0xFF) ones = false;
        }
        return (zero || ones) ? null : mac;
    }

    /** MAC normalizada en minusculas "aa:bb:..." o "" si no vale. */
    static String normalizeMac(String s) {
        byte[] m = parseMac(s);
        if (m == null) return "";
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < 6; i++) {
            if (i > 0) sb.append(':');
            sb.append(String.format("%02x", m[i] & 0xFF));
        }
        return sb.toString();
    }

    /** Paquete magico: 6 x 0xFF y despues la MAC 16 veces (102 bytes). null si la MAC no vale. */
    static byte[] magicPacket(byte[] mac) {
        if (mac == null || mac.length != 6) return null;
        byte[] p = new byte[102];
        for (int i = 0; i < 6; i++) p[i] = (byte) 0xFF;
        for (int r = 0; r < 16; r++) System.arraycopy(mac, 0, p, 6 + r * 6, 6);
        return p;
    }

    /** Broadcast de la subred: ip (4 bytes) y largo de prefijo (1..30). null si los datos no valen. */
    static String broadcast(byte[] ip, int prefix) {
        if (ip == null || ip.length != 4 || prefix < 1 || prefix > 30) return null;
        long addr = 0;
        for (int i = 0; i < 4; i++) addr = (addr << 8) | (ip[i] & 0xFF);
        long host = (1L << (32 - prefix)) - 1;
        long b = addr | host;
        return ((b >> 24) & 0xFF) + "." + ((b >> 16) & 0xFF) + "." + ((b >> 8) & 0xFF) + "." + (b & 0xFF);
    }
}
