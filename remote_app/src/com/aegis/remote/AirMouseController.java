package com.aegis.remote;

import android.content.Context;
import android.hardware.Sensor;
import android.hardware.SensorEvent;
import android.hardware.SensorEventListener;
import android.hardware.SensorManager;

/** Controlador de Air Mouse por giroscopio con filtro EMA, curva dinamica y salida UDP de baja latencia. */
public final class AirMouseController implements SensorEventListener {

    private static final float DEADZONE_RAD_S = 0.024f;
    private static final float BASE_GAIN = 28.0f;
    private static final float EMA_ALPHA = 0.45f;
    private static final long MIN_INTERVAL_NS = 7500000L; // ~133 Hz max

    private final SensorManager sensorManager;
    private final Sensor gyro;
    private final RemoteClient client;

    private boolean active = false;
    private float sensitivity = 1.4f;
    private float remX = 0f;
    private float remY = 0f;
    private float filtX = 0f;
    private float filtY = 0f;
    private long lastNs = 0L;
    private long lastEmitNs = 0L;

    public AirMouseController(Context ctx, RemoteClient client) {
        this.sensorManager = (SensorManager) ctx.getSystemService(Context.SENSOR_SERVICE);
        this.gyro = sensorManager != null ? sensorManager.getDefaultSensor(Sensor.TYPE_GYROSCOPE) : null;
        this.client = client;
    }

    public boolean isSupported() {
        return gyro != null;
    }

    public boolean isActive() {
        return active;
    }

    public float getSensitivity() {
        return sensitivity;
    }

    public void setSensitivity(float sensitivity) {
        this.sensitivity = Math.max(0.4f, Math.min(2.8f, sensitivity));
    }

    public void recenter() {
        remX = 0f;
        remY = 0f;
        filtX = 0f;
        filtY = 0f;
        lastNs = 0L;
        lastEmitNs = 0L;
    }

    public boolean start() {
        if (gyro == null || sensorManager == null) return false;
        if (active) return true;
        recenter();
        active = sensorManager.registerListener(this, gyro, SensorManager.SENSOR_DELAY_GAME);
        return active;
    }

    public void stop() {
        if (!active) return;
        active = false;
        recenter();
        if (sensorManager != null) {
            sensorManager.unregisterListener(this);
        }
        // La TV esconde el cursor virtual; no vuelve solo al reconectar (solo con un movimiento real).
        client.sendMouseHide();
    }

    @Override
    public void onSensorChanged(SensorEvent event) {
        if (!active || event == null || event.values == null || event.values.length < 3) return;
        long ts = event.timestamp;
        if (lastNs == 0L) {
            lastNs = ts;
            lastEmitNs = ts;
            return;
        }
        float dt = (ts - lastNs) * 1e-9f;
        lastNs = ts;
        if (dt <= 0f || dt > 0.25f) return;

        // Vertical portrait hold: yaw (values[2]) -> horizontal, pitch (values[0]) -> vertical.
        float wx = -event.values[2];
        float wy = -event.values[0];

        if (Math.abs(wx) < DEADZONE_RAD_S) wx = 0f;
        if (Math.abs(wy) < DEADZONE_RAD_S) wy = 0f;

        filtX = filtX + EMA_ALPHA * (wx - filtX);
        filtY = filtY + EMA_ALPHA * (wy - filtY);

        if (Math.abs(filtX) < DEADZONE_RAD_S * 0.5f) filtX = 0f;
        if (Math.abs(filtY) < DEADZONE_RAD_S * 0.5f) filtY = 0f;
        if (filtX == 0f && filtY == 0f) return;

        float mag = (float) Math.hypot(filtX, filtY);
        float accel = 1.0f + Math.min(1.85f, mag * 0.55f);
        float scale = BASE_GAIN * sensitivity * accel * (dt * 60.0f);
        remX += filtX * scale;
        remY += filtY * scale;

        if ((ts - lastEmitNs) < MIN_INTERVAL_NS) return;
        int dx = (int) remX;
        int dy = (int) remY;
        if (dx != 0 || dy != 0) {
            remX -= dx;
            remY -= dy;
            lastEmitNs = ts;
            client.sendMouseMove(dx, dy);
        }
    }

    @Override
    public void onAccuracyChanged(Sensor sensor, int accuracy) {
    }
}
