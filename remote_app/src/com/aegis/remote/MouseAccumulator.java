package com.aegis.remote;

import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;

/** Junta los movimientos del raton entre envios (logica pura). Cada envio lleva la suma, limitada a +-400. */
public final class MouseAccumulator {
    public static final int LIMIT = 400;
    private final AtomicInteger dx = new AtomicInteger();
    private final AtomicInteger dy = new AtomicInteger();
    private final AtomicBoolean flushQueued = new AtomicBoolean(false);

    /** Suma el movimiento; true si hay que encolar un envio. */
    public boolean add(int ddx, int ddy) {
        dx.addAndGet(ddx);
        dy.addAndGet(ddy);
        return flushQueued.compareAndSet(false, true);
    }

    /** Lo llama el envio: libera la cola y devuelve {dx, dy} limitado, o null si no hay nada que mandar. */
    public int[] take() {
        flushQueued.set(false);
        int sx = dx.getAndSet(0);
        int sy = dy.getAndSet(0);
        if (sx == 0 && sy == 0) return null;
        return new int[]{clamp(sx), clamp(sy)};
    }

    /** Si el envio no se pudo encolar. */
    public void cancelQueued() {
        flushQueued.set(false);
    }

    public void reset() {
        dx.set(0);
        dy.set(0);
        flushQueued.set(false);
    }

    private static int clamp(int v) {
        return Math.max(-LIMIT, Math.min(LIMIT, v));
    }
}
