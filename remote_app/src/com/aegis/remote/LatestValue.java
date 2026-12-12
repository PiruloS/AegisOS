package com.aegis.remote;

import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicLong;

/** Mensaje "ultimo valor gana" (ejes, cruceta): si ya hay uno en cola solo se cambia el valor. Logica pura. */
public final class LatestValue {
    private final AtomicLong value = new AtomicLong();
    private final AtomicBoolean queued = new AtomicBoolean(false);

    /** Guarda el valor; true si hay que encolar un envio (no habia uno pendiente). */
    public boolean offer(int a, int b) {
        value.set(((long) a << 32) | (b & 0xffffffffL));
        return queued.compareAndSet(false, true);
    }

    /** Lo llama el envio ya en marcha: libera la cola y devuelve {a, b}. */
    public int[] take() {
        queued.set(false);
        long p = value.get();
        return new int[]{(int) (p >> 32), (int) p};
    }

    public void reset() {
        queued.set(false);
    }

    public boolean isQueued() {
        return queued.get();
    }
}
