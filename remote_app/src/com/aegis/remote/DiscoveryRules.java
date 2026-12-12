package com.aegis.remote;

/** B-9: que respuestas de descubrimiento UDP se aceptan (logica pura). */
public final class DiscoveryRules {
    public static final class Accepted {
        public final String host;
        public final int port;
        public final String pin;

        Accepted(String host, int port, String pin) {
            this.host = host;
            this.port = port;
            this.pin = pin;
        }
    }

    private DiscoveryRules() {
    }

    /**
     * @param app        campo "app" de la respuesta (debe ser "aegis_remote")
     * @param port       campo "port" (entero 1..65535; -1 si falta o no es entero)
     * @param pin        campo "pin" ("" si falta); solo vale con exactamente 4 digitos
     * @param sourceHost direccion desde la que llego el paquete: es la unica que se usa como host
     * @return null si la respuesta no tiene el formato correcto
     */
    public static Accepted accept(String app, int port, String pin, String sourceHost) {
        if (!"aegis_remote".equals(app)) return null;
        if (port < 1 || port > 65535) return null;
        if (sourceHost == null) return null;
        String h = sourceHost.trim();
        if (!LanHost.isPrivateIpv4(h)) return null; // M-1: solo IPv4 privada
        String p = pin == null ? "" : pin.trim();
        if (!p.matches("[0-9]{4}")) p = "";
        return new Accepted(h, port, p);
    }
}
