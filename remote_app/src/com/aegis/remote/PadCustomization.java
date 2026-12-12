package com.aegis.remote;

import android.content.Context;
import android.content.SharedPreferences;

import org.json.JSONObject;

import java.util.HashMap;
import java.util.Iterator;
import java.util.Map;

/**
 * Cambios del usuario sobre el mando tactil: mover, agrandar, ocultar, reasignar y poner turbo a cada boton,
 * y activar el stick derecho. Se guarda aparte para cada consola y orientacion (vertical / horizontal), asi un
 * perfil no pisa a otro.
 */
final class PadCustomization {

    /** Ajustes de un elemento (un boton, la cruceta o un stick). Los valores por defecto no cambian nada. */
    static final class Item {
        float dx;              // desplazamiento horizontal, como fraccion del ancho del mando
        float dy;              // desplazamiento vertical, como fraccion del alto del mando
        float scale = 1f;      // tamano relativo (0.5 a 2.0)
        boolean hidden;
        int mapCode = -1;      // boton Linux que envia en lugar del original (-1: el original)
        int turbo = -1;        // -1 segun el perfil, 0 apagado, 1 encendido

        boolean isDefault() {
            return dx == 0f && dy == 0f && scale == 1f && !hidden && mapCode < 0 && turbo < 0;
        }
    }

    static final float MIN_SCALE = 0.5f;
    static final float MAX_SCALE = 2.0f;

    private final SharedPreferences prefs;
    private final Map<String, Item> items = new HashMap<>();
    private String storeKey = "";
    /** -1 segun el perfil de consola, 0 sin stick derecho, 1 con stick derecho (y botones L3 / R3). */
    int rightStick = -1;

    PadCustomization(Context ctx) {
        this.prefs = ctx.getSharedPreferences("aegis_pad_custom", Context.MODE_PRIVATE);
    }

    /** Carga los ajustes de una consola y orientacion; si no hay ninguno, queda todo por defecto. */
    void load(String profile, boolean landscape) {
        storeKey = "pad_" + profile + (landscape ? "_land" : "_port");
        items.clear();
        rightStick = -1;
        String raw = prefs.getString(storeKey, null);
        if (raw == null) return;
        try {
            JSONObject root = new JSONObject(raw);
            rightStick = root.optInt("rs", -1);
            JSONObject obj = root.optJSONObject("items");
            if (obj == null) return;
            Iterator<String> keys = obj.keys();
            while (keys.hasNext()) {
                String k = keys.next();
                JSONObject o = obj.optJSONObject(k);
                if (o == null) continue;
                Item it = new Item();
                it.dx = clamp((float) o.optDouble("dx", 0), -1f, 1f);
                it.dy = clamp((float) o.optDouble("dy", 0), -1f, 1f);
                it.scale = clamp((float) o.optDouble("s", 1), MIN_SCALE, MAX_SCALE);
                it.hidden = o.optInt("h", 0) == 1;
                it.mapCode = o.optInt("m", -1);
                it.turbo = o.optInt("t", -1);
                if (!it.isDefault()) items.put(k, it);
            }
        } catch (Throwable ignored) {
            items.clear();
            rightStick = -1;
        }
    }

    /** Devuelve los ajustes de un elemento sin crearlos (null si esta por defecto). */
    Item peek(String key) {
        return items.get(key);
    }

    /** Devuelve los ajustes de un elemento, creandolos si hacia falta. */
    Item edit(String key) {
        Item it = items.get(key);
        if (it == null) {
            it = new Item();
            items.put(key, it);
        }
        return it;
    }

    void save() {
        try {
            JSONObject root = new JSONObject();
            root.put("rs", rightStick);
            JSONObject obj = new JSONObject();
            for (Map.Entry<String, Item> e : items.entrySet()) {
                Item it = e.getValue();
                if (it.isDefault()) continue;
                JSONObject o = new JSONObject();
                o.put("dx", it.dx);
                o.put("dy", it.dy);
                o.put("s", it.scale);
                o.put("h", it.hidden ? 1 : 0);
                o.put("m", it.mapCode);
                o.put("t", it.turbo);
                obj.put(e.getKey(), o);
            }
            root.put("items", obj);
            prefs.edit().putString(storeKey, root.toString()).apply();
        } catch (Throwable ignored) {
        }
    }

    /** Vuelve todo a lo de fabrica para la consola y orientacion cargadas. */
    void reset() {
        items.clear();
        rightStick = -1;
        prefs.edit().remove(storeKey).apply();
    }

    boolean isEmpty() {
        return items.isEmpty() && rightStick == -1;
    }

    static float clamp(float v, float lo, float hi) {
        return Math.max(lo, Math.min(hi, v));
    }
}
