package com.aegis.remote;

import android.content.Context;
import android.net.nsd.NsdManager;
import android.net.nsd.NsdServiceInfo;
import android.net.wifi.WifiManager;
import android.os.Handler;
import android.os.Looper;

import org.json.JSONObject;

import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.Inet4Address;
import java.net.InetAddress;
import java.net.InterfaceAddress;
import java.net.NetworkInterface;
import java.net.SocketTimeoutException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/** Autodescubrimiento dual de Aegis OS: UDP LAN broadcast rapido + mDNS NsdManager. */
public final class DiscoveryManager {

    public interface Listener {
        void onDevicesChanged(Map<String, DeviceEndpoint> devices);
    }

    public static final class DeviceEndpoint {
        public final String name;
        public final String host;
        public final int port;
        public final String pin;

        public DeviceEndpoint(String name, String host, int port, String pin) {
            this.name = name;
            this.host = host;
            this.port = port;
            this.pin = pin == null ? "" : pin;
        }
    }

    private static final String SERVICE_TYPE = "_aegisremote._tcp.";
    private static final int DISCOVERY_UDP_PORT = 8767;
    private static final String DISCOVERY_MAGIC = "AEGIS_DISCOVER";

    private final Context appCtx;
    private final NsdManager nsdManager;
    private final Listener listener;
    private final Handler uiHandler = new Handler(Looper.getMainLooper());
    private final Map<String, DeviceEndpoint> found = new LinkedHashMap<>();

    private NsdManager.DiscoveryListener discoveryListener;
    /**
     * M-8: NsdManager solo deja resolver un servicio a la vez (si no, error FAILURE_ALREADY_ACTIVE).
     * Los servicios encontrados se encolan y se resuelven de uno en uno.
     */
    private final ArrayDeque<NsdServiceInfo> resolveQueue = new ArrayDeque<>();
    private boolean resolving = false;
    private int nsdGen = 0;
    /** Identifica la resolucion en curso: un aviso tardio de una ya vencida no cuenta. Se toca con resolveQueue. */
    private int resolveSeq = 0;
    private static final long NSD_RESOLVE_TIMEOUT_MS = 5000L;
    private Runnable resolveTimeout;
    /** nombre de servicio NSD -> clave host:puerto, para quitarlo en onServiceLost. Se toca con found. */
    private final Map<String, String> nsdKeys = new java.util.HashMap<>();
    private static final int NSD_ALREADY_ACTIVE = 3;
    private static final int NSD_MAX_RETRIES = 3;
    private WifiManager.MulticastLock multicastLock;
    private volatile boolean udpRunning = false;
    private Thread udpThread;
    private volatile DatagramSocket udpSocket;
    /** Cada arranque/parada sube la generacion: un hilo viejo ve que ya no es el vigente y termina. */
    private volatile int udpGen = 0;

    public DiscoveryManager(Context ctx, Listener listener) {
        this.appCtx = ctx.getApplicationContext();
        this.nsdManager = (NsdManager) appCtx.getSystemService(Context.NSD_SERVICE);
        this.listener = listener;
    }

    public void start() {
        acquireMulticastLock();
        startNsd();
        startUdpDiscovery();
    }

    public void stop() {
        stopNsd();
        stopUdpDiscovery();
        releaseMulticastLock();
    }

    public void refreshNow() {
        stopUdpDiscovery();
        startUdpDiscovery();
    }

    private void acquireMulticastLock() {
        try {
            WifiManager wm = (WifiManager) appCtx.getSystemService(Context.WIFI_SERVICE);
            if (wm != null && multicastLock == null) {
                multicastLock = wm.createMulticastLock("aegis_remote_discovery");
                multicastLock.setReferenceCounted(false);
                multicastLock.acquire();
            }
        } catch (Throwable ignored) {
        }
    }

    private void releaseMulticastLock() {
        try {
            if (multicastLock != null && multicastLock.isHeld()) {
                multicastLock.release();
            }
        } catch (Throwable ignored) {
        }
        multicastLock = null;
    }

    private void startNsd() {
        if (nsdManager == null || discoveryListener != null) return;
        discoveryListener = new NsdManager.DiscoveryListener() {
            @Override
            public void onDiscoveryStarted(String regType) {}

            @Override
            public void onServiceFound(NsdServiceInfo serviceInfo) {
                if (serviceInfo.getServiceType() == null
                        || !serviceInfo.getServiceType().contains("_aegisremote")) return;
                enqueueResolve(serviceInfo);
            }

            @Override
            public void onServiceLost(NsdServiceInfo serviceInfo) {
                // M-5: un equipo que se fue sale de la lista
                String n = serviceInfo == null ? null : serviceInfo.getServiceName();
                if (n == null) return;
                String key;
                synchronized (resolveQueue) {
                    resolveQueue.removeIf(q -> n.equals(q.getServiceName()));
                }
                synchronized (found) {
                    key = nsdKeys.remove(n);
                    if (key == null || found.remove(key) == null) return;
                }
                notifyListener();
            }
            @Override public void onDiscoveryStopped(String serviceType) {}
            @Override public void onStartDiscoveryFailed(String serviceType, int errorCode) {}
            @Override public void onStopDiscoveryFailed(String serviceType, int errorCode) {}
        };
        try {
            nsdManager.discoverServices(SERVICE_TYPE, NsdManager.PROTOCOL_DNS_SD, discoveryListener);
        } catch (Throwable ignored) {
        }
    }

    private void enqueueResolve(NsdServiceInfo info) {
        synchronized (resolveQueue) {
            String n = info.getServiceName();
            for (NsdServiceInfo q : resolveQueue) {
                if (n != null && n.equals(q.getServiceName())) return;
            }
            resolveQueue.add(info);
        }
        resolveNext();
    }

    /** Resuelve el siguiente de la cola, solo si no hay otro en curso. */
    private void resolveNext() {
        final NsdServiceInfo next;
        final int gen;
        final int seq;
        synchronized (resolveQueue) {
            if (resolving || nsdManager == null) return;
            next = resolveQueue.poll();
            if (next == null) return;
            resolving = true;
            gen = nsdGen;
            seq = ++resolveSeq;
            // M-5: si Android nunca contesta, a los 5 s se sigue con el siguiente
            final Runnable t = () -> resolveDone(gen, seq);
            resolveTimeout = t;
            uiHandler.postDelayed(t, NSD_RESOLVE_TIMEOUT_MS);
        }
        resolveOne(next, gen, seq, 0);
    }

    private void resolveOne(final NsdServiceInfo info, final int gen, final int seq, final int tries) {
        try {
            nsdManager.resolveService(info, new NsdManager.ResolveListener() {
                @Override
                public void onResolveFailed(NsdServiceInfo si, int err) {
                    if (err == NSD_ALREADY_ACTIVE && tries < NSD_MAX_RETRIES) {
                        // Otro resolve (de otra parte de Android) sigue activo: probar de nuevo en 500 ms.
                        uiHandler.postDelayed(() -> {
                            synchronized (resolveQueue) {
                                if (gen != nsdGen || seq != resolveSeq) return;
                            }
                            resolveOne(info, gen, seq, tries + 1);
                        }, 500L);
                        return;
                    }
                    resolveDone(gen, seq);
                }

                @Override
                public void onServiceResolved(NsdServiceInfo resolved) {
                    try {
                        synchronized (resolveQueue) {
                            if (gen != nsdGen || seq != resolveSeq) return; // aviso tardio: ya vencio
                        }
                        InetAddress addr = resolved.getHost();
                        // M-5: mismas reglas de IP que el UDP (solo IPv4 privada, puerto 1..65535)
                        if (addr instanceof Inet4Address && LanHost.isPrivateIpv4(addr.getHostAddress())) {
                            String host = addr.getHostAddress();
                            String name = resolved.getServiceName();
                            if (addEndpoint(name, host, resolved.getPort(), "") && name != null) {
                                synchronized (found) {
                                    nsdKeys.put(name, host + ":" + resolved.getPort());
                                }
                            }
                        }
                    } finally {
                        resolveDone(gen, seq);
                    }
                }
            });
        } catch (Throwable ex) {
            resolveDone(gen, seq);
        }
    }

    private void resolveDone(int gen, int seq) {
        synchronized (resolveQueue) {
            if (gen != nsdGen || seq != resolveSeq) return; // se paro el descubrimiento o ya vencio
            resolveSeq++;
            resolving = false;
            if (resolveTimeout != null) {
                uiHandler.removeCallbacks(resolveTimeout);
                resolveTimeout = null;
            }
        }
        resolveNext();
    }

    private void stopNsd() {
        synchronized (resolveQueue) {
            nsdGen++;
            resolveSeq++;
            resolveQueue.clear();
            resolving = false;
            if (resolveTimeout != null) {
                uiHandler.removeCallbacks(resolveTimeout);
                resolveTimeout = null;
            }
        }
        if (nsdManager != null && discoveryListener != null) {
            try {
                nsdManager.stopServiceDiscovery(discoveryListener);
            } catch (Throwable ignored) {
            }
            discoveryListener = null;
        }
    }

    private synchronized void startUdpDiscovery() {
        if (udpRunning) return;
        udpRunning = true;
        final int gen = ++udpGen;
        udpThread = new Thread(() -> runUdpLoop(gen), "aegis-udp-discover");
        udpThread.setDaemon(true);
        udpThread.start();
    }

    private synchronized void stopUdpDiscovery() {
        udpRunning = false;
        udpGen++;
        DatagramSocket s = udpSocket;
        udpSocket = null;
        if (s != null) {
            try {
                s.close();
            } catch (Throwable ignored) {
            }
        }
    }

    private void runUdpLoop(final int gen) {
        DatagramSocket sock = null;
        try {
            sock = new DatagramSocket();
            sock.setBroadcast(true);
            sock.setSoTimeout(850);
            synchronized (this) {
                if (gen != udpGen) {
                    sock.close();
                    return;
                }
                udpSocket = sock;
            }
            byte[] probe = DISCOVERY_MAGIC.getBytes(StandardCharsets.UTF_8);
            int rounds = 0;

            while (udpRunning && gen == udpGen) {
                for (InetAddress target : collectBroadcastTargets()) {
                    try {
                        sock.send(new DatagramPacket(probe, probe.length, target, DISCOVERY_UDP_PORT));
                    } catch (Throwable ignored) {
                    }
                }
                long until = System.currentTimeMillis() + 1400L;
                byte[] buf = new byte[1024];
                while (udpRunning && gen == udpGen && System.currentTimeMillis() < until) {
                    DatagramPacket resp = new DatagramPacket(buf, buf.length);
                    try {
                        sock.receive(resp);
                        String raw = new String(resp.getData(), 0, resp.getLength(), StandardCharsets.UTF_8).trim();
                        if (!raw.startsWith("{")) continue;
                        JSONObject obj = new JSONObject(raw);
                        // B-9: solo vale una respuesta con el formato de Aegis OS (app, puerto entero valido);
                        // el equipo es quien la envio (no el "host" que diga el texto) y el pin solo si son 4 digitos.
                        Object portVal = obj.opt("port");
                        int port = (portVal instanceof Integer) ? (Integer) portVal : -1;
                        String src = resp.getAddress() instanceof Inet4Address ? resp.getAddress().getHostAddress() : null;
                        DiscoveryRules.Accepted ok = DiscoveryRules.accept(obj.optString("app"), port, obj.optString("pin", ""), src);
                        if (ok == null) continue;
                        addEndpoint(obj.optString("name", "Aegis OS"), ok.host, ok.port, ok.pin);
                    } catch (SocketTimeoutException ignored) {
                        break;
                    } catch (Throwable ignored) {
                    }
                }
                // Tras unas rondas rapidas, sondear cada ~4 s en vez de cada 1,4 s.
                if (++rounds > 3) {
                    long pause = System.currentTimeMillis() + 2600L;
                    while (udpRunning && gen == udpGen && System.currentTimeMillis() < pause) {
                        try {
                            Thread.sleep(200);
                        } catch (InterruptedException ie) {
                            return;
                        }
                    }
                }
            }
        } catch (Throwable ignored) {
        } finally {
            if (sock != null) sock.close();
        }
    }

    private static List<InetAddress> collectBroadcastTargets() {
        List<InetAddress> targets = new ArrayList<>();
        try {
            targets.add(InetAddress.getByName("255.255.255.255"));
        } catch (Throwable ignored) {
        }
        try {
            for (NetworkInterface nif : Collections.list(NetworkInterface.getNetworkInterfaces())) {
                if (!nif.isUp() || nif.isLoopback()) continue;
                for (InterfaceAddress ia : nif.getInterfaceAddresses()) {
                    InetAddress bcast = ia.getBroadcast();
                    if (bcast instanceof Inet4Address && !targets.contains(bcast)) {
                        targets.add(bcast);
                    }
                }
            }
        } catch (Throwable ignored) {
        }
        return targets;
    }

    /** true si el equipo quedo en la lista (nuevo o ya estaba). */
    private boolean addEndpoint(String name, String host, int port, String pin) {
        if (host == null || host.isEmpty() || port < 1 || port > 65535) return false;
        String cleanName = (name == null || name.trim().isEmpty()) ? "Aegis OS" : name.trim();
        if (cleanName.length() > 40) cleanName = cleanName.substring(0, 40);
        String cleanPin = pin == null ? "" : pin.trim();
        String key = host + ":" + port;
        boolean changed;
        synchronized (found) {
            DeviceEndpoint prev = found.get(key);
            changed = (prev == null || !cleanName.equals(prev.name) || (!cleanPin.isEmpty() && !cleanPin.equals(prev.pin)));
            if (changed) {
                String keepPin = cleanPin.isEmpty() && prev != null ? prev.pin : cleanPin;
                found.put(key, new DeviceEndpoint(cleanName, host, port, keepPin));
            }
        }
        if (changed) {
            notifyListener();
        }
        return true;
    }

    private void notifyListener() {
        final Map<String, DeviceEndpoint> snapshot;
        synchronized (found) {
            snapshot = new LinkedHashMap<>(found);
        }
        uiHandler.post(() -> {
            if (listener != null) listener.onDevicesChanged(snapshot);
        });
    }
}
