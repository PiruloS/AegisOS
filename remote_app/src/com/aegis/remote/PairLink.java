package com.aegis.remote;

import java.net.URI;
import java.net.URLDecoder;
import java.util.HashMap;
import java.util.Map;

/**
 * Enlace de emparejar de la TV. Formas aceptadas:
 *  - aegisremote://pair?host=192.168.1.50&port=8766&pin=1234
 *  - http://192.168.1.50:8765/pair?pin=1234[&port=8766]   (host = el de la direccion; port = puerto TCP, 8766 si falta)
 * "pin" es obligatorio (4 digitos). "port" (o "tcp_port") es el puerto TCP del mando.
 */
public final class PairLink {
    public static final int DEFAULT_TCP_PORT = 8766;

    public final String host;
    public final int port;
    public final String pin;

    private PairLink(String host, int port, String pin) {
        this.host = host;
        this.port = port;
        this.pin = pin;
    }

    /** null si el texto no es un enlace valido. */
    public static PairLink parse(String text) {
        if (text == null) return null;
        String t = text.trim();
        if (t.isEmpty() || t.length() > 512) return null;
        try {
            URI u = new URI(t);
            String scheme = u.getScheme() == null ? "" : u.getScheme().toLowerCase();
            Map<String, String> q = query(u.getRawQuery());
            String host;
            if ("aegisremote".equals(scheme)) {
                host = q.get("host");
            } else if ("http".equals(scheme) || "https".equals(scheme)) {
                host = u.getHost();
            } else {
                return null;
            }
            if (!validHost(host) || !LanHost.isPrivateIpv4(host.trim())) return null; // G-1: solo IPv4 privada
            String pin = q.get("pin");
            if (pin == null || !pin.matches("[0-9]{4}")) return null;
            String ps = q.get("port");
            if (ps == null) ps = q.get("tcp_port");
            int port = DEFAULT_TCP_PORT;
            if (ps != null) {
                port = Integer.parseInt(ps.trim());
                if (port < 1 || port > 65535) return null;
            }
            return new PairLink(host.trim(), port, pin);
        } catch (Exception e) {
            return null;
        }
    }

    /** Solo letras, numeros, punto, guion y dos puntos (IPv4, nombre o IPv6 sin corchetes). */
    static boolean validHost(String h) {
        return h != null && !h.trim().isEmpty() && h.length() <= 253 && h.trim().matches("[A-Za-z0-9.:\\-]+");
    }

    private static Map<String, String> query(String raw) throws Exception {
        Map<String, String> m = new HashMap<>();
        if (raw == null) return m;
        for (String kv : raw.split("&")) {
            int i = kv.indexOf('=');
            if (i <= 0) continue;
            m.put(URLDecoder.decode(kv.substring(0, i), "UTF-8"), URLDecoder.decode(kv.substring(i + 1), "UTF-8"));
        }
        return m;
    }
}
