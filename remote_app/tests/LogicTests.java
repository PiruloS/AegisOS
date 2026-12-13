package com.aegis.remote;

/** Pruebas sin Android ni JUnit: se corren con run_tests.ps1. Falla con codigo 1 si algo no cumple. */
public final class LogicTests {
    static int fails = 0, n = 0;

    static void check(boolean ok, String what) {
        n++;
        if (!ok) { fails++; System.out.println("FALLO: " + what); }
    }

    static double lum(int c) {
        double[] v = {(c >> 16 & 255) / 255.0, (c >> 8 & 255) / 255.0, (c & 255) / 255.0};
        for (int i = 0; i < 3; i++) v[i] = v[i] <= 0.03928 ? v[i] / 12.92 : Math.pow((v[i] + 0.055) / 1.055, 2.4);
        return 0.2126 * v[0] + 0.7152 * v[1] + 0.0722 * v[2];
    }

    static double contrast(int a, int b) {
        double x = lum(a), y = lum(b);
        return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
    }

    public static void main(String[] a) {
        // Protocolo
        check(!Protocol.needsUpdate(3), "v3 soportada");
        check(Protocol.needsUpdate(4), "v4 pide actualizar");
        check(Protocol.versionOf(0, 5) == 5 && Protocol.versionOf(3, 0) == 3 && Protocol.versionOf(-1, -1) == 0, "versionOf");
        check(Protocol.apkUrl("10.0.0.5", 8765, "").equals("http://10.0.0.5:8765/AegisRemote.apk"), "apkUrl armada");
        check(Protocol.apkUrl("10.0.0.5", 0, null).equals("http://10.0.0.5:8765/AegisRemote.apk"), "apkUrl puerto por defecto");
        check(Protocol.apkUrl("10.0.0.5", 9000, "http://10.0.0.5:9000/AegisRemote.apk").equals("http://10.0.0.5:9000/AegisRemote.apk"), "apk_url del status");
        check(Protocol.apkUrl("10.0.0.5", 8765, "javascript:x").equals("http://10.0.0.5:8765/AegisRemote.apk"), "apk_url raro se ignora");
        check(Protocol.apkUrl("", 8765, "").isEmpty(), "sin host no hay enlace");

        // Reconexion
        check(ReconnectPolicy.delayMs(1, true) == 3000, "B-6 primer intento tras corte = 3 s");
        check(ReconnectPolicy.delayMs(1, false) == 1000, "primer intento normal = 1 s");
        check(ReconnectPolicy.delayMs(2, true) == 2000 && ReconnectPolicy.delayMs(3, true) == 4000, "2 y 4 s");
        check(ReconnectPolicy.delayMs(4, false) == 8000 && ReconnectPolicy.delayMs(12, true) == 8000, "tope 8 s");
        long tot = 0;
        for (int i = 1; i <= ReconnectPolicy.MAX_ATTEMPTS; i++) tot += ReconnectPolicy.delayMs(i, true);
        check(tot > 60000 && tot < 100000, "total unos 80 s: " + tot);

        // Descubrimiento
        DiscoveryRules.Accepted r = DiscoveryRules.accept("aegis_remote", 8766, "1234", "192.168.1.9");
        check(r != null && r.host.equals("192.168.1.9") && r.port == 8766 && r.pin.equals("1234"), "respuesta buena");
        check(DiscoveryRules.accept("otra", 8766, "", "192.168.1.9") == null, "app incorrecta");
        check(DiscoveryRules.accept("aegis_remote", -1, "", "192.168.1.9") == null, "sin puerto");
        check(DiscoveryRules.accept("aegis_remote", 70000, "", "192.168.1.9") == null, "puerto fuera de rango");
        check(DiscoveryRules.accept("aegis_remote", 8766, "", "127.0.0.1") == null, "loopback");
        check(DiscoveryRules.accept("aegis_remote", 8766, "", null) == null, "sin origen");
        check(DiscoveryRules.accept("aegis_remote", 8766, "12ab", "192.168.1.9").pin.isEmpty(), "pin falso se descarta");
        check(DiscoveryRules.accept("aegis_remote", 8766, "123456", "192.168.1.9").pin.isEmpty(), "pin largo se descarta");

        // Enlace de emparejar
        PairLink p = PairLink.parse("aegisremote://pair?host=192.168.1.50&port=8800&pin=0420");
        check(p != null && p.host.equals("192.168.1.50") && p.port == 8800 && p.pin.equals("0420"), "esquema propio");
        p = PairLink.parse("http://192.168.1.50:8765/pair?pin=1234");
        check(p != null && p.host.equals("192.168.1.50") && p.port == 8766 && p.pin.equals("1234"), "http, puerto por defecto");
        p = PairLink.parse("http://tv.local:8765/pair?pin=1234&tcp_port=9001");
        check(PairLink.parse("http://tv.local:8765/pair?pin=1234&tcp_port=9001") == null, "G-1 nombres .local ya no");
        p = PairLink.parse("http://10.1.2.3:8765/pair?pin=1234&tcp_port=9001");
        check(p != null && p.host.equals("10.1.2.3") && p.port == 9001, "http con tcp_port");
        // G-1: solo IPv4 privada
        String[] bad = {"8.8.8.8", "evil.example.com", "localhost", "127.0.0.1", "0.0.0.0", "172.32.0.1", "172.15.0.1",
            "192.169.1.1", "169.253.1.1", "1.2.3", "10.0.0.256", "[::1]", "::1", "fe80::1", "2001:db8::1", "10.0.0.5.6", "010.0.0.0.1", "", "11.0.0.1"};
        for (String h : bad) {
            check(!LanHost.isPrivateIpv4(h), "G-1 rechaza " + h);
            check(PairLink.parse("aegisremote://pair?host=" + h + "&pin=1234") == null, "G-1 enlace rechaza " + h);
        }
        for (String h : new String[]{"10.0.0.5", "172.16.0.1", "172.31.255.255", "192.168.1.50", "169.254.1.1"}) {
            check(LanHost.isPrivateIpv4(h), "G-1 acepta " + h);
            check(PairLink.parse("aegisremote://pair?host=" + h + "&pin=1234") != null, "G-1 enlace acepta " + h);
        }
        check(!LanHost.isPrivateIpv4(null), "G-1 null");
        check(PairLink.parse("aegisremote://pair?host=192.168.1.5&pin=1234&port=0") == null, "puerto 0");
        check(PairLink.parse("aegisremote://pair?host=192.168.1.5&pin=1234&port=65535") != null, "puerto 65535");
        check(PairLink.parse("aegisremote://pair?host=192.168.1.5&pin=12345") == null, "pin de 5");
        check(PairLink.parse("aegisremote://pair?host=192.168.1.5&pin=12a4") == null, "pin con letra");
        // M-1: solo el ultimo host:puerto conectado se autoconecta; descubrimiento solo IPv4 privada
        check(LanHost.isLastConnected("192.168.1.9", 8766, "192.168.1.9", 8766), "M-1 mismo equipo");
        check(!LanHost.isLastConnected("192.168.1.9", 8766, "192.168.1.10", 8766), "M-1 otro host");
        check(!LanHost.isLastConnected("192.168.1.9", 8766, "192.168.1.9", 9000), "M-1 otro puerto");
        check(!LanHost.isLastConnected("", 8766, "", 8766) && !LanHost.isLastConnected(null, 8766, "1.1.1.1", 8766), "M-1 sin ultimo");
        check(DiscoveryRules.accept("aegis_remote", 8766, "", "8.8.8.8") == null, "M-1 discovery publica");
        check(DiscoveryRules.accept("aegis_remote", 8766, "", "0.0.0.0") == null, "M-1 discovery 0.0.0.0");
        check(DiscoveryRules.accept("aegis_remote", 8766, "", "fe80::1") == null, "M-1 discovery IPv6");
        check(DiscoveryRules.accept("aegis_remote", 8766, "", "10.0.0.7") != null, "M-1 discovery 10/8");

        // M-2: apk_url solo de la misma TV y acabada en /AegisRemote.apk
        String own = "http://192.168.1.9:8765/AegisRemote.apk";
        check(Protocol.apkUrl("192.168.1.9", 8765, "http://192.168.1.9:9000/AegisRemote.apk").equals("http://192.168.1.9:9000/AegisRemote.apk"), "M-2 misma TV");
        check(Protocol.apkUrl("192.168.1.9", 8765, "http://evil.com/AegisRemote.apk").equals(own), "M-2 otro host");
        check(Protocol.apkUrl("192.168.1.9", 8765, "http://192.168.1.9:8765/other.apk").equals(own), "M-2 otra ruta");
        check(Protocol.apkUrl("192.168.1.9", 8765, "http://192.168.1.9:8765/x/AegisRemote.apk?a=b").equals("http://192.168.1.9:8765/x/AegisRemote.apk?a=b"), "M-2 ruta termina bien");
        check(Protocol.apkUrl("192.168.1.9", 8765, "http://192.168.1.9@evil.com/AegisRemote.apk").equals(own), "M-2 userinfo");
        check(Protocol.apkUrl("192.168.1.9", 8765, "ftp://192.168.1.9/AegisRemote.apk").equals(own), "M-2 esquema");
        // M-3: el aviso depende de "version" en auth (no hace falta status)
        check(Protocol.needsUpdate(Protocol.versionOf(4, 0)), "M-3 auth con version 4 avisa");
        check(!Protocol.needsUpdate(Protocol.versionOf(3, 0)), "M-3 auth con version 3 no avisa");
        check(Protocol.needsUpdate(Protocol.versionOf(3, 5)), "M-3 protocol_version 5 avisa");
        // M-4: PinFormat
        check(PinFormat.isValidPin("0420") && !PinFormat.isValidPin("420") && !PinFormat.isValidPin("12345")
                && !PinFormat.isValidPin("12a4") && !PinFormat.isValidPin(null) && !PinFormat.isValidPin(""), "M-4 formato");
        check(PinFormat.shouldDeleteOn(new java.security.UnrecoverableKeyException("x")), "M-4 UnrecoverableKey borra");
        check(PinFormat.shouldDeleteOn(new javax.crypto.AEADBadTagException("x")), "M-4 AEADBadTag borra");
        check(PinFormat.shouldDeleteOn(new RuntimeException(new javax.crypto.AEADBadTagException("x"))), "M-4 causa borra");
        class KeyPermanentlyInvalidatedException extends Exception { }
        check(PinFormat.shouldDeleteOn(new KeyPermanentlyInvalidatedException()), "M-4 KeyPermanentlyInvalidated borra");
        check(!PinFormat.shouldDeleteOn(new java.security.KeyStoreException("busy")), "M-4 KeyStoreException no borra");
        check(!PinFormat.shouldDeleteOn(new RuntimeException("x")) && !PinFormat.shouldDeleteOn(null), "M-4 otros no borran");
        check(PairLink.parse("http://192.168.1.50/pair") == null, "sin pin");
        check(PairLink.parse("http://192.168.1.50/pair?pin=12") == null, "pin corto");
        check(PairLink.parse("ftp://192.168.1.50/?pin=1234") == null, "esquema no admitido");
        check(PairLink.parse("aegisremote://pair?pin=1234") == null, "sin host");
        check(PairLink.parse("aegisremote://pair?host=a b&pin=1234") == null, "host con espacio");
        check(PairLink.parse("aegisremote://pair?host=1.2.3.4&port=99999&pin=1234") == null, "puerto fuera de rango");
        check(PairLink.parse(null) == null && PairLink.parse("") == null, "vacio");

        // Cola "ultimo valor gana"
        LatestValue l = new LatestValue();
        check(l.offer(1, -2), "primer valor encola");
        check(!l.offer(5, -7), "segundo valor no encola de nuevo");
        int[] v = l.take();
        check(v[0] == 5 && v[1] == -7, "gana el ultimo (con negativos)");
        check(l.offer(0, 0), "tras take se puede encolar");
        l.reset();
        check(!l.isQueued(), "reset");

        // Raton
        MouseAccumulator m = new MouseAccumulator();
        check(m.add(3, 4), "raton: primero encola");
        check(!m.add(2, -10), "raton: segundo suma");
        int[] t = m.take();
        check(t[0] == 5 && t[1] == -6, "raton suma");
        check(m.take() == null, "raton sin nada");
        m.add(900, -900);
        t = m.take();
        check(t[0] == 400 && t[1] == -400, "raton tope 400");
        m.add(1, 1); m.cancelQueued();
        check(m.add(1, 1), "cancelQueued permite encolar");

        // Wake-on-LAN
        byte[] mac = Wol.parseMac("AA:bb:cc:01:02:03");
        check(mac != null && mac.length == 6 && (mac[0] & 0xFF) == 0xAA && mac[5] == 3, "mac valida");
        check(Wol.parseMac("aa-bb-cc-01-02-03") != null, "mac con guiones");
        check(Wol.parseMac("") == null && Wol.parseMac(null) == null, "mac vacia/null");
        check(Wol.parseMac("aa:bb:cc:01:02") == null, "mac corta");
        check(Wol.parseMac("aa:bb:cc:01:02:0g") == null, "mac con letra mala");
        check(Wol.parseMac("aa:bb:cc:01:02:03:04") == null, "mac larga");
        check(Wol.parseMac("00:00:00:00:00:00") == null, "mac todo ceros");
        check(Wol.parseMac("ff:ff:ff:ff:ff:ff") == null, "mac broadcast");
        check(Wol.normalizeMac(" AA:BB:CC:01:02:03 ").equals("aa:bb:cc:01:02:03"), "normalizeMac");
        check(Wol.normalizeMac("xx").isEmpty(), "normalizeMac invalida");
        byte[] pk = Wol.magicPacket(mac);
        check(pk != null && pk.length == 102, "paquete 102 bytes");
        boolean ffOk = true, macOk = true;
        for (int i = 0; i < 6; i++) if (pk[i] != (byte) 0xFF) ffOk = false;
        for (int rep = 0; rep < 16; rep++) for (int i = 0; i < 6; i++) if (pk[6 + rep * 6 + i] != mac[i]) macOk = false;
        check(ffOk, "paquete: 6 x FF");
        check(macOk, "paquete: 16 x MAC");
        check(Wol.magicPacket(null) == null && Wol.magicPacket(new byte[5]) == null, "paquete sin mac");
        check("192.168.1.255".equals(Wol.broadcast(new byte[]{(byte) 192, (byte) 168, 1, 42}, 24)), "broadcast /24");
        check("10.0.15.255".equals(Wol.broadcast(new byte[]{10, 0, 3, 7}, 20)), "broadcast /20");
        check("192.168.1.127".equals(Wol.broadcast(new byte[]{(byte) 192, (byte) 168, 1, 5}, 25)), "broadcast /25");
        check(Wol.broadcast(new byte[]{1, 2, 3, 4}, 0) == null && Wol.broadcast(null, 24) == null, "broadcast invalido");

        // Paleta 1.2.3: contraste WCAG >= 4,5 en cada par de texto y fondo
        int[] bgs = {0x12141A, 0x1A1E26};
        int[] fgs = {0xF2F0EB, 0xA8ADB8, 0xE07A5F, 0x6BBF8A, 0xE3B341, 0xD96C6C, 0x6CA6D9};
        for (int bg : bgs) for (int fg : fgs)
            check(contrast(fg, bg) >= 4.5, "contraste " + Integer.toHexString(fg) + " sobre " + Integer.toHexString(bg));
        int[] fills = {0xE07A5F, 0x6CA6D9, 0x6BBF8A, 0xE3B341, 0xA8ADB8};
        for (int f : fills) check(contrast(0x12141A, f) >= 4.5, "texto oscuro sobre " + Integer.toHexString(f));
        // Literales de color en layouts y drawables (0.8.7 M-3): todo color de TEXTO debe dar >= 4,5:1 sobre el fondo
        // mas claro de la paleta (#1A1E26). Un literal fuera de la paleta de texto falla.
        java.io.File resDir = new java.io.File("res");
        java.util.regex.Pattern tp = java.util.regex.Pattern.compile("android:(textColor|textColorHint|textColorLink)=\"#([0-9A-Fa-f]{6,8})\"");
        java.util.regex.Pattern ip = java.util.regex.Pattern.compile("(fillColor|tint)=\"#([0-9A-Fa-f]{6,8})\"");
        int scanned = 0;
        for (String sub : new String[]{"layout", "drawable", "color"}) {
            java.io.File[] files = new java.io.File(resDir, sub).listFiles();
            if (files == null) continue;
            for (java.io.File fil : files) {
                String src;
                try { src = new String(java.nio.file.Files.readAllBytes(fil.toPath()), "UTF-8"); } catch (Exception e) { check(false, "no se pudo leer " + fil); continue; }
                scanned++;
                java.util.regex.Matcher mt = tp.matcher(src);
                while (mt.find()) {
                    String hx = mt.group(2);
                    int col = Integer.parseInt(hx.substring(hx.length() - 6), 16); // ignora el alfa: se mide el peor caso opaco
                    check(contrast(col, 0x1A1E26) >= 4.5, "texto " + mt.group(0) + " en " + fil.getName());
                }
                mt = ip.matcher(src);
                while (mt.find()) {
                    String hx = mt.group(2);
                    if (hx.length() == 8 && hx.startsWith("00")) continue; // transparente
                    int col = Integer.parseInt(hx.substring(hx.length() - 6), 16);
                    if (sub.equals("drawable") && fil.getName().startsWith("ic_")) check(contrast(col, 0x1A1E26) >= 3.0, "icono " + mt.group(0) + " en " + fil.getName()); // iconos: 3:1 (WCAG no-texto)
                }
            }
        }
        check(scanned > 20, "se escanearon los layouts y drawables (" + scanned + ")");

        // Lista de apps de la TV (R4 limpieza): ids y nombres limpios.
        check(Protocol.validAppId("jellyfin") && Protocol.validAppId("app_store") && !Protocol.validAppId("") && !Protocol.validAppId("a b") && !Protocol.validAppId("x;y"), "validAppId");
        check(Protocol.cleanAppName("  Net\u0000flix \n  TV  ").equals("Net flix TV") && Protocol.cleanAppName("A\uFFFDB").equals("A B"), "cleanAppName quita controles y U+FFFD");
        check(Protocol.cleanAppName(null).isEmpty() && Protocol.cleanAppName(new String(new char[90]).replace('\0', 'x')).length() == 40, "cleanAppName limites");

        // Letras rotas y marcas ajenas: ningun texto de la app (src y res) puede tener U+FFFD, mojibake (Ã, â€, Â) ni
        // nombres de apps Android que AegisOS no tiene.
        String[] brands = {"goplus", "gnulat", "golite", "smarttube", "phlox", "tvbro", "tv bro", "xbmc", "kodi"};
        int texts = 0;
        for (String dir : new String[]{"res", "src"}) {
            java.util.List<java.io.File> todo = new java.util.ArrayList<>();
            todo.add(new java.io.File(dir));
            while (!todo.isEmpty()) {
                java.io.File f = todo.remove(todo.size() - 1);
                java.io.File[] kids = f.listFiles();
                if (kids != null) { for (java.io.File k : kids) todo.add(k); continue; }
                if (!(f.getName().endsWith(".xml") || f.getName().endsWith(".java"))) continue;
                String s;
                try { s = new String(java.nio.file.Files.readAllBytes(f.toPath()), "UTF-8"); } catch (Exception e) { check(false, "no se pudo leer " + f); continue; }
                texts++;
                check(!s.matches("(?s).*(\uFFFD|\u00C3[\u0080-\u00BF]|\u00E2\u20AC|\u00C2[\u0080-\u00BF]).*"), "letras rotas en " + f.getPath());
                String low = s.toLowerCase();
                for (String b : brands) check(!low.contains(b), "marca ajena '" + b + "' en " + f.getPath());
            }
        }
        check(texts > 15, "se revisaron los textos (" + texts + ")");

        System.out.println(n + " comprobaciones, " + fails + " fallos");
        System.exit(fails == 0 ? 0 : 1);
    }
}
