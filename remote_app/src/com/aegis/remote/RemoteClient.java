package com.aegis.remote;

import android.content.Context;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.os.Handler;
import android.os.Looper;

import org.json.JSONObject;

import java.io.BufferedReader;
import java.io.BufferedWriter;
import java.io.InputStreamReader;
import java.io.OutputStreamWriter;
import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.ScheduledExecutorService;
import java.util.concurrent.TimeUnit;
import java.net.SocketTimeoutException;

/** Cliente TCP bidireccional persistente para comunicarse con RemoteControlService de Aegis OS. */
public final class RemoteClient {

    public interface Callback {
        void onConnected(String host, int port);
        void onError(String message);
        /** Final: no se pudo seguir (lo cerro el usuario, o fallaron todos los intentos de reconectar). */
        void onDisconnected();
        void onConsoleChanged(String systemKey);
        /** Se corto la conexion y se esta probando otra vez (intento 1, 2, ...). noNetwork: el celular no tiene red. */
        void onReconnecting(int attempt, boolean noNetwork);
        /** Volvio a conectar; playerSlot es el numero de jugador (el mismo de antes si estaba libre). */
        void onReconnected(int playerSlot);
        /** La TV usa un protocolo mas nuevo que esta app: apkUrl es el enlace para bajar la version nueva. */
        default void onUpdateRequired(String apkUrl) {
        }
        /** Llego la lista real de apps de la TV (respuesta a sendApps): cada item es {id, nombre}. */
        default void onApps(java.util.List<String[]> apps) {
        }
    }

    private static final int MAX_RECONNECT = ReconnectPolicy.MAX_ATTEMPTS;

    private static final RemoteClient INSTANCE = new RemoteClient();

    private final Handler uiHandler = new Handler(Looper.getMainLooper());
    private final Object writeLock = new Object();
    private final MouseAccumulator mouse = new MouseAccumulator();

    /** Version del protocolo que esta app entiende (campo "version" de auth). */
    private static final int SUPPORTED_PROTOCOL = Protocol.SUPPORTED;
    /** Tiempo en segundo plano antes de cerrar la conexion. */
    private static final long BACKGROUND_DROP_MS = 30000L;

    private volatile ExecutorService ioPool;
    private volatile ExecutorService udpPool;
    private volatile Socket socket;
    private volatile BufferedWriter writer;
    private volatile DatagramSocket udpSock;
    private volatile InetAddress udpAddr;
    private volatile boolean connected = false;
    private volatile String currentHost = "";
    private volatile int currentPort = 8766;
    private volatile String currentPin = "";
    private volatile int serverVersion = 0;
    private volatile String serverApkUrl = "";
    private volatile int serverHttpPort = 0;
    /** B-6: el ultimo corte fue por error de red (no por pedido del usuario ni de segundo plano). */
    private volatile boolean lostByError = false;
    private volatile boolean hbPaused = false;
    private volatile boolean bgDropped = false;
    private volatile String activeConsole = "tv";
    private volatile int playerSlot = 0;
    private volatile Callback listener;
    private volatile ScheduledExecutorService heartbeat;
    private volatile boolean userClosed = true;
    private volatile boolean reconnecting = false;
    private int reconnectAttempt = 0;
    private volatile int sessionGen = 0;
    private Context appCtx;

    private RemoteClient() {
    }

    public static RemoteClient getInstance() {
        return INSTANCE;
    }

    public void setCallback(Callback cb) {
        this.listener = cb;
    }

    /** Quita el callback solo si sigue siendo de quien lo pide (evita retener la pantalla y pisar la nueva). */
    public void releaseCallback(Callback owner) {
        if (listener == owner) listener = null;
    }

    /** Version del protocolo que declaro la TV al autenticar (0 si no la mando). */
    public int getServerVersion() {
        return serverVersion;
    }

    /** Enlace al APK de la TV (para el aviso "Actualiza la app"); vacio si no se conoce el equipo. */
    public String getUpdateUrl() {
        return Protocol.apkUrl(currentHost, serverHttpPort, serverApkUrl);
    }

    /** Texto para mensajes que nacen fuera de una pantalla: usa el contexto de la app. */
    private String str(int id, Object... args) {
        Context c = appCtx;
        if (c == null) return "";
        return args.length == 0 ? c.getString(id) : c.getString(id, args);
    }

    /** true si la TV declaro un protocolo mas nuevo que el soportado. */
    public boolean isUpdateRequired() {
        return Protocol.needsUpdate(serverVersion);
    }

    public boolean isConnected() {
        return connected;
    }

    public String getEndpointLabel() {
        return currentHost + ":" + currentPort;
    }

    public String getHostOnly() {
        return currentHost;
    }

    /** PIN con el que se conecto (para entrar en la web de la TV al enviar archivos). */
    public String getPin() {
        return currentPin;
    }

    public String getActiveConsole() {
        return activeConsole;
    }

    /** Slot de jugador asignado por Aegis OS (1..4), 0 si no hay mando libre. */
    public int getPlayerSlot() {
        return playerSlot;
    }

    /** Para saber si el celular tiene red cuando se corta la conexion (mensaje "Sin Wi-Fi"). */
    public void setAppContext(Context ctx) {
        if (ctx != null) appCtx = ctx.getApplicationContext();
    }

    /** true mientras intenta volver a conectar solo, despues de un corte. */
    public boolean isReconnecting() {
        return reconnecting;
    }

    public void connect(final String host, final int port, final String pin) {
        disconnect();
        userClosed = false;
        bgDropped = false;
        hbPaused = false;
        FileSender.clearSession();
        reconnectAttempt = 0;
        startSession(host, port, pin, 0, false);
    }

    private static final int FAIL_NET = 0;
    private static final int FAIL_PIN = 1;
    private static final int FAIL_LOCKED = 2;

    /**
     * Abre una sesion. Al volver a conectar pide el mismo numero de jugador ("player") para no cambiar de mando.
     * Despues del PIN, el celular manda "ping" cada 4 s y Aegis responde "pong": si pasan 12 s sin nada, la
     * conexion se da por cortada (por ejemplo, el Wi-Fi se apago) y empieza a reconectar.
     */
    private void startSession(final String host, final int port, final String pin, final int preferredSlot, final boolean isReconnect) {
        final ExecutorService pool = Executors.newSingleThreadExecutor();
        final int gen;
        synchronized (this) {
            gen = ++sessionGen;
            ioPool = pool;
        }
        pool.execute(() -> {
            Socket s = null;
            try {
                s = new Socket();
                s.connect(new InetSocketAddress(host, port), 4500);
                s.setTcpNoDelay(true);
                BufferedWriter bw = new BufferedWriter(new OutputStreamWriter(s.getOutputStream(), StandardCharsets.UTF_8));
                final BufferedReader br = new BufferedReader(new InputStreamReader(s.getInputStream(), StandardCharsets.UTF_8));

                JSONObject auth = new JSONObject();
                auth.put("cmd", "auth");
                auth.put("pin", pin);
                if (preferredSlot > 0) auth.put("player", preferredSlot);
                bw.write(auth.toString());
                bw.write('\n');
                bw.flush();

                s.setSoTimeout(4000);
                String respLine = br.readLine();
                if (respLine == null) {
                    s.close();
                    fail(pool, gen, isReconnect, str(R.string.err_no_response), FAIL_NET);
                    return;
                }
                JSONObject resp = new JSONObject(respLine);
                if (!resp.optBoolean("ok", false)) {
                    s.close();
                    String err = resp.optString("error", "");
                    if ("too_many_attempts".equals(err)) {
                        fail(pool, gen, isReconnect, str(R.string.err_too_many_pin), FAIL_LOCKED);
                    } else if (err.isEmpty() || "invalid_pin".equals(err)) {
                        fail(pool, gen, isReconnect, str(R.string.err_bad_pin), FAIL_PIN);
                    } else {
                        fail(pool, gen, isReconnect, str(R.string.err_rejected, err), FAIL_NET);
                    }
                    return;
                }
                // DNS y socket UDP fuera del candado: un nombre lento no debe congelar disconnect() ni la pantalla.
                InetAddress ua = null;
                DatagramSocket us = null;
                try {
                    ua = InetAddress.getByName(host);
                    us = new DatagramSocket();
                } catch (Throwable ignored) {
                    if (us != null) us.close();
                    ua = null;
                    us = null;
                }
                synchronized (this) {
                    if (gen != sessionGen || userClosed) {
                        if (us != null) us.close();
                        s.close();
                        if (ioPool == pool) ioPool = null;
                        pool.shutdown();
                        return;
                    }
                    currentHost = host;
                    currentPort = port;
                    currentPin = pin != null ? pin : "";
                    if (!isReconnect) activeConsole = "tv";
                    playerSlot = resp.optInt("player", 1);
                    serverVersion = Protocol.versionOf(resp.optInt("version", 0), resp.optInt("protocol_version", 0));
                    serverApkUrl = resp.optString("apk_url", "");
                    serverHttpPort = resp.optInt("http_port", resp.optInt("http", 0));
                    lostByError = false;
                    mouse.reset();
                    resetLatest();
                    if (ua != null && us != null) {
                        udpAddr = ua;
                        udpSock = us;
                        udpPool = Executors.newSingleThreadExecutor();
                    } else {
                        udpSock = null;
                        udpAddr = null;
                        udpPool = null;
                    }
                    s.setSoTimeout(12000);
                    socket = s;
                    writer = bw;
                    connected = true;
                    reconnecting = false;
                    reconnectAttempt = 0;
                    ScheduledExecutorService beat = Executors.newSingleThreadScheduledExecutor();
                    heartbeat = beat;
                    beat.scheduleAtFixedRate(() -> {
                        if (!hbPaused) writeDirect(gen, o -> o.put("cmd", "ping"));
                    }, 4, 4, TimeUnit.SECONDS);
                }
                if (isReconnect) {
                    postReconnected(playerSlot);
                } else {
                    postConnected(host, port);
                }
                if (Protocol.needsUpdate(serverVersion)) {
                    postUpdateRequired(getUpdateUrl());
                }

                Thread reader = new Thread(() -> {
                    try {
                        // Lector propio: BufferedReader.readLine pierde lo leido si hay timeout a mitad de linea.
                        // Con read() un timeout no consume nada, y el StringBuilder conserva la linea parcial.
                        StringBuilder sb = new StringBuilder();
                        String rxLine;
                        while (connected) {
                            int ch;
                            try {
                                ch = br.read();
                            } catch (SocketTimeoutException te) {
                                // En segundo plano no hay latido: el silencio es normal.
                                if (hbPaused) continue;
                                throw te;
                            }
                            if (ch < 0) break;
                            if (ch != '\n') {
                                if (sb.length() < 65536) sb.append((char) ch);
                                continue;
                            }
                            rxLine = sb.toString().trim();
                            sb.setLength(0);
                            if (rxLine.isEmpty()) continue;
                            try {
                                JSONObject ev = new JSONObject(rxLine);
                                if ("console".equals(ev.optString("event"))) {
                                    String sys = ev.optString("system", "tv");
                                    activeConsole = sys;
                                    postConsoleChanged(sys);
                                }
                                if ("apps".equals(ev.optString("event"))) {
                                    postApps(parseApps(ev.optJSONArray("apps")));
                                }
                                // El status de la TV (o un evento "status") trae protocol_version y apk_url dentro de "remote".
                                JSONObject rem = ev.optJSONObject("remote");
                                if (rem == null && "status".equals(ev.optString("event"))) rem = ev;
                                if (rem != null) noteStatus(rem);
                            } catch (Throwable ignored) {
                            }
                        }
                    } catch (Throwable ignored) {
                    } finally {
                        connectionLost(gen);
                    }
                }, "aegis-remote-rx");
                reader.setDaemon(true);
                reader.start();
            } catch (Throwable ex) {
                try {
                    if (s != null) s.close();
                } catch (Throwable ignored) {
                }
                fail(pool, gen, isReconnect, str(R.string.err_connect_failed, String.valueOf(ex.getMessage())), FAIL_NET);
            }
        });
    }

    /** Un intento fallo: apaga el pool de ese intento y avisa (si la sesion sigue vigente). */
    private void fail(ExecutorService pool, int gen, boolean isReconnect, String msg, int kind) {
        boolean stale;
        synchronized (this) {
            if (ioPool == pool) ioPool = null;
            stale = gen != sessionGen || userClosed;
        }
        pool.shutdown();
        if (stale) return;
        sessionFailed(isReconnect, msg, kind);
    }

    /** Un intento fallo. Al reconectar se prueba otra vez; con un PIN que ya no vale se deja de intentar. */
    private void sessionFailed(boolean isReconnect, String msg, int kind) {
        if (!isReconnect) {
            postError(msg);
            return;
        }
        if (kind == FAIL_PIN) {
            synchronized (this) {
                reconnecting = false;
            }
            postError(str(R.string.err_pin_changed));
            postDisconnected();
            return;
        }
        // Red caida o bloqueo temporal por intentos: se sigue probando.
        scheduleReconnect();
    }

    /** La conexion se corto sin que el usuario la cerrara: cerrar lo que queda y empezar a reconectar. */
    private void connectionLost(int gen) {
        synchronized (this) {
            if (gen != sessionGen || !connected) return;
            closeTransport();
            if (userClosed || currentHost.isEmpty()) {
                postDisconnected();
                return;
            }
            reconnectAttempt = 0;
            reconnecting = true;
            lostByError = true;
        }
        postLost();
        scheduleReconnect();
    }

    private void scheduleReconnect() {
        final int attempt;
        synchronized (this) {
            if (userClosed) return;
            attempt = ++reconnectAttempt;
            if (attempt > MAX_RECONNECT) {
                reconnecting = false;
                postDisconnected();
                return;
            }
            reconnecting = true;
        }
        postReconnecting(attempt, !hasNetwork());
        // B-6: tras un corte por error, el primer intento espera 3 s (la TV aun tiene el puesto ocupado).
        long delay = ReconnectPolicy.delayMs(attempt, lostByError);
        uiHandler.postDelayed(reconnectTask, delay);
    }

    private final Runnable reconnectTask = () -> {
        if (userClosed || connected) return;
        startSession(currentHost, currentPort, currentPin, playerSlot, true);
    };

    /** B-3: getActiveNetworkInfo esta obsoleto; se usa la red activa y sus capacidades (API 23+). */
    private boolean hasNetwork() {
        if (appCtx == null) return true;
        try {
            ConnectivityManager cm = (ConnectivityManager) appCtx.getSystemService(Context.CONNECTIVITY_SERVICE);
            if (cm == null) return true;
            Network n = cm.getActiveNetwork();
            if (n == null) return false;
            NetworkCapabilities caps = cm.getNetworkCapabilities(n);
            return caps != null && (caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)
                    || caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)
                    || caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET));
        } catch (Throwable ignored) {
            return true;
        }
    }

    public void sendKey(final int keyCode) {
        sendJson(b -> b.put("cmd", "key").put("code", keyCode));
    }

    public void sendText(final String text) {
        if (text == null || text.isEmpty()) return;
        sendJson(b -> b.put("cmd", "text").put("value", text));
    }

    public void sendTextLive(final String op, final String value) {
        sendJson(b -> {
            b.put("cmd", "text_live");
            b.put("op", op);
            if (value != null && !value.isEmpty()) {
                b.put("value", value);
            }
        });
    }

    public void sendMouseMove(final int dx, final int dy) {
        if (!connected || (ioPool == null && udpPool == null) || (dx == 0 && dy == 0)) return;
        if (mouse.add(dx, dy)) {
            ExecutorService pool = (udpPool != null && udpSock != null && udpAddr != null) ? udpPool : ioPool;
            if (pool == null) {
                mouse.cancelQueued();
                return;
            }
            final int gen = sessionGen;
            try {
                pool.execute(() -> {
                int[] mv = mouse.take();
                if (!connected || mv == null) return;
                final int cx = mv[0];
                final int cy = mv[1];
                if (udpSock != null && udpAddr != null) {
                    try {
                        byte[] payload = ("AGMV:" + currentPin + ":" + cx + ":" + cy).getBytes(StandardCharsets.UTF_8);
                        DatagramPacket pkt = new DatagramPacket(payload, payload.length, udpAddr, 8767);
                        udpSock.send(pkt);
                        return;
                    } catch (Throwable ignored) {
                    }
                }
                if (writer == null) return;
                writeDirect(gen, b -> {
                    b.put("cmd", "mouse_move");
                    b.put("dx", cx);
                    b.put("dy", cy);
                });
                });
            } catch (Throwable ex) {
                // El pool se cerro (corte de red): no dejar la bandera puesta.
                mouse.cancelQueued();
            }
        }
    }

    /**
     * Se apago el giroscopio: tira los movimientos que aun no salieron y avisa a la TV para que esconda el cursor.
     * Una TV con aplicacion vieja no conoce el comando y lo ignora.
     */
    public void sendMouseHide() {
        mouse.reset();
        sendJson(b -> b.put("cmd", "mouse_hide"));
    }

    public void sendMouseClick(final int btn) {
        sendJson(b -> b.put("cmd", "mouse_btn").put("btn", btn).put("click", true));
    }

    public void sendMouseBtn(final int btn, final boolean down) {
        sendJson(b -> b.put("cmd", "mouse_btn").put("btn", btn).put("down", down));
    }

    public void sendMouseWheel(final int dy) {
        if (dy == 0) return;
        sendJson(b -> b.put("cmd", "mouse_wheel").put("dy", dy));
    }

    public void sendPadBtn(final int code, final boolean down) {
        sendJson(b -> b.put("cmd", "pad_btn").put("code", code).put("down", down));
    }

    /** Un mensaje "ultimo valor gana": si hay uno en cola solo se actualiza el valor, sin cola infinita. */
    private final class Latest {
        final String cmd;
        final String k1;
        final String k2;
        final LatestValue slot = new LatestValue();

        Latest(String cmd, String k1, String k2) {
            this.cmd = cmd;
            this.k1 = k1;
            this.k2 = k2;
        }

        void send(int a, int b) {
            ExecutorService pool = ioPool;
            if (!connected || pool == null) return;
            if (!slot.offer(a, b)) return;
            final int gen = sessionGen;
            try {
                pool.execute(() -> {
                    final int[] v = slot.take();
                    writeDirect(gen, o -> o.put("cmd", cmd).put(k1, v[0]).put(k2, v[1]));
                });
            } catch (Throwable ex) {
                slot.reset();
            }
        }
    }

    private final Latest latestHat = new Latest("pad_hat", "hx", "hy");
    private final Latest latestAxis = new Latest("pad_axis", "x", "y");
    private final Latest latestAxis2 = new Latest("pad_axis2", "x", "y");

    private void resetLatest() {
        latestHat.slot.reset();
        latestAxis.slot.reset();
        latestAxis2.slot.reset();
    }

    public void sendPadHat(final int hx, final int hy) {
        latestHat.send(hx, hy);
    }

    public void sendPadAxis(final int x, final int y) {
        latestAxis.send(x, y);
    }

    /** Stick derecho (ABS_RX / ABS_RY). */
    public void sendPadAxis2(final int x, final int y) {
        latestAxis2.send(x, y);
    }

    public void sendMedia(final String action) {
        sendJson(b -> b.put("cmd", "media").put("action", action));
    }

    public void sendDock(final String op) {
        sendJson(b -> b.put("cmd", "dock").put("op", op));
    }

    public void sendLaunch(final String pkg) {
        sendJson(b -> b.put("cmd", "launch").put("pkg", pkg));
    }

    /** Pide la lista de apps de la TV. La respuesta llega a Callback.onApps. Una TV vieja no responde: la lista queda vacia. */
    public void sendApps() {
        sendJson(b -> b.put("cmd", "apps"));
    }

    public void sendMode(final String mode) {
        sendJson(b -> b.put("cmd", "mode").put("value", mode));
    }

    /** Comando de RetroArch (por ejemplo SAVE_STATE). Aegis OS solo acepta los de su lista permitida. */
    public void sendRetro(final String action) {
        sendJson(b -> b.put("cmd", "retro").put("action", action));
    }

    /** Atajo del navegador o del reproductor de video (por ejemplo back, zoom_in, video_play). */
    public void sendBrowser(final String action) {
        sendJson(b -> b.put("cmd", "browser").put("action", action));
    }

    /** Cierre pedido por el usuario: no se reconecta. No bloquea: el socket se cierra en otro hilo. */
    public void disconnect() {
        boolean was;
        synchronized (this) {
            userClosed = true;
            bgDropped = false;
            lostByError = false;
            uiHandler.removeCallbacks(reconnectTask);
            uiHandler.removeCallbacks(bgDropTask);
            was = connected || reconnecting;
            reconnecting = false;
            sessionGen++;
            closeTransport();
        }
        if (was) {
            postDisconnected();
        }
    }

    // ---- Segundo plano: sin latido, y tras ~30 s se cierra la conexion; al volver se reconecta ----

    private final Runnable bgDropTask = () -> {
        synchronized (this) {
            if (!hbPaused || !(connected || reconnecting)) return;
            userClosed = true;
            bgDropped = true;
            reconnecting = false;
            uiHandler.removeCallbacks(reconnectTask);
            sessionGen++;
            closeTransport();
        }
    };

    /** La pantalla del mando paso a segundo plano: parar el latido y programar el cierre. */
    public void onAppBackground() {
        hbPaused = true;
        uiHandler.removeCallbacks(bgDropTask);
        uiHandler.postDelayed(bgDropTask, BACKGROUND_DROP_MS);
    }

    /** Volvio al primer plano. true si hay sesion (activa, reconectando o recuperada); false si no hay nada que mostrar. */
    public boolean onAppForeground() {
        hbPaused = false;
        uiHandler.removeCallbacks(bgDropTask);
        synchronized (this) {
            if (connected) {
                // Sondeo inmediato: si el enlace murio, el lector lo detecta en vez de esperar al siguiente latido.
                final ScheduledExecutorService hb = heartbeat;
                final int gen = sessionGen;
                if (hb != null) {
                    try {
                        hb.execute(() -> writeDirect(gen, o -> o.put("cmd", "ping")));
                    } catch (Throwable ignored) {
                    }
                }
                return true;
            }
            if (bgDropped && !currentHost.isEmpty()) {
                bgDropped = false;
                userClosed = false;
                lostByError = false;
                reconnectAttempt = 0;
                reconnecting = true;
                startSession(currentHost, currentPort, currentPin, playerSlot, true);
                return true;
            }
            return reconnecting;
        }
    }

    /** Hay sesion que mostrar: conectada, reconectando o cerrada solo por estar en segundo plano. */
    public boolean canResume() {
        return connected || reconnecting || bgDropped;
    }

    /** Detacha todo y cierra los sockets en otro hilo (socket primero), sin tomar writeLock. */
    private void closeTransport() {
        connected = false;
        ScheduledExecutorService hb = heartbeat;
        heartbeat = null;
        if (hb != null) hb.shutdownNow();
        final Socket s = socket;
        socket = null;
        writer = null; // no se llama writer.close(): hace flush y puede bloquearse
        final DatagramSocket u = udpSock;
        udpSock = null;
        udpAddr = null;
        ExecutorService up = udpPool;
        udpPool = null;
        if (up != null) up.shutdownNow();
        ExecutorService ip = ioPool;
        ioPool = null;
        if (ip != null) ip.shutdownNow();
        resetLatest();
        if (s != null || u != null) {
            Thread t = new Thread(() -> {
                try {
                    if (s != null) s.close(); // despierta al lector y a un escritor bloqueado
                } catch (Throwable ignored) {
                }
                try {
                    if (u != null) u.close();
                } catch (Throwable ignored) {
                }
            }, "aegis-remote-close");
            t.setDaemon(true);
            t.start();
        }
    }

    private interface JsonBuilder {
        void fill(JSONObject obj) throws Exception;
    }

    private void sendJson(final JsonBuilder jb) {
        ExecutorService pool = ioPool;
        if (!connected || pool == null) return;
        final int gen = sessionGen;
        try {
            pool.execute(() -> writeDirect(gen, jb));
        } catch (Throwable ignored) {
        }
    }

    /** gen = sesion para la que se encolo el mensaje: una tarea vieja no escribe ni cierra la sesion nueva. */
    private void writeDirect(final int gen, final JsonBuilder jb) {
        final String line;
        try {
            JSONObject obj = new JSONObject();
            jb.fill(obj);
            line = obj.toString();
        } catch (Throwable ex) {
            return; // error al armar el mensaje (no de red): la conexion sigue sana
        }
        if (gen != sessionGen) return;
        try {
            synchronized (writeLock) {
                if (writer == null) return;
                writer.write(line);
                writer.write('\n');
                writer.flush();
            }
        } catch (Throwable ex) {
            connectionLost(gen);
        }
    }

    private void postConnected(final String host, final int port) {
        uiHandler.post(() -> {
            if (listener != null) listener.onConnected(host, port);
        });
    }

    private void postError(final String msg) {
        uiHandler.post(() -> {
            if (listener != null) listener.onError(msg);
        });
    }

    private void postDisconnected() {
        uiHandler.post(() -> {
            if (listener != null) listener.onDisconnected();
        });
    }

    private void postLost() {
        uiHandler.post(() -> {
            if (listener != null) listener.onReconnecting(0, !hasNetwork());
        });
    }

    private void postReconnecting(final int attempt, final boolean noNetwork) {
        uiHandler.post(() -> {
            if (listener != null) listener.onReconnecting(attempt, noNetwork);
        });
    }

    private void postReconnected(final int slot) {
        uiHandler.post(() -> {
            if (listener != null) listener.onReconnected(slot);
        });
    }

    /** Lee protocol_version y apk_url de un status (o de "remote" dentro de un status). */
    private void noteStatus(JSONObject rem) {
        int v = Protocol.versionOf(serverVersion, rem.optInt("protocol_version", 0));
        String apk = rem.optString("apk_url", "");
        if (!apk.isEmpty()) serverApkUrl = apk;
        int hp = rem.optInt("http_port", 0);
        if (hp > 0) serverHttpPort = hp;
        boolean was = Protocol.needsUpdate(serverVersion);
        serverVersion = v;
        if (!was && Protocol.needsUpdate(v)) postUpdateRequired(getUpdateUrl());
    }

    private void postUpdateRequired(final String url) {
        uiHandler.post(() -> {
            if (listener != null) listener.onUpdateRequired(url);
        });
    }

    private static java.util.List<String[]> parseApps(org.json.JSONArray arr) {
        java.util.List<String[]> out = new java.util.ArrayList<>();
        if (arr == null) return out;
        for (int i = 0; i < arr.length() && out.size() < 60; i++) {
            org.json.JSONObject o = arr.optJSONObject(i);
            if (o == null) continue;
            String id = o.optString("id", "");
            String name = Protocol.cleanAppName(o.optString("name", ""));
            if (Protocol.validAppId(id) && !name.isEmpty()) out.add(new String[]{id, name});
        }
        return out;
    }

    private void postApps(final java.util.List<String[]> apps) {
        uiHandler.post(() -> {
            if (listener != null) listener.onApps(apps);
        });
    }

    private void postConsoleChanged(final String systemKey) {
        uiHandler.post(() -> {
            if (listener != null) listener.onConsoleChanged(systemKey);
        });
    }
}
