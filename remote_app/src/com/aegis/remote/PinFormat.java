package com.aegis.remote;

/** M-4: reglas puras de PinStore (formato del PIN y cuando se borra el PIN guardado). */
public final class PinFormat {
    private PinFormat() {
    }

    public static boolean isValidPin(String s) {
        return s != null && s.matches("[0-9]{4}");
    }

    /**
     * Solo se borra el PIN cifrado si la clave se perdio o el dato esta danado de forma permanente:
     * KeyPermanentlyInvalidatedException, UnrecoverableKeyException o AEADBadTagException (en la excepcion
     * o en sus causas). Un fallo pasajero del Keystore no borra nada.
     */
    public static boolean shouldDeleteOn(Throwable t) {
        for (int i = 0; t != null && i < 8; i++, t = t.getCause()) {
            String n = t.getClass().getSimpleName();
            if (n.equals("KeyPermanentlyInvalidatedException") || n.equals("UnrecoverableKeyException")
                    || n.equals("AEADBadTagException")) return true;
        }
        return false;
    }
}
