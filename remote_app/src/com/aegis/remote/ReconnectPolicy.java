package com.aegis.remote;

/** Tiempos de reconexion (logica pura). */
public final class ReconnectPolicy {
    /** Intentos: unos 80 s en total (1, 2, 4 y luego cada 8 s). */
    public static final int MAX_ATTEMPTS = 12;
    /** B-6: tras un corte por error, el servidor aun tiene el puesto ocupado; esperar antes del primer intento. */
    public static final long FIRST_AFTER_DROP_MS = 3000L;

    private ReconnectPolicy() {
    }

    public static long delayMs(int attempt, boolean afterDrop) {
        if (attempt <= 1 && afterDrop) return FIRST_AFTER_DROP_MS;
        return Math.min(8000L, 1000L << Math.min(Math.max(attempt, 1) - 1, 3));
    }
}
