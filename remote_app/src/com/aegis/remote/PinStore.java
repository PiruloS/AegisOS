package com.aegis.remote;

import android.content.SharedPreferences;
import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyProperties;
import android.util.Base64;

import java.nio.charset.StandardCharsets;
import java.security.KeyStore;

import javax.crypto.Cipher;
import javax.crypto.KeyGenerator;
import javax.crypto.SecretKey;
import javax.crypto.spec.GCMParameterSpec;

/**
 * B-1: guarda el PIN cifrado (AES-256-GCM con una clave del Android Keystore, que no sale del telefono).
 * Es lo mismo que hace EncryptedSharedPreferences, pero sin la libreria androidx.security (el build no usa Gradle).
 * Si el Keystore falla, el PIN simplemente no se recuerda: se pide otra vez. Nunca se guarda en claro.
 */
final class PinStore {
    private static final String ALIAS = "aegis_remote_pin_key";
    private static final String KEY_ENC = "last_pin_enc";
    private static final String KEY_OLD_PLAIN = "last_pin";

    private PinStore() {
    }

    private static SecretKey key() throws Exception {
        KeyStore ks = KeyStore.getInstance("AndroidKeyStore");
        ks.load(null);
        if (ks.containsAlias(ALIAS)) {
            return (SecretKey) ks.getKey(ALIAS, null);
        }
        KeyGenerator kg = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore");
        kg.init(new KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT | KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .build());
        return kg.generateKey();
    }

    /** Devuelve el PIN guardado ("" si no hay o no se pudo leer). Migra el PIN en claro de versiones anteriores. */
    static String load(SharedPreferences sp) {
        String old = sp.getString(KEY_OLD_PLAIN, null);
        if (old != null) {
            sp.edit().remove(KEY_OLD_PLAIN).apply(); // nunca mas en claro
            if (old.matches("[0-9]{4}")) {
                save(sp, old);
                return old;
            }
        }
        String enc = sp.getString(KEY_ENC, "");
        if (enc.isEmpty()) return "";
        try {
            byte[] all = Base64.decode(enc, Base64.NO_WRAP);
            if (all.length < 13) return "";
            Cipher c = Cipher.getInstance("AES/GCM/NoPadding");
            c.init(Cipher.DECRYPT_MODE, key(), new GCMParameterSpec(128, all, 0, 12));
            String pin = new String(c.doFinal(all, 12, all.length - 12), StandardCharsets.UTF_8);
            if (PinFormat.isValidPin(pin)) return pin;
            sp.edit().remove(KEY_ENC).apply(); // dato raro: no es un PIN
            return "";
        } catch (Throwable ex) {
            // M-4: solo se borra si la clave se perdio o el dato esta danado; un fallo pasajero no borra nada.
            if (PinFormat.shouldDeleteOn(ex)) sp.edit().remove(KEY_ENC).apply();
            return "";
        }
    }

    static void save(SharedPreferences sp, String pin) {
        try {
            Cipher c = Cipher.getInstance("AES/GCM/NoPadding");
            c.init(Cipher.ENCRYPT_MODE, key());
            byte[] iv = c.getIV();
            byte[] ct = c.doFinal(pin.getBytes(StandardCharsets.UTF_8));
            byte[] all = new byte[iv.length + ct.length];
            System.arraycopy(iv, 0, all, 0, iv.length);
            System.arraycopy(ct, 0, all, iv.length, ct.length);
            sp.edit().putString(KEY_ENC, Base64.encodeToString(all, Base64.NO_WRAP)).remove(KEY_OLD_PLAIN).apply();
        } catch (Throwable ex) {
            sp.edit().remove(KEY_ENC).remove(KEY_OLD_PLAIN).apply();
        }
    }
}