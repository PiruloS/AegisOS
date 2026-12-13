package com.aegis.remote;

/** Logica pura (sin Android) sobre la version del protocolo y el enlace para bajar el APK. */
public final class Protocol {
    /** Version del protocolo que esta app entiende. */
    public static final int SUPPORTED = 3;
    public static final int DEFAULT_HTTP_PORT = 8765;
    public static final String APK_PATH = "/AegisRemote.apk";

    private Protocol() {
    }

    /**
     * M-3: hoy la app NO pide "status"; el aviso "Actualiza la app" depende de "version" en la respuesta de auth
     * (la TV manda version:3 ahora; con version 4 o mas salta el aviso). protocol_version/apk_url solo se usan si llegan.
     */
    /** La TV puede decirlo en "version" (auth) o en "protocol_version" (status); vale el mayor. */
    public static int versionOf(int version, int protocolVersion) {
        return Math.max(Math.max(version, 0), Math.max(protocolVersion, 0));
    }

    /** Un id de app de la TV: 1 a 64 letras, numeros, punto, guion o guion bajo. */
    public static boolean validAppId(String id) {
        return id != null && id.matches("[A-Za-z0-9._-]{1,64}");
    }

    /** Nombre de app para mostrar: sin controles, sin espacios de sobra, hasta 40 letras. */
    public static String cleanAppName(String name) {
        if (name == null) return "";
        String n = name.replaceAll("[\\p{Cntrl}\\uFFFD]", " ").replaceAll("\\s+", " ").trim();
        return n.length() > 40 ? n.substring(0, 40).trim() : n;
    }

    public static boolean needsUpdate(int serverVersion) {
        return serverVersion > SUPPORTED;
    }

    /** M-2: apk_url vale solo si es http(s), su host es el de la TV conectada y la ruta termina en /AegisRemote.apk. */
    public static boolean sameTvApk(String host, String url) {
        if (host == null || url == null) return false;
        String u = url.trim();
        if (u.length() >= 300 || u.indexOf(' ') >= 0) return false;
        try {
            java.net.URI x = new java.net.URI(u);
            String sc = x.getScheme();
            if (sc == null || !(sc.equalsIgnoreCase("http") || sc.equalsIgnoreCase("https"))) return false;
            if (x.getUserInfo() != null || x.getHost() == null) return false;
            String p = x.getPath();
            return x.getHost().equalsIgnoreCase(host.trim()) && p != null && p.endsWith(APK_PATH);
        } catch (Exception e) {
            return false;
        }
    }

    /**
     * Enlace al APK de la TV: usa apk_url (de auth o status) solo si es de la misma TV (sameTvApk); si no, lo arma con la IP
     * y el puerto web (8765 si no se conoce).
     */
    public static String apkUrl(String host, int httpPort, String apkUrlFromStatus) {
        if (sameTvApk(host, apkUrlFromStatus)) return apkUrlFromStatus.trim();
        if (host == null || host.trim().isEmpty()) return "";
        int p = (httpPort > 0 && httpPort < 65536) ? httpPort : DEFAULT_HTTP_PORT;
        return "http://" + host.trim() + ":" + p + APK_PATH;
    }
}
