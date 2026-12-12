package com.aegis.remote;

import android.content.Context;
import android.graphics.Canvas;
import android.graphics.Matrix;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.RadialGradient;
import android.graphics.RectF;
import android.graphics.Shader;
import android.os.Handler;
import android.os.Looper;
import android.util.AttributeSet;
import android.util.SparseArray;
import android.view.MotionEvent;
import android.view.View;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/**
 * Gamepad multi-tactil redisenado con chasis tematico, botones 3D con bisel y sombreado radial,
 * colores por jugador (J1 Rojo, J2 Azul, J3 Verde, J4 Amarillo), hitboxes sin solape y soporte
 * para 10 perfiles de consola (incluyendo R2 sobre R1 y L2 sobre L1 en PS1 y Turbo en NES).
 */
public class VirtualGamepadView extends View {

    public interface HapticListener {
        void onPadHaptic();
    }

    public enum ConsoleProfile {
        ARCADE("arcade", "Arcade 6-Btn"),
        NEOGEO("neogeo", "Neo Geo"),
        SNES("snes", "Super Nintendo"),
        NES("nes", "NES"),
        GBA("gba", "Game Boy Advance"),
        GB("gb", "Game Boy / Color"),
        GENESIS("genesis", "Mega Drive 6-Btn"),
        SMS("sms", "Master System / GG"),
        PS1("ps1", "PlayStation"),
        PSP("psp", "PSP"),
        N64("n64", "Nintendo 64"),
        DREAMCAST("dreamcast", "Dreamcast / NAOMI"),
        PCE("pce", "PC Engine"),
        NGP("ngp", "Neo Geo Pocket"),
        WSWAN("wswan", "WonderSwan"),
        LYNX("lynx", "Atari Lynx"),
        MSX("msx", "MSX / Coleco / Intv"),
        ATARI("atari2600", "Atari 2600/5200/7800");

        public final String key;
        public final String displayName;

        ConsoleProfile(String key, String displayName) {
            this.key = key;
            this.displayName = displayName;
        }

        public static ConsoleProfile fromSystemKey(String raw) {
            if (raw == null) return ARCADE;
            String k = raw.trim().toLowerCase(Locale.US);
            if ("gbc".equals(k)) return GB;
            if ("gg".equals(k) || "sg1000".equals(k)) return SMS;
            if ("fds".equals(k)) return NES;
            if ("virtualboy".equals(k)) return SNES;
            if ("sega32x".equals(k) || "segacd".equals(k) || "megadrive".equals(k)) return GENESIS;
            if ("supergrafx".equals(k) || "pcengine".equals(k)) return PCE;
            if ("pspminis".equals(k)) return PSP;
            if ("naomi".equals(k) || "atomiswave".equals(k)) return DREAMCAST;
            if ("ngpc".equals(k)) return NGP;
            if ("wswanc".equals(k)) return WSWAN;
            if ("atari5200".equals(k) || "atari7800".equals(k) || "vectrex".equals(k)) return ATARI;
            if ("colecovision".equals(k) || "intellivision".equals(k) || "msx2".equals(k)) return MSX;
            for (ConsoleProfile p : values()) {
                if (p.key.equals(k)) return p;
            }
            return ARCADE;
        }
    }

    // Codigos Linux /dev/input compatibles con aegis_uinputd y Aegis_Virtual_Pad_1..4.cfg
    private static final int BTN_SOUTH = 304;
    private static final int BTN_EAST = 305;
    private static final int BTN_NORTH = 307;
    private static final int BTN_WEST = 308;
    private static final int BTN_TL = 310;
    private static final int BTN_TR = 311;
    private static final int BTN_TL2 = 312;
    private static final int BTN_TR2 = 313;
    private static final int BTN_SELECT = 314;
    private static final int BTN_START = 315;
    private static final int BTN_MODE = 316;
    private static final int BTN_THUMBL = 317; // L3: click del stick izquierdo
    private static final int BTN_THUMBR = 318; // R3: click del stick derecho

    private enum BtnShape { CIRCLE, PILL }
    private enum PsSymbol { NONE, TRIANGLE, CIRCLE, CROSS, SQUARE }
    private enum LeftControlMode { DPAD, ARCADE_STICK, DUAL_PS1 }

    private static final class PadButton {
        final int code;
        final String label;
        final BtnShape shape;
        final PsSymbol psSymbol;
        final int colorTop;
        final int colorEdge;
        final int rimColor;
        final int outerRingColor;
        final int textColor;
        final boolean turbo;
        // Ajustes del usuario (ver PadCustomization): codigo que realmente se envia, turbo propio, oculto y clave.
        int sendCode;
        Boolean turboOverride;
        boolean hidden;
        String key = "";
        final RectF bounds = new RectF();
        float cx;
        float cy;
        float radius;
        float hitRadius;
        int pressCount = 0;
        RadialGradient gradNormal;
        RadialGradient gradPressed;

        PadButton(int code, String label, BtnShape shape, int colorTop, int colorEdge,
                  int rimColor, int outerRingColor, int textColor, PsSymbol sym, boolean turbo) {
            this.code = code;
            this.label = label;
            this.shape = shape;
            this.colorTop = colorTop;
            this.colorEdge = colorEdge;
            this.rimColor = rimColor;
            this.outerRingColor = outerRingColor;
            this.textColor = textColor;
            this.psSymbol = sym;
            this.turbo = turbo;
            this.sendCode = code;
        }

        boolean isTurbo() {
            return turboOverride != null ? turboOverride : turbo;
        }

        boolean contains(float x, float y) {
            if (shape == BtnShape.CIRCLE) {
                float dx = x - cx;
                float dy = y - cy;
                return (dx * dx + dy * dy) <= (hitRadius * hitRadius);
            }
            float pad = 8f;
            return x >= bounds.left - pad && x <= bounds.right + pad
                    && y >= bounds.top - pad && y <= bounds.bottom + pad;
        }
    }

    private static final class PointerState {
        boolean ownsDpad = false;
        boolean ownsStick = false;
        boolean ownsRStick = false;
        PadButton pressedButton = null;
    }

    private final List<PadButton> buttons = new ArrayList<>();
    private final Map<Integer, Integer> activeCodeCounts = new HashMap<>();
    private final Map<Integer, Boolean> turboPhase = new HashMap<>();
    private final SparseArray<PointerState> pointers = new SparseArray<>();
    private final Handler turboHandler = new Handler(Looper.getMainLooper());

    private final Paint paintFill = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Paint paintGrad = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Paint paintStroke = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Paint paintText = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Paint paintSubText = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Paint paintSymbol = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Paint paintShadow = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Path symbolPath = new Path();
    private final Path octPath = new Path();
    private final RectF shellOuter = new RectF();
    private final RectF shellInner = new RectF();
    // B-7: objetos reutilizados al dibujar (nada de "new" dentro de onDraw).
    private final RectF hudPill = new RectF();
    private final RectF segRect = new RectF();
    private final RectF armH = new RectF();
    private final RectF armV = new RectF();
    private final RectF shadowRect = new RectF();
    private final RectF editRect = new RectF();
    private final float[] dirX = new float[4];
    private final float[] dirY = new float[4];
    private final boolean[] dirAct = new boolean[4];
    private final GradCache gradRKnob = new GradCache();
    private final GradCache gradStickKnob = new GradCache();
    private final GradCache gradDpadBall = new GradCache();

    /** Degradado radial que se crea una vez y solo se mueve con una matriz (el centro cambia en cada dibujo). */
    private static final class GradCache {
        private RadialGradient g;
        private float r;
        private int c0, c1;
        private final Matrix m = new Matrix();

        RadialGradient get(float cx, float cy, float radius, int color0, int color1) {
            if (g == null || r != radius || c0 != color0 || c1 != color1) {
                g = new RadialGradient(0f, 0f, radius, color0, color1, Shader.TileMode.CLAMP);
                r = radius;
                c0 = color0;
                c1 = color1;
            }
            m.setTranslate(cx, cy);
            g.setLocalMatrix(m);
            return g;
        }
    }

    private RemoteClient client;
    private HapticListener hapticListener;
    private ConsoleProfile profile = ConsoleProfile.ARCADE;
    private int playerSlot = 1;
    private String editHintText;
    private String hudBadge = "ARCADE 6-BTN  •  J1";

    // Colores por jugador: J1 Rojo, J2 Azul, J3 Verde, J4 Amarillo
    private int playerAccent = 0xFFEF4444;
    private int playerDark = 0xFF991B1B;
    private int playerRim = 0xFFFCA5A5;

    private LeftControlMode leftMode = LeftControlMode.ARCADE_STICK;
    private float dpadCx;
    private float dpadCy;
    private float dpadRadius;
    private int curHatX = 0;
    private int curHatY = 0;

    private float stickCx;
    private float stickCy;
    private float stickRadius;
    private float stickKnobX;
    private float stickKnobY;
    private int curAxisX = 0;
    private int curAxisY = 0;

    // Stick derecho (mandos de doble analogico) y personalizacion del usuario.
    private boolean rightStickOn = false;
    private float rStickCx;
    private float rStickCy;
    private float rStickRadius;
    private float rKnobX;
    private float rKnobY;
    private int curRAxisX = 0;
    private int curRAxisY = 0;
    private boolean dpadHidden = false;
    private boolean stickHidden = false;
    private boolean rStickHidden = false;
    private PadCustomization custom;
    private String loadedCustomKey = "";
    private boolean editMode = false;
    private String selectedKey = null;
    private float editLastX;
    private float editLastY;
    private boolean editDragging = false;
    private EditListener editListener;

    /** Avisa a la pantalla cuando cambia el elemento elegido en el modo personalizar. */
    public interface EditListener {
        void onSelectionChanged(String description, boolean isButton);
    }

    private boolean turboRunning = false;
    private final Runnable turboTicker = new Runnable() {
        @Override
        public void run() {
            boolean anyTurbo = false;
            Map<Integer, Boolean> activeTurbos = new HashMap<>();
            for (PadButton b : buttons) {
                if (b.isTurbo() && b.pressCount > 0) {
                    anyTurbo = true;
                    activeTurbos.put(b.sendCode, Boolean.TRUE);
                }
            }
            if (!anyTurbo) {
                turboRunning = false;
                turboPhase.clear();
                return;
            }
            for (Integer code : activeTurbos.keySet()) {
                boolean prev = Boolean.TRUE.equals(turboPhase.get(code));
                boolean next = !prev;
                turboPhase.put(code, next);
                if (client != null) {
                    client.sendPadBtn(code, next);
                }
            }
            turboHandler.postDelayed(this, 45L);
        }
    };

    public VirtualGamepadView(Context context) {
        super(context);
        init();
    }

    public VirtualGamepadView(Context context, AttributeSet attrs) {
        super(context, attrs);
        init();
    }

    public VirtualGamepadView(Context context, AttributeSet attrs, int defStyleAttr) {
        super(context, attrs, defStyleAttr);
        init();
    }

    private void init() {
        paintStroke.setStyle(Paint.Style.STROKE);
        paintText.setTextAlign(Paint.Align.CENTER);
        paintText.setFakeBoldText(true);
        paintSubText.setTextAlign(Paint.Align.CENTER);
        paintSubText.setFakeBoldText(true);
        paintSymbol.setStyle(Paint.Style.STROKE);
        paintSymbol.setStrokeCap(Paint.Cap.ROUND);
        paintSymbol.setStrokeJoin(Paint.Join.ROUND);
        updatePlayerPalette();
        rebuildLayout(getWidth(), getHeight());
    }

    public void setClient(RemoteClient client) {
        this.client = client;
    }

    public void setHapticListener(HapticListener listener) {
        this.hapticListener = listener;
    }

    public ConsoleProfile getProfile() {
        return profile;
    }

    public void setPlayerSlot(int slot) {
        int clamped = (slot >= 1 && slot <= 4) ? slot : 0;
        if (this.playerSlot == clamped) return;
        this.playerSlot = clamped;
        updatePlayerPalette();
        rebuildLayout(getWidth(), getHeight());
        invalidate();
    }

    public int getPlayerSlot() {
        return playerSlot;
    }

    public void setHudBadge(String badge) {
        this.hudBadge = badge != null ? badge : "";
        invalidate();
    }

    public void setProfile(ConsoleProfile newProfile) {
        if (newProfile == null || this.profile == newProfile) return;
        releaseAll();
        this.profile = newProfile;
        rebuildLayout(getWidth(), getHeight());
        invalidate();
    }

    private void updatePlayerPalette() {
        switch (playerSlot) {
            case 2: // Azul
                playerAccent = 0xFF3B82F6;
                playerDark = 0xFF1E40AF;
                playerRim = 0xFF93C5FD;
                break;
            case 3: // Verde
                playerAccent = 0xFF22C55E;
                playerDark = 0xFF15803D;
                playerRim = 0xFF86EFAC;
                break;
            case 4: // Amarillo
                playerAccent = 0xFFFACC15;
                playerDark = 0xFFA16207;
                playerRim = 0xFFFEF08A;
                break;
            case 1: // Rojo
                playerAccent = 0xFFEF4444;
                playerDark = 0xFF991B1B;
                playerRim = 0xFFFCA5A5;
                break;
            default: // Sin slot libre
                playerAccent = 0xFF94A3B8;
                playerDark = 0xFF334155;
                playerRim = 0xFFCBD5E1;
                break;
        }
    }

    public void releaseAll() {
        turboHandler.removeCallbacks(turboTicker);
        turboRunning = false;
        turboPhase.clear();
        pointers.clear();
        for (PadButton b : buttons) {
            b.pressCount = 0;
        }
        if (client != null) {
            for (Map.Entry<Integer, Integer> e : activeCodeCounts.entrySet()) {
                if (e.getValue() > 0) {
                    client.sendPadBtn(e.getKey(), false);
                }
            }
            if (curHatX != 0 || curHatY != 0) {
                client.sendPadHat(0, 0);
            }
            if (curAxisX != 0 || curAxisY != 0) {
                client.sendPadAxis(0, 0);
            }
            if (curRAxisX != 0 || curRAxisY != 0) {
                client.sendPadAxis2(0, 0);
            }
        }
        activeCodeCounts.clear();
        curHatX = 0;
        curHatY = 0;
        curAxisX = 0;
        curAxisY = 0;
        curRAxisX = 0;
        curRAxisY = 0;
        stickKnobX = stickCx;
        stickKnobY = stickCy;
        rKnobX = rStickCx;
        rKnobY = rStickCy;
        invalidate();
    }

    @Override
    protected void onDetachedFromWindow() {
        super.onDetachedFromWindow();
        releaseAll();
    }

    @Override
    protected void onSizeChanged(int w, int h, int oldw, int oldh) {
        super.onSizeChanged(w, h, oldw, oldh);
        rebuildLayout(w, h);
    }

    private void rebuildLayout(int w, int h) {
        buttons.clear();
        if (w <= 0 || h <= 0) return;

        boolean landscape = w > h;
        float minDim = Math.min(w, h);

        // Los ajustes del usuario se guardan por consola y orientacion; se leen solo al cambiar de una a otra.
        if (custom == null) custom = new PadCustomization(getContext());
        String customKey = profile.name() + (landscape ? "_land" : "_port");
        if (!customKey.equals(loadedCustomKey)) {
            custom.load(profile.name(), landscape);
            loadedCustomKey = customKey;
        }

        float pad = Math.max(10f, minDim * 0.025f);
        shellOuter.set(pad, pad, w - pad, h - pad);
        float inPad = pad + Math.max(8f, minDim * 0.018f);
        shellInner.set(inPad, inPad, w - inPad, h - inPad);

        if (profile == ConsoleProfile.ARCADE || profile == ConsoleProfile.NEOGEO || profile == ConsoleProfile.ATARI) {
            leftMode = LeftControlMode.ARCADE_STICK;
        } else if (profile == ConsoleProfile.PS1 || profile == ConsoleProfile.PSP || profile == ConsoleProfile.N64 || profile == ConsoleProfile.DREAMCAST) {
            leftMode = LeftControlMode.DUAL_PS1;
        } else {
            leftMode = LeftControlMode.DPAD;
        }

        if (landscape) {
            layoutLandscape(w, h, minDim);
        } else {
            layoutPortrait(w, h, minDim);
        }
        rightStickOn = resolveRightStick();
        if (rightStickOn) {
            layoutDualStick(w, h, landscape, minDim);
        }
        assignKeys();
        applyCustomization(w, h);
        computeSafeHitboxes();
        buildButtonShaders();
        stickKnobX = stickCx;
        stickKnobY = stickCy;
        rKnobX = rStickCx;
        rKnobY = rStickCy;
    }

    private void layoutPortrait(int w, int h, float minDim) {
        float topY = h * 0.10f;
        float shW = w * 0.27f;
        float shH = Math.max(44f, h * 0.088f);

        if (profile == ConsoleProfile.SNES || profile == ConsoleProfile.GBA || profile == ConsoleProfile.PSP || profile == ConsoleProfile.DREAMCAST || profile == ConsoleProfile.LYNX) {
            addShoulder(BTN_TL, profile == ConsoleProfile.LYNX ? "OPT1" : "L", w * 0.19f, topY, shW, shH);
            addShoulder(BTN_TR, profile == ConsoleProfile.LYNX ? "OPT2" : "R", w * 0.81f, topY, shW, shH);
        } else if (profile == ConsoleProfile.N64) {
            float gap = Math.max(10f, shH * 0.20f);
            addShoulder(BTN_TL2, "Z", w * 0.19f, topY, shW, shH * 0.86f);
            addShoulder(BTN_TL, "L", w * 0.19f, topY + shH * 0.86f + gap, shW, shH * 0.90f);
            addShoulder(BTN_TR, "R", w * 0.81f, topY + shH * 0.86f + gap, shW, shH * 0.90f);
        } else if (profile == ConsoleProfile.PS1) {
            // R2 sobre R1 y L2 sobre L1
            float gap = Math.max(10f, shH * 0.20f);
            addShoulder(BTN_TL2, "L2", w * 0.19f, topY, shW, shH * 0.86f);
            addShoulder(BTN_TR2, "R2", w * 0.81f, topY, shW, shH * 0.86f);
            addShoulder(BTN_TL, "L1", w * 0.19f, topY + shH * 0.86f + gap, shW, shH * 0.90f);
            addShoulder(BTN_TR, "R1", w * 0.81f, topY + shH * 0.86f + gap, shW, shH * 0.90f);
        }

        float sysY = (profile == ConsoleProfile.PS1) ? h * 0.30f : h * 0.23f;
        float pillW = w * 0.24f;
        float pillH = Math.max(38f, h * 0.075f);
        String selLbl = (profile == ConsoleProfile.ARCADE || profile == ConsoleProfile.NEOGEO) ? "COIN" : "SELECT";
        if (profile == ConsoleProfile.GENESIS) selLbl = "MODE";
        String stLbl = (profile == ConsoleProfile.PCE) ? "RUN" : "START";

        if (profile == ConsoleProfile.ATARI) {
            addSystemPill(BTN_SELECT, "SELECT", w * 0.23f, sysY, pillW, pillH, false);
            addSystemPill(BTN_MODE, "MENU", w * 0.50f, sysY, pillW * 0.86f, pillH, false);
            addSystemPill(BTN_START, "RESET", w * 0.77f, sysY, pillW, pillH, true);
        } else if (profile == ConsoleProfile.SMS) {
            addSystemPill(BTN_MODE, "MENU", w * 0.36f, sysY, pillW, pillH, false);
            addSystemPill(BTN_START, "PAUSE", w * 0.64f, sysY, pillW, pillH, true);
        } else {
            addSystemPill(BTN_SELECT, selLbl, w * 0.23f, sysY, pillW, pillH, false);
            addSystemPill(BTN_MODE, "MENU", w * 0.50f, sysY, pillW * 0.86f, pillH, false);
            addSystemPill(BTN_START, stLbl, w * 0.77f, sysY, pillW, pillH, true);
        }

        dpadRadius = minDim * 0.19f;
        if (leftMode == LeftControlMode.ARCADE_STICK) {
            dpadCx = w * 0.25f;
            dpadCy = h * 0.61f;
            dpadRadius = minDim * 0.21f;
        } else if (leftMode == LeftControlMode.DUAL_PS1) {
            dpadCx = w * 0.22f;
            dpadCy = h * 0.50f;
            dpadRadius = minDim * 0.165f;
            stickRadius = minDim * 0.145f;
            stickCx = w * 0.31f;
            stickCy = h * 0.80f;
        } else {
            dpadCx = w * 0.25f;
            dpadCy = h * 0.61f;
        }

        layoutFaceButtons(w * 0.74f, h * 0.61f, minDim * 0.19f, false);
    }

    private void layoutLandscape(int w, int h, float minDim) {
        float shW = Math.min(w * 0.15f, minDim * 0.36f);
        float shH = Math.max(40f, minDim * 0.105f);

        if (profile == ConsoleProfile.SNES || profile == ConsoleProfile.GBA || profile == ConsoleProfile.PSP || profile == ConsoleProfile.DREAMCAST || profile == ConsoleProfile.LYNX) {
            addShoulder(BTN_TL, profile == ConsoleProfile.LYNX ? "OPT1" : "L", w * 0.12f, h * 0.135f, shW, shH);
            addShoulder(BTN_TR, profile == ConsoleProfile.LYNX ? "OPT2" : "R", w * 0.88f, h * 0.135f, shW, shH);
        } else if (profile == ConsoleProfile.N64) {
            float topR2Y = h * 0.115f;
            float shSmallH = Math.max(36f, minDim * 0.088f);
            float rowGap = Math.max(8f, shSmallH * 0.22f);
            addShoulder(BTN_TL2, "Z", w * 0.12f, topR2Y, shW, shSmallH);
            addShoulder(BTN_TL, "L", w * 0.12f, topR2Y + shSmallH + rowGap, shW, shSmallH);
            addShoulder(BTN_TR, "R", w * 0.88f, topR2Y + shSmallH + rowGap, shW, shSmallH);
        } else if (profile == ConsoleProfile.PS1) {
            // R2 encima de R1 y L2 encima de L1 en esquinas ergonomicas
            float topR2Y = h * 0.115f;
            float shSmallH = Math.max(36f, minDim * 0.088f);
            float rowGap = Math.max(8f, shSmallH * 0.22f);
            addShoulder(BTN_TL2, "L2", w * 0.12f, topR2Y, shW, shSmallH);
            addShoulder(BTN_TR2, "R2", w * 0.88f, topR2Y, shW, shSmallH);
            addShoulder(BTN_TL, "L1", w * 0.12f, topR2Y + shSmallH + rowGap, shW, shSmallH);
            addShoulder(BTN_TR, "R1", w * 0.88f, topR2Y + shSmallH + rowGap, shW, shSmallH);
        }

        // Centro: pills del sistema ordenados segun consola
        float sysW = Math.min(w * 0.10f, minDim * 0.22f);
        float sysH = Math.max(34f, minDim * 0.085f);
        String selLbl = (profile == ConsoleProfile.ARCADE || profile == ConsoleProfile.NEOGEO) ? "COIN" : "SELECT";
        if (profile == ConsoleProfile.GENESIS) selLbl = "MODE";
        String stLbl = (profile == ConsoleProfile.PCE) ? "RUN" : "START";

        if (profile == ConsoleProfile.PS1) {
            addSystemPill(BTN_MODE, "MENU", w * 0.50f, h * 0.29f, sysW * 0.92f, sysH, false);
            addSystemPill(BTN_SELECT, "SELECT", w * 0.43f, h * 0.43f, sysW, sysH, false);
            addSystemPill(BTN_START, "START", w * 0.57f, h * 0.43f, sysW, sysH, true);
        } else if (profile == ConsoleProfile.ARCADE || profile == ConsoleProfile.NEOGEO) {
            float sysY = h * 0.24f;
            addSystemPill(BTN_SELECT, selLbl, w * 0.37f, sysY, sysW, sysH, false);
            addSystemPill(BTN_MODE, "MENU", w * 0.50f, sysY, sysW * 0.90f, sysH, false);
            addSystemPill(BTN_START, stLbl, w * 0.63f, sysY, sysW, sysH, true);
        } else if (profile == ConsoleProfile.SMS) {
            addSystemPill(BTN_MODE, "MENU", w * 0.43f, h * 0.66f, sysW, sysH, false);
            addSystemPill(BTN_START, "PAUSE", w * 0.57f, h * 0.66f, sysW, sysH, true);
        } else if (profile == ConsoleProfile.ATARI) {
            addSystemPill(BTN_MODE, "MENU", w * 0.50f, h * 0.27f, sysW * 0.92f, sysH, false);
            addSystemPill(BTN_SELECT, "SELECT", w * 0.43f, h * 0.68f, sysW, sysH, false);
            addSystemPill(BTN_START, "RESET", w * 0.57f, h * 0.68f, sysW, sysH, true);
        } else {
            addSystemPill(BTN_MODE, "MENU", w * 0.50f, h * 0.28f, sysW * 0.90f, sysH, false);
            addSystemPill(BTN_SELECT, selLbl, w * 0.43f, h * 0.66f, sysW, sysH, false);
            addSystemPill(BTN_START, stLbl, w * 0.57f, h * 0.66f, sysW, sysH, true);
        }

        if (leftMode == LeftControlMode.ARCADE_STICK) {
            dpadRadius = minDim * 0.25f;
            dpadCx = w * 0.21f;
            dpadCy = h * 0.58f;
        } else if (leftMode == LeftControlMode.DUAL_PS1) {
            dpadRadius = minDim * 0.178f;
            dpadCx = w * 0.155f;
            dpadCy = h * 0.495f;
            stickRadius = minDim * 0.155f;
            stickCx = w * 0.33f;
            stickCy = h * 0.78f;
        } else {
            dpadRadius = minDim * 0.23f;
            dpadCx = w * 0.20f;
            dpadCy = h * 0.58f;
        }

        layoutFaceButtons(w * 0.79f, h * 0.57f, minDim * 0.225f, true);
    }

    private void layoutFaceButtons(float cx, float cy, float spread, boolean landscape) {
        float btnR = spread * 0.43f;
        switch (profile) {
            case ARCADE: {
                float r = landscape ? spread * 0.38f : spread * 0.35f;
                float stepX = r * 2.48f;
                float rowGap = r * 2.45f;
                float anchorX = cx - r * 0.15f;
                // Curva Viewlix ergonomica: fila superior LP / MP / HP, fila inferior LK / MK / HK
                addCircle(BTN_NORTH, "LP", anchorX - stepX, cy - rowGap * 0.44f, r,
                        0xFF38BDF8, 0xFF0369A1, 0xFF7DD3FC, playerAccent, 0xFFFFFFFF, PsSymbol.NONE, false);
                addCircle(BTN_WEST, "MP", anchorX, cy - rowGap * 0.58f, r,
                        0xFFFBBF24, 0xFFB45309, 0xFFFDE68A, playerAccent, 0xFF0F172A, PsSymbol.NONE, false);
                addCircle(BTN_TR, "HP", anchorX + stepX, cy - rowGap * 0.52f, r,
                        0xFFF87171, 0xFFB91C1C, 0xFFFCA5A5, playerAccent, 0xFFFFFFFF, PsSymbol.NONE, false);
                addCircle(BTN_SOUTH, "LK", anchorX - stepX, cy + rowGap * 0.54f, r,
                        0xFF34D399, 0xFF047857, 0xFF6EE7B7, playerAccent, 0xFF0F172A, PsSymbol.NONE, false);
                addCircle(BTN_EAST, "MK", anchorX, cy + rowGap * 0.40f, r,
                        0xFFC084FC, 0xFF7E22CE, 0xFFE9D5FF, playerAccent, 0xFFFFFFFF, PsSymbol.NONE, false);
                addCircle(BTN_TL, "HK", anchorX + stepX, cy + rowGap * 0.46f, r,
                        0xFFFB923C, 0xFFC2410C, 0xFFFED7AA, playerAccent, 0xFF0F172A, PsSymbol.NONE, false);
                break;
            }
            case NEOGEO: {
                float r = landscape ? spread * 0.38f : spread * 0.35f;
                float stepX = r * 2.25f;
                float startX = cx - stepX * 1.45f;
                addCircle(BTN_SOUTH, "A", startX, cy + r * 0.95f, r,
                        0xFFEF4444, 0xFF991B1B, 0xFFFCA5A5, playerAccent, 0xFFFFFFFF, PsSymbol.NONE, false);
                addCircle(BTN_EAST, "B", startX + stepX, cy - r * 0.05f, r,
                        0xFFFACC15, 0xFFA16207, 0xFFFEF08A, playerAccent, 0xFF0F172A, PsSymbol.NONE, false);
                addCircle(BTN_NORTH, "C", startX + stepX * 2f, cy - r * 0.55f, r,
                        0xFF22C55E, 0xFF15803D, 0xFF86EFAC, playerAccent, 0xFFFFFFFF, PsSymbol.NONE, false);
                addCircle(BTN_WEST, "D", startX + stepX * 3f, cy - r * 0.25f, r,
                        0xFF3B82F6, 0xFF1D4ED8, 0xFF93C5FD, playerAccent, 0xFFFFFFFF, PsSymbol.NONE, false);
                break;
            }
            case GENESIS: {
                float rBig = landscape ? spread * 0.38f : spread * 0.35f;
                float rSm = rBig * 0.75f;
                float stepX = rBig * 2.48f;
                float rowGap = rBig * 2.75f;
                float anchorX = cx - rBig * 0.12f;
                addCircle(BTN_TL, "X", anchorX - stepX, cy - rowGap * 0.44f, rSm,
                        0xFF475569, 0xFF1E293B, 0xFF94A3B8, playerAccent, 0xFFF1F5F9, PsSymbol.NONE, false);
                addCircle(BTN_WEST, "Y", anchorX, cy - rowGap * 0.58f, rSm,
                        0xFF475569, 0xFF1E293B, 0xFF94A3B8, playerAccent, 0xFFF1F5F9, PsSymbol.NONE, false);
                addCircle(BTN_TR, "Z", anchorX + stepX, cy - rowGap * 0.52f, rSm,
                        0xFF475569, 0xFF1E293B, 0xFF94A3B8, playerAccent, 0xFFF1F5F9, PsSymbol.NONE, false);

                addCircle(BTN_NORTH, "A", anchorX - stepX, cy + rowGap * 0.50f, rBig,
                        playerAccent, playerDark, playerRim, playerAccent, 0xFFFFFFFF, PsSymbol.NONE, false);
                addCircle(BTN_SOUTH, "B", anchorX, cy + rowGap * 0.32f, rBig,
                        playerAccent, playerDark, playerRim, playerAccent, 0xFFFFFFFF, PsSymbol.NONE, false);
                addCircle(BTN_EAST, "C", anchorX + stepX, cy + rowGap * 0.22f, rBig,
                        playerAccent, playerDark, playerRim, playerAccent, 0xFFFFFFFF, PsSymbol.NONE, false);
                break;
            }
            case NES: {
                float r = btnR * 1.15f;
                float dx = r * 1.38f;
                float dy = r * 0.32f;
                int txt = (playerSlot == 4) ? 0xFF0F172A : 0xFFFFFFFF;
                addCircle(BTN_SOUTH, "B", cx - dx, cy + dy + r * 0.35f, r,
                        playerAccent, playerDark, playerRim, playerAccent, txt, PsSymbol.NONE, false);
                addCircle(BTN_EAST, "A", cx + dx, cy - dy + r * 0.35f, r,
                        playerAccent, playerDark, playerRim, playerAccent, txt, PsSymbol.NONE, false);
                // Botones Turbo encima de B y A
                float tr = r * 0.66f;
                addCircle(BTN_SOUTH, "B-T", cx - dx, cy + dy - r * 1.55f, tr,
                        0xFF1F2937, 0xFF0F172A, playerRim, playerAccent, playerRim, PsSymbol.NONE, true);
                addCircle(BTN_EAST, "A-T", cx + dx, cy - dy - r * 1.55f, tr,
                        0xFF1F2937, 0xFF0F172A, playerRim, playerAccent, playerRim, PsSymbol.NONE, true);
                break;
            }
            case GBA:
            case GB:
            case PCE:
            case NGP:
            case LYNX:
            case SMS: {
                float r = btnR * 1.18f;
                float dx = r * 1.38f;
                float dy = r * 0.38f;
                String lblLeft = (profile == ConsoleProfile.PCE) ? "II" : (profile == ConsoleProfile.SMS ? "1" : "B");
                String lblRight = (profile == ConsoleProfile.PCE) ? "I" : (profile == ConsoleProfile.SMS ? "2" : "A");
                if (profile == ConsoleProfile.NGP || profile == ConsoleProfile.LYNX) {
                    lblLeft = "A";
                    lblRight = "B";
                }
                int txt = (playerSlot == 4) ? 0xFF0F172A : 0xFFFFFFFF;
                addCircle(BTN_SOUTH, lblLeft, cx - dx, cy + dy, r,
                        playerAccent, playerDark, playerRim, playerAccent, txt, PsSymbol.NONE, false);
                addCircle(BTN_EAST, lblRight, cx + dx, cy - dy, r,
                        playerAccent, playerDark, playerRim, playerAccent, txt, PsSymbol.NONE, false);
                break;
            }
            case N64: {
                float sp = spread * 0.96f;
                addCircle(BTN_SOUTH, "A", cx - sp * 0.45f, cy + sp * 0.65f, btnR * 1.05f,
                        0xFF3B82F6, 0xFF1D4ED8, 0xFF93C5FD, playerAccent, 0xFFFFFFFF, PsSymbol.NONE, false);
                addCircle(BTN_EAST, "B", cx - sp * 0.95f, cy - sp * 0.20f, btnR * 0.98f,
                        0xFF22C55E, 0xFF15803D, 0xFF86EFAC, playerAccent, 0xFFFFFFFF, PsSymbol.NONE, false);
                addCircle(BTN_WEST, "C^", cx + sp * 0.45f, cy - sp * 0.85f, btnR * 0.78f,
                        0xFFFACC15, 0xFFA16207, 0xFFFEF08A, playerAccent, 0xFF0F172A, PsSymbol.NONE, false);
                addCircle(BTN_NORTH, "C<", cx + sp * 0.10f, cy - sp * 0.05f, btnR * 0.78f,
                        0xFFFACC15, 0xFFA16207, 0xFFFEF08A, playerAccent, 0xFF0F172A, PsSymbol.NONE, false);
                addCircle(BTN_TR2, "Cv", cx + sp * 0.95f, cy + sp * 0.30f, btnR * 0.78f,
                        0xFFFACC15, 0xFFA16207, 0xFFFEF08A, playerAccent, 0xFF0F172A, PsSymbol.NONE, false);
                break;
            }
            case DREAMCAST:
            case WSWAN:
            case MSX: {
                float sp = spread * 0.96f;
                addCircle(BTN_WEST, (profile == ConsoleProfile.MSX) ? "2" : "Y", cx, cy - sp, btnR,
                        0xFF60A5FA, 0xFF1D4ED8, 0xFF93C5FD, playerAccent, 0xFFFFFFFF, PsSymbol.NONE, false);
                addCircle(BTN_NORTH, (profile == ConsoleProfile.MSX) ? "1" : "X", cx - sp, cy, btnR,
                        0xFF4ADE80, 0xFF15803D, 0xFF86EFAC, playerAccent, 0xFF0F172A, PsSymbol.NONE, false);
                addCircle(BTN_EAST, (profile == ConsoleProfile.MSX) ? "F2" : "B", cx + sp, cy, btnR,
                        0xFFF87171, 0xFFB91C1C, 0xFFFCA5A5, playerAccent, 0xFFFFFFFF, PsSymbol.NONE, false);
                addCircle(BTN_SOUTH, (profile == ConsoleProfile.MSX) ? "F1" : "A", cx, cy + sp, btnR,
                        0xFFFACC15, 0xFFB45309, 0xFFFEF08A, playerAccent, 0xFF0F172A, PsSymbol.NONE, false);
                break;
            }
            case ATARI: {
                float r = btnR * 1.48f;
                int txt = (playerSlot == 4) ? 0xFF0F172A : 0xFFFFFFFF;
                addCircle(BTN_SOUTH, "FIRE", cx, cy, r,
                        playerAccent, playerDark, playerRim, playerAccent, txt, PsSymbol.NONE, false);
                break;
            }
            case PSP:
            case PS1: {
                float sp = spread * 0.96f;
                addCircle(BTN_WEST, "", cx, cy - sp, btnR,
                        0xFF1E293B, 0xFF0F172A, 0xFF34D399, playerAccent, 0xFF34D399, PsSymbol.TRIANGLE, false);
                addCircle(BTN_NORTH, "", cx - sp, cy, btnR,
                        0xFF1E293B, 0xFF0F172A, 0xFFF472B6, playerAccent, 0xFFF472B6, PsSymbol.SQUARE, false);
                addCircle(BTN_EAST, "", cx + sp, cy, btnR,
                        0xFF1E293B, 0xFF0F172A, 0xFFF87171, playerAccent, 0xFFF87171, PsSymbol.CIRCLE, false);
                addCircle(BTN_SOUTH, "", cx, cy + sp, btnR,
                        0xFF1E293B, 0xFF0F172A, 0xFF38BDF8, playerAccent, 0xFF38BDF8, PsSymbol.CROSS, false);
                break;
            }
            case SNES:
            default: {
                float sp = spread * 0.96f;
                addCircle(BTN_WEST, "X", cx, cy - sp, btnR,
                        0xFF60A5FA, 0xFF1D4ED8, 0xFF93C5FD, playerAccent, 0xFFFFFFFF, PsSymbol.NONE, false);
                addCircle(BTN_NORTH, "Y", cx - sp, cy, btnR,
                        0xFF4ADE80, 0xFF15803D, 0xFF86EFAC, playerAccent, 0xFF0F172A, PsSymbol.NONE, false);
                addCircle(BTN_EAST, "A", cx + sp, cy, btnR,
                        0xFFF87171, 0xFFB91C1C, 0xFFFCA5A5, playerAccent, 0xFFFFFFFF, PsSymbol.NONE, false);
                addCircle(BTN_SOUTH, "B", cx, cy + sp, btnR,
                        0xFFFACC15, 0xFFB45309, 0xFFFEF08A, playerAccent, 0xFF0F172A, PsSymbol.NONE, false);
                break;
            }
        }
    }

    private void addCircle(int code, String label, float cx, float cy, float r,
                           int colorTop, int colorEdge, int rimColor, int outerRingColor,
                           int textColor, PsSymbol sym, boolean turbo) {
        PadButton b = new PadButton(code, label, BtnShape.CIRCLE, colorTop, colorEdge,
                rimColor, outerRingColor, textColor, sym, turbo);
        b.cx = cx;
        b.cy = cy;
        b.radius = r;
        b.hitRadius = r * 1.15f;
        buttons.add(b);
    }

    private void addShoulder(int code, String label, float cx, float cy, float w, float h) {
        addPill(code, label, cx, cy, w, h, 0xFF1E293B, 0xFF0F172A, playerAccent, playerAccent);
    }

    private void addSystemPill(int code, String label, float cx, float cy, float w, float h, boolean highlight) {
        int rim = highlight ? playerAccent : (code == BTN_MODE ? 0xFF38BDF8 : 0xFF64748B);
        int txt = highlight ? playerRim : (code == BTN_MODE ? 0xFF38BDF8 : 0xFFCBD5E1);
        addPill(code, label, cx, cy, w, h, 0xFF182234, 0xFF0E1420, rim, txt);
    }

    private void addPill(int code, String label, float cx, float cy, float w, float h,
                         int colorTop, int colorEdge, int rimColor, int textColor) {
        PadButton b = new PadButton(code, label, BtnShape.PILL, colorTop, colorEdge,
                rimColor, playerAccent, textColor, PsSymbol.NONE, false);
        b.cx = cx;
        b.cy = cy;
        b.bounds.set(cx - w * 0.5f, cy - h * 0.5f, cx + w * 0.5f, cy + h * 0.5f);
        buttons.add(b);
    }

    // ------------------------------------------------------------------------------------------
    // Stick derecho, L3 / R3 y personalizacion
    // ------------------------------------------------------------------------------------------

    /** El stick derecho aparece por defecto en PlayStation; el usuario puede activarlo o quitarlo en cualquier consola. */
    private boolean resolveRightStick() {
        if (custom != null && custom.rightStick == 1) return true;
        if (custom != null && custom.rightStick == 0) return false;
        return profile == ConsoleProfile.PS1;
    }

    /**
     * Pone el stick derecho y los botones L3 / R3 (el clic de cada stick, BTN_THUMBL / BTN_THUMBR).
     * L3 solo existe si hay stick izquierdo en pantalla.
     */
    private void layoutDualStick(int w, int h, boolean landscape, float minDim) {
        rStickRadius = minDim * (landscape ? 0.155f : 0.145f);
        rStickCx = landscape ? w * 0.60f : w * 0.69f;
        rStickCy = landscape ? h * 0.80f : h * 0.84f;
        float clickR = rStickRadius * 0.30f;
        addCircle(BTN_THUMBR, "R3", rStickCx + rStickRadius * 1.45f, rStickCy, clickR,
                0xFF1E293B, 0xFF0F172A, playerRim, playerAccent, 0xFFF1F5F9, PsSymbol.NONE, false);
        if (leftMode == LeftControlMode.DUAL_PS1) {
            addCircle(BTN_THUMBL, "L3", stickCx - stickRadius * 1.45f, stickCy, clickR,
                    0xFF1E293B, 0xFF0F172A, playerRim, playerAccent, 0xFFF1F5F9, PsSymbol.NONE, false);
        }
    }

    /** Da a cada boton una clave estable (codigo, etiqueta y repeticion) para guardar sus ajustes. */
    private void assignKeys() {
        Map<String, Integer> seen = new HashMap<>();
        for (PadButton b : buttons) {
            String base = b.code + ":" + b.label;
            Integer n = seen.get(base);
            int occ = n == null ? 0 : n;
            seen.put(base, occ + 1);
            b.key = base + "#" + occ;
        }
    }

    /** Aplica los ajustes del usuario sobre la distribucion de fabrica (posicion, tamano, oculto, funcion, turbo). */
    private void applyCustomization(int w, int h) {
        dpadHidden = false;
        stickHidden = false;
        rStickHidden = false;
        if (custom == null) return;
        for (PadButton b : buttons) {
            PadCustomization.Item it = custom.peek(b.key);
            if (it == null) continue;
            b.hidden = it.hidden;
            if (it.mapCode > 0) b.sendCode = it.mapCode;
            if (it.turbo >= 0) b.turboOverride = it.turbo == 1;
            float ox = it.dx * w;
            float oy = it.dy * h;
            b.cx += ox;
            b.cy += oy;
            if (b.shape == BtnShape.CIRCLE) {
                b.radius *= it.scale;
                b.hitRadius = b.radius * 1.15f;
            } else {
                float hw = b.bounds.width() * it.scale * 0.5f;
                float hh = b.bounds.height() * it.scale * 0.5f;
                b.bounds.set(b.cx - hw, b.cy - hh, b.cx + hw, b.cy + hh);
            }
        }
        PadCustomization.Item d = custom.peek("dpad");
        if (d != null) {
            dpadHidden = d.hidden;
            dpadCx += d.dx * w;
            dpadCy += d.dy * h;
            dpadRadius *= d.scale;
        }
        PadCustomization.Item s = custom.peek("stick");
        if (s != null) {
            stickHidden = s.hidden;
            stickCx += s.dx * w;
            stickCy += s.dy * h;
            stickRadius *= s.scale;
        }
        PadCustomization.Item r = custom.peek("rstick");
        if (r != null && rightStickOn) {
            rStickHidden = r.hidden;
            rStickCx += r.dx * w;
            rStickCy += r.dy * h;
            rStickRadius *= r.scale;
        }
    }

    private void relayout() {
        rebuildLayout(getWidth(), getHeight());
        invalidate();
    }

    public void setEditListener(EditListener l) {
        this.editListener = l;
    }

    public boolean isEditMode() {
        return editMode;
    }

    public boolean isRightStickOn() {
        return rightStickOn;
    }

    /** Entra o sale del modo personalizar (mover, agrandar, ocultar y reasignar botones). */
    public void setEditMode(boolean on) {
        if (editMode == on) return;
        releaseAll();
        editMode = on;
        selectedKey = null;
        editDragging = false;
        notifySelection();
        invalidate();
    }

    private boolean selectedIsButton() {
        return findByKey(selectedKey) != null;
    }

    private PadButton findByKey(String key) {
        if (key == null) return null;
        for (PadButton b : buttons) {
            if (key.equals(b.key)) return b;
        }
        return null;
    }

    private String codeName(int code) {
        switch (code) {
            case 304: return getContext().getString(R.string.pad_btn_b);
            case 305: return getContext().getString(R.string.pad_btn_a);
            case 307: return getContext().getString(R.string.pad_btn_x);
            case 308: return getContext().getString(R.string.pad_btn_y);
            case 310: return "L1";
            case 311: return "R1";
            case 312: return "L2";
            case 313: return "R2";
            case 314: return "Select";
            case 315: return "Start";
            case 316: return "Menu";
            case 317: return "L3";
            case 318: return "R3";
            default: return getContext().getString(R.string.pad_btn_generic, code);
        }
    }

    private String describeSelection() {
        if (selectedKey == null) return getContext().getString(R.string.pad_select_hint);
        PadButton b = findByKey(selectedKey);
        if (b != null) {
            String s = getContext().getString(R.string.pad_desc_button, b.label, codeName(b.sendCode));
            if (b.isTurbo()) s += getContext().getString(R.string.pad_desc_turbo);
            if (b.hidden) s += getContext().getString(R.string.pad_desc_hidden);
            return s;
        }
        PadCustomization.Item it = custom.peek(selectedKey);
        Context cx = getContext();
        String name = "dpad".equals(selectedKey) ? cx.getString(leftMode == LeftControlMode.ARCADE_STICK ? R.string.pad_joystick : R.string.pad_dpad)
                : cx.getString("stick".equals(selectedKey) ? R.string.pad_left_stick : R.string.pad_right_stick);
        return name + (it != null && it.hidden ? cx.getString(R.string.pad_desc_hidden_paren) : "");
    }

    private void notifySelection() {
        if (editListener != null) editListener.onSelectionChanged(describeSelection(), selectedIsButton());
    }

    /** Cambia el tamano del elemento elegido (factor 1.15 agranda, 0.87 achica). */
    public void editScale(float factor) {
        if (selectedKey == null) return;
        PadCustomization.Item it = custom.edit(selectedKey);
        it.scale = PadCustomization.clamp(it.scale * factor, PadCustomization.MIN_SCALE, PadCustomization.MAX_SCALE);
        custom.save();
        relayout();
    }

    /** Oculta o vuelve a mostrar el elemento elegido (en modo personalizar los ocultos se ven apagados). */
    public void editToggleHidden() {
        if (selectedKey == null) return;
        PadCustomization.Item it = custom.edit(selectedKey);
        it.hidden = !it.hidden;
        custom.save();
        relayout();
        notifySelection();
    }

    /** Cambia la funcion del boton elegido para que envie otro boton del mando. */
    public void editRemap(int code) {
        PadButton b = findByKey(selectedKey);
        if (b == null) return;
        PadCustomization.Item it = custom.edit(selectedKey);
        it.mapCode = (code == b.code) ? -1 : code;
        custom.save();
        relayout();
        notifySelection();
    }

    /** Enciende o apaga el turbo (repeticion rapida) del boton elegido. */
    public void editToggleTurbo() {
        PadButton b = findByKey(selectedKey);
        if (b == null) return;
        PadCustomization.Item it = custom.edit(selectedKey);
        it.turbo = b.isTurbo() ? 0 : 1;
        custom.save();
        relayout();
        notifySelection();
    }

    /** Agrega o quita el stick derecho (con sus botones L3 y R3) en esta consola y orientacion. */
    public void editToggleRightStick() {
        custom.rightStick = rightStickOn ? 0 : 1;
        selectedKey = null;
        custom.save();
        relayout();
        notifySelection();
    }

    /** Devuelve esta consola y orientacion a la distribucion de fabrica. */
    public void editReset() {
        custom.reset();
        selectedKey = null;
        relayout();
        notifySelection();
    }

    private RectF elementBounds(String key) {
        PadButton b = findByKey(key);
        if (b != null) {
            if (b.shape == BtnShape.CIRCLE) {
                editRect.set(b.cx - b.radius, b.cy - b.radius, b.cx + b.radius, b.cy + b.radius);
                return editRect;
            }
            editRect.set(b.bounds);
            return editRect;
        }
        if ("dpad".equals(key)) {
            float r = dpadRadius * 1.12f;
            editRect.set(dpadCx - r, dpadCy - r, dpadCx + r, dpadCy + r);
            return editRect;
        }
        if ("stick".equals(key)) {
            float r = stickRadius * 1.12f;
            editRect.set(stickCx - r, stickCy - r, stickCx + r, stickCy + r);
            return editRect;
        }
        float r = rStickRadius * 1.12f;
        editRect.set(rStickCx - r, rStickCy - r, rStickCx + r, rStickCy + r);
        return editRect;
    }

    /** Elemento bajo el dedo en modo personalizar: boton, stick derecho, stick izquierdo o cruceta (incluye los ocultos). */
    private String elementAt(float x, float y) {
        for (int i = buttons.size() - 1; i >= 0; i--) {
            PadButton b = buttons.get(i);
            if (b.contains(x, y)) return b.key;
        }
        if (rightStickOn && Math.hypot(x - rStickCx, y - rStickCy) <= rStickRadius * 1.24f) return "rstick";
        if (leftMode == LeftControlMode.DUAL_PS1 && Math.hypot(x - stickCx, y - stickCy) <= stickRadius * 1.24f) return "stick";
        if (Math.hypot(x - dpadCx, y - dpadCy) <= dpadRadius * 1.22f) return "dpad";
        return null;
    }

    private boolean handleEditTouch(MotionEvent ev) {
        switch (ev.getActionMasked()) {
            case MotionEvent.ACTION_DOWN: {
                float x = ev.getX();
                float y = ev.getY();
                selectedKey = elementAt(x, y);
                editLastX = x;
                editLastY = y;
                editDragging = selectedKey != null;
                notifySelection();
                invalidate();
                return true;
            }
            case MotionEvent.ACTION_MOVE: {
                if (editDragging && selectedKey != null && getWidth() > 0 && getHeight() > 0) {
                    float x = ev.getX();
                    float y = ev.getY();
                    PadCustomization.Item it = custom.edit(selectedKey);
                    it.dx = PadCustomization.clamp(it.dx + (x - editLastX) / getWidth(), -1f, 1f);
                    it.dy = PadCustomization.clamp(it.dy + (y - editLastY) / getHeight(), -1f, 1f);
                    editLastX = x;
                    editLastY = y;
                    relayout();
                }
                return true;
            }
            case MotionEvent.ACTION_UP:
            case MotionEvent.ACTION_CANCEL: {
                if (editDragging) custom.save();
                editDragging = false;
                return true;
            }
            default:
                return true;
        }
    }

    private void drawEditOverlay(Canvas canvas, int w, int h) {
        paintSubText.setTextSize(Math.max(24f, h * 0.028f));
        paintSubText.setColor(0xFF94A3B8);
        if (editHintText == null) editHintText = getContext().getString(R.string.edit_overlay);
        canvas.drawText(editHintText, w * 0.5f, h * 0.075f, paintSubText);
        if (selectedKey == null) return;
        RectF r = elementBounds(selectedKey);
        r.inset(-10f, -10f);
        paintStroke.setStrokeWidth(4f);
        paintStroke.setColor(0xFFFACC15);
        canvas.drawRoundRect(r, 18f, 18f, paintStroke);
    }

    private void drawRightStick(Canvas canvas) {
        paintFill.setColor(0xFF0E1420);
        canvas.drawCircle(rStickCx, rStickCy, rStickRadius * 1.12f, paintFill);
        paintStroke.setStrokeWidth(2.8f);
        paintStroke.setColor(withAlpha(playerAccent, 130));
        canvas.drawCircle(rStickCx, rStickCy, rStickRadius * 1.12f, paintStroke);

        boolean moved = curRAxisX != 0 || curRAxisY != 0;
        float knobR = rStickRadius * 0.60f;
        paintShadow.setColor(0x55000000);
        canvas.drawCircle(rKnobX, rKnobY + 4f, knobR, paintShadow);
        paintGrad.setShader(gradRKnob.get(rKnobX - knobR * 0.25f, rKnobY - knobR * 0.25f, knobR * 1.1f,
                0xFF334155, 0xFF151D2B));
        canvas.drawCircle(rKnobX, rKnobY, knobR, paintGrad);
        paintGrad.setShader(null);
        paintStroke.setStrokeWidth(3f);
        paintStroke.setColor(moved ? playerRim : withAlpha(playerAccent, 200));
        canvas.drawCircle(rKnobX, rKnobY, knobR, paintStroke);
    }

    private boolean updateRStickFromPoint(float x, float y) {
        float dx = x - rStickCx;
        float dy = y - rStickCy;
        float maxR = rStickRadius * 0.92f;
        float dist = (float) Math.hypot(dx, dy);
        if (dist > maxR && dist > 0f) {
            float k = maxR / dist;
            dx *= k;
            dy *= k;
        }
        rKnobX = rStickCx + dx;
        rKnobY = rStickCy + dy;
        float nx = maxR > 0f ? (dx / maxR) : 0f;
        float ny = maxR > 0f ? (dy / maxR) : 0f;
        if (Math.abs(nx) < 0.14f) nx = 0f;
        if (Math.abs(ny) < 0.14f) ny = 0f;
        return setRAxis(Math.round(nx * 32767f), Math.round(ny * 32767f));
    }

    private boolean setRAxis(int ax, int ay) {
        boolean released = (ax == 0 && ay == 0 && (curRAxisX != 0 || curRAxisY != 0));
        if (!released && Math.abs(ax - curRAxisX) < 1200 && Math.abs(ay - curRAxisY) < 1200) {
            return false;
        }
        curRAxisX = ax;
        curRAxisY = ay;
        if (client != null) client.sendPadAxis2(ax, ay);
        return true;
    }

    /** Garantiza cero solape entre hitboxes circulares de botones adyacentes. */
    private void computeSafeHitboxes() {
        for (int i = 0; i < buttons.size(); i++) {
            PadButton a = buttons.get(i);
            if (a.shape != BtnShape.CIRCLE) continue;
            float minDist = Float.MAX_VALUE;
            for (int j = 0; j < buttons.size(); j++) {
                if (i == j) continue;
                PadButton b = buttons.get(j);
                if (b.shape != BtnShape.CIRCLE) continue;
                float dist = (float) Math.hypot(a.cx - b.cx, a.cy - b.cy);
                if (dist < minDist) minDist = dist;
            }
            float maxSafe = minDist < Float.MAX_VALUE ? Math.max(a.radius * 0.95f, minDist * 0.48f) : a.radius * 1.15f;
            a.hitRadius = Math.min(a.radius * 1.15f, maxSafe);
        }
    }

    private void buildButtonShaders() {
        for (PadButton b : buttons) {
            if (b.shape == BtnShape.CIRCLE && b.radius > 1f) {
                b.gradNormal = new RadialGradient(
                        b.cx - b.radius * 0.25f, b.cy - b.radius * 0.28f, b.radius * 1.15f,
                        b.colorTop, b.colorEdge, Shader.TileMode.CLAMP);
                b.gradPressed = new RadialGradient(
                        b.cx, b.cy, b.radius * 1.05f,
                        b.rimColor, b.colorTop, Shader.TileMode.CLAMP);
            }
        }
    }

    @Override
    protected void onDraw(Canvas canvas) {
        super.onDraw(canvas);
        int w = getWidth();
        int h = getHeight();
        if (w <= 0 || h <= 0) return;

        drawChassis(canvas, w, h);
        // Los elementos ocultos solo se ven (apagados) en el modo personalizar.
        if (!dpadHidden || editMode) {
            int save = dpadHidden ? canvas.saveLayerAlpha(0, 0, w, h, 70) : -1;
            if (leftMode == LeftControlMode.ARCADE_STICK) {
                drawArcadeStick(canvas);
            } else {
                drawDpad(canvas, profile == ConsoleProfile.PS1,
                        profile == ConsoleProfile.GENESIS || profile == ConsoleProfile.SMS);
            }
            if (save >= 0) canvas.restoreToCount(save);
        }
        if (leftMode == LeftControlMode.DUAL_PS1 && (!stickHidden || editMode)) {
            int save = stickHidden ? canvas.saveLayerAlpha(0, 0, w, h, 70) : -1;
            drawAnalogStick(canvas);
            if (save >= 0) canvas.restoreToCount(save);
        }
        if (rightStickOn && (!rStickHidden || editMode)) {
            int save = rStickHidden ? canvas.saveLayerAlpha(0, 0, w, h, 70) : -1;
            drawRightStick(canvas);
            if (save >= 0) canvas.restoreToCount(save);
        }
        for (PadButton b : buttons) {
            if (b.hidden && !editMode) continue;
            int save = b.hidden ? canvas.saveLayerAlpha(0, 0, w, h, 70) : -1;
            drawButton(canvas, b);
            if (save >= 0) canvas.restoreToCount(save);
        }
        if (editMode) {
            drawEditOverlay(canvas, w, h);
        }
    }

    private void drawChassis(Canvas canvas, int w, int h) {
        float rad = Math.min(w, h) * 0.085f;
        paintFill.setColor(0xFF0E1420);
        canvas.drawRoundRect(shellOuter, rad, rad, paintFill);
        paintStroke.setStrokeWidth(3.5f);
        paintStroke.setColor(withAlpha(playerAccent, 140));
        canvas.drawRoundRect(shellOuter, rad, rad, paintStroke);

        paintFill.setColor(0xFF0A0E17);
        canvas.drawRoundRect(shellInner, rad * 0.78f, rad * 0.78f, paintFill);
        paintStroke.setStrokeWidth(2f);
        paintStroke.setColor(0xFF1F2B3E);
        canvas.drawRoundRect(shellInner, rad * 0.78f, rad * 0.78f, paintStroke);

        if (w > h && !hudBadge.isEmpty()) {
            float pillW = Math.min(w * 0.34f, 340f);
            float pillH = Math.max(26f, h * 0.068f);
            float cx = w * 0.5f;
            float cy = shellInner.top + pillH * 0.75f;
            RectF r = hudPill;
            r.set(cx - pillW * 0.5f, cy - pillH * 0.5f, cx + pillW * 0.5f, cy + pillH * 0.5f);
            paintFill.setColor(0xFF121A28);
            canvas.drawRoundRect(r, pillH * 0.5f, pillH * 0.5f, paintFill);
            paintStroke.setStrokeWidth(2.2f);
            paintStroke.setColor(withAlpha(playerAccent, 180));
            canvas.drawRoundRect(r, pillH * 0.5f, pillH * 0.5f, paintStroke);

            paintSubText.setTextSize(pillH * 0.44f);
            paintSubText.setColor(0xFFF1F5F9);
            Paint.FontMetrics fm = paintSubText.getFontMetrics();
            canvas.drawText(hudBadge, cx, cy - (fm.ascent + fm.descent) * 0.5f, paintSubText);
        }
    }

    private void drawArcadeStick(Canvas canvas) {
        octPath.reset();
        for (int k = 0; k < 8; k++) {
            double ang = Math.toRadians(22.5 + k * 45.0);
            float px = dpadCx + (float) Math.cos(ang) * dpadRadius * 1.12f;
            float py = dpadCy + (float) Math.sin(ang) * dpadRadius * 1.12f;
            if (k == 0) octPath.moveTo(px, py);
            else octPath.lineTo(px, py);
        }
        octPath.close();
        paintFill.setColor(0xFF121A29);
        canvas.drawPath(octPath, paintFill);
        paintStroke.setStrokeWidth(3f);
        paintStroke.setColor(withAlpha(playerAccent, 145));
        canvas.drawPath(octPath, paintStroke);

        paintFill.setColor(0xFF0A0E17);
        canvas.drawCircle(dpadCx, dpadCy, dpadRadius * 0.84f, paintFill);
        paintStroke.setStrokeWidth(2f);
        paintStroke.setColor(0xFF28354B);
        canvas.drawCircle(dpadCx, dpadCy, dpadRadius * 0.84f, paintStroke);

        // Guardapolvo y mastil segun curHatX / curHatY
        paintFill.setColor(0xFF1E293B);
        canvas.drawCircle(dpadCx, dpadCy, dpadRadius * 0.30f, paintFill);
        float offX = curHatX * dpadRadius * 0.34f;
        float offY = curHatY * dpadRadius * 0.34f;
        float bx = dpadCx + offX;
        float by = dpadCy + offY;

        paintStroke.setStrokeWidth(Math.max(8f, dpadRadius * 0.11f));
        paintStroke.setColor(0xFFCBD5E1);
        canvas.drawLine(dpadCx, dpadCy, bx, by, paintStroke);

        float ballR = dpadRadius * 0.42f;
        paintShadow.setColor(0x66000000);
        canvas.drawCircle(bx, by + 6f, ballR * 1.03f, paintShadow);

        paintGrad.setShader(gradDpadBall.get(bx - ballR * 0.3f, by - ballR * 0.3f, ballR * 1.2f,
                playerRim, playerDark));
        canvas.drawCircle(bx, by, ballR, paintGrad);
        paintGrad.setShader(null);
        paintStroke.setStrokeWidth(3f);
        paintStroke.setColor(playerRim);
        canvas.drawCircle(bx, by, ballR, paintStroke);
    }

    private void drawDpad(Canvas canvas, boolean segmented, boolean circularDisc) {
        paintFill.setColor(0xFF0E1420);
        canvas.drawCircle(dpadCx, dpadCy, dpadRadius * 1.12f, paintFill);
        paintStroke.setStrokeWidth(3f);
        paintStroke.setColor(withAlpha(playerAccent, 130));
        canvas.drawCircle(dpadCx, dpadCy, dpadRadius * 1.12f, paintStroke);

        if (circularDisc) {
            paintFill.setColor(0xFF1A2334);
            canvas.drawCircle(dpadCx, dpadCy, dpadRadius * 0.95f, paintFill);
            paintStroke.setStrokeWidth(2.5f);
            paintStroke.setColor(0xFF334155);
            canvas.drawCircle(dpadCx, dpadCy, dpadRadius * 0.95f, paintStroke);
        }

        float armHalf = dpadRadius * 0.34f;
        float armLen = dpadRadius * 0.92f;
        float corner = armHalf * 0.35f;

        if (segmented) {
            float d = dpadRadius * 0.56f;
            float sz = dpadRadius * 0.32f;
            dirX[0] = 0f; dirY[0] = -d;
            dirX[1] = 0f; dirY[1] = d;
            dirX[2] = -d; dirY[2] = 0f;
            dirX[3] = d; dirY[3] = 0f;
            dirAct[0] = curHatY < 0;
            dirAct[1] = curHatY > 0;
            dirAct[2] = curHatX < 0;
            dirAct[3] = curHatX > 0;
            for (int i = 0; i < 4; i++) {
                RectF r = segRect;
                r.set(dpadCx + dirX[i] - sz, dpadCy + dirY[i] - sz,
                        dpadCx + dirX[i] + sz, dpadCy + dirY[i] + sz);
                paintFill.setColor(dirAct[i] ? withAlpha(playerAccent, 90) : 0xFF1D273A);
                canvas.drawRoundRect(r, corner, corner, paintFill);
                paintStroke.setStrokeWidth(2.5f);
                paintStroke.setColor(dirAct[i] ? playerRim : 0xFF3E4E68);
                canvas.drawRoundRect(r, corner, corner, paintStroke);
            }
        } else {
            paintFill.setColor(0xFF1E283B);
            RectF hBar = armH;
            RectF vBar = armV;
            hBar.set(dpadCx - armLen, dpadCy - armHalf, dpadCx + armLen, dpadCy + armHalf);
            vBar.set(dpadCx - armHalf, dpadCy - armLen, dpadCx + armHalf, dpadCy + armLen);
            canvas.drawRoundRect(hBar, corner, corner, paintFill);
            canvas.drawRoundRect(vBar, corner, corner, paintFill);

            paintStroke.setStrokeWidth(2.5f);
            paintStroke.setColor(0xFF3E4E68);
            canvas.drawRoundRect(hBar, corner, corner, paintStroke);
            canvas.drawRoundRect(vBar, corner, corner, paintStroke);
            canvas.drawRect(dpadCx - armHalf + 2f, dpadCy - armHalf + 2f,
                    dpadCx + armHalf - 2f, dpadCy + armHalf - 2f, paintFill);
        }

        // Flechas direccionales + brillo del jugador al pulsar
        float off = dpadRadius * 0.65f;
        float tri = armHalf * 0.34f;
        drawTri(canvas, dpadCx, dpadCy - off, tri, 0, curHatY < 0);
        drawTri(canvas, dpadCx, dpadCy + off, tri, 1, curHatY > 0);
        drawTri(canvas, dpadCx - off, dpadCy, tri, 2, curHatX < 0);
        drawTri(canvas, dpadCx + off, dpadCy, tri, 3, curHatX > 0);

        paintFill.setColor(0xFF0E1420);
        canvas.drawCircle(dpadCx, dpadCy, armHalf * 0.45f, paintFill);
    }

    private void drawTri(Canvas canvas, float cx, float cy, float s, int dir, boolean active) {
        paintFill.setColor(active ? playerRim : withAlpha(playerAccent, 165));
        symbolPath.reset();
        if (dir == 0) {
            symbolPath.moveTo(cx, cy - s);
            symbolPath.lineTo(cx - s * 0.9f, cy + s * 0.65f);
            symbolPath.lineTo(cx + s * 0.9f, cy + s * 0.65f);
        } else if (dir == 1) {
            symbolPath.moveTo(cx, cy + s);
            symbolPath.lineTo(cx - s * 0.9f, cy - s * 0.65f);
            symbolPath.lineTo(cx + s * 0.9f, cy - s * 0.65f);
        } else if (dir == 2) {
            symbolPath.moveTo(cx - s, cy);
            symbolPath.lineTo(cx + s * 0.65f, cy - s * 0.9f);
            symbolPath.lineTo(cx + s * 0.65f, cy + s * 0.9f);
        } else {
            symbolPath.moveTo(cx + s, cy);
            symbolPath.lineTo(cx - s * 0.65f, cy - s * 0.9f);
            symbolPath.lineTo(cx - s * 0.65f, cy + s * 0.9f);
        }
        symbolPath.close();
        canvas.drawPath(symbolPath, paintFill);
    }

    private void drawAnalogStick(Canvas canvas) {
        paintFill.setColor(0xFF0E1420);
        canvas.drawCircle(stickCx, stickCy, stickRadius * 1.12f, paintFill);
        paintStroke.setStrokeWidth(2.8f);
        paintStroke.setColor(withAlpha(playerAccent, 130));
        canvas.drawCircle(stickCx, stickCy, stickRadius * 1.12f, paintStroke);

        boolean moved = curAxisX != 0 || curAxisY != 0;
        float knobR = stickRadius * 0.60f;
        paintShadow.setColor(0x55000000);
        canvas.drawCircle(stickKnobX, stickKnobY + 4f, knobR, paintShadow);

        paintGrad.setShader(gradStickKnob.get(stickKnobX - knobR * 0.25f, stickKnobY - knobR * 0.25f, knobR * 1.1f,
                0xFF334155, 0xFF151D2B));
        canvas.drawCircle(stickKnobX, stickKnobY, knobR, paintGrad);
        paintGrad.setShader(null);

        paintStroke.setStrokeWidth(3f);
        paintStroke.setColor(moved ? playerRim : withAlpha(playerAccent, 200));
        canvas.drawCircle(stickKnobX, stickKnobY, knobR, paintStroke);
    }

    private void drawButton(Canvas canvas, PadButton b) {
        boolean down = b.pressCount > 0;
        if (b.shape == BtnShape.CIRCLE) {
            // Anillo exterior con borde del jugador
            paintFill.setColor(0xFF0C121E);
            canvas.drawCircle(b.cx, b.cy, b.radius * 1.10f, paintFill);
            paintStroke.setStrokeWidth(2.2f);
            paintStroke.setColor(withAlpha(b.outerRingColor, down ? 255 : 135));
            canvas.drawCircle(b.cx, b.cy, b.radius * 1.10f, paintStroke);

            paintShadow.setColor(0x5A000000);
            canvas.drawCircle(b.cx, b.cy + (down ? 2f : 5f), b.radius * 0.94f, paintShadow);

            paintGrad.setShader(down ? b.gradPressed : b.gradNormal);
            canvas.drawCircle(b.cx, b.cy, b.radius * 0.94f, paintGrad);
            paintGrad.setShader(null);

            paintStroke.setStrokeWidth(down ? 4f : 2.8f);
            paintStroke.setColor(down ? b.rimColor : b.rimColor);
            canvas.drawCircle(b.cx, b.cy, b.radius * 0.94f, paintStroke);

            if (b.psSymbol != PsSymbol.NONE) {
                drawPsSymbol(canvas, b, down ? 0xFFFFFFFF : b.rimColor);
            } else {
                paintText.setTextSize(b.radius * (b.label.length() > 2 ? 0.50f : 0.68f));
                paintText.setColor(b.textColor);
                Paint.FontMetrics fm = paintText.getFontMetrics();
                float textY = b.cy - (fm.ascent + fm.descent) * 0.5f;
                canvas.drawText(b.label, b.cx, textY, paintText);
            }
        } else {
            float rad = Math.min(b.bounds.height() * 0.45f, 22f);
            paintShadow.setColor(0x55000000);
            RectF sh = shadowRect;
            sh.set(b.bounds.left, b.bounds.top + 3f, b.bounds.right, b.bounds.bottom + 4f);
            canvas.drawRoundRect(sh, rad, rad, paintShadow);

            paintFill.setColor(down ? b.rimColor : b.colorTop);
            canvas.drawRoundRect(b.bounds, rad, rad, paintFill);

            paintStroke.setStrokeWidth(down ? 3.5f : 2.5f);
            paintStroke.setColor(b.rimColor);
            canvas.drawRoundRect(b.bounds, rad, rad, paintStroke);

            paintSubText.setTextSize(b.bounds.height() * 0.38f);
            paintSubText.setColor(down ? 0xFF08101A : b.textColor);
            Paint.FontMetrics fm = paintSubText.getFontMetrics();
            float textY = b.bounds.centerY() - (fm.ascent + fm.descent) * 0.5f;
            canvas.drawText(b.label, b.bounds.centerX(), textY, paintSubText);
        }
    }

    private void drawPsSymbol(Canvas canvas, PadButton b, int color) {
        float s = b.radius * 0.42f;
        paintSymbol.setColor(color);
        paintSymbol.setStrokeWidth(Math.max(4f, b.radius * 0.11f));
        symbolPath.reset();
        switch (b.psSymbol) {
            case TRIANGLE:
                symbolPath.moveTo(b.cx, b.cy - s);
                symbolPath.lineTo(b.cx + s * 0.92f, b.cy + s * 0.78f);
                symbolPath.lineTo(b.cx - s * 0.92f, b.cy + s * 0.78f);
                symbolPath.close();
                canvas.drawPath(symbolPath, paintSymbol);
                break;
            case CIRCLE:
                canvas.drawCircle(b.cx, b.cy, s * 0.85f, paintSymbol);
                break;
            case CROSS:
                symbolPath.moveTo(b.cx - s * 0.72f, b.cy - s * 0.72f);
                symbolPath.lineTo(b.cx + s * 0.72f, b.cy + s * 0.72f);
                symbolPath.moveTo(b.cx + s * 0.72f, b.cy - s * 0.72f);
                symbolPath.lineTo(b.cx - s * 0.72f, b.cy + s * 0.72f);
                canvas.drawPath(symbolPath, paintSymbol);
                break;
            case SQUARE:
                canvas.drawRect(b.cx - s * 0.72f, b.cy - s * 0.72f,
                        b.cx + s * 0.72f, b.cy + s * 0.72f, paintSymbol);
                break;
            default:
                break;
        }
    }

    @Override
    public boolean onTouchEvent(MotionEvent ev) {
        int action = ev.getActionMasked();
        int idx = ev.getActionIndex();
        int pid = ev.getPointerId(idx);

        if (editMode) {
            if (getParent() != null) {
                getParent().requestDisallowInterceptTouchEvent(true);
            }
            return handleEditTouch(ev);
        }

        if (getParent() != null) {
            getParent().requestDisallowInterceptTouchEvent(action != MotionEvent.ACTION_UP
                    && action != MotionEvent.ACTION_CANCEL);
        }

        switch (action) {
            case MotionEvent.ACTION_DOWN:
            case MotionEvent.ACTION_POINTER_DOWN: {
                float x = ev.getX(idx);
                float y = ev.getY(idx);
                PointerState ps = new PointerState();
                assignPointerTarget(ps, x, y);
                pointers.put(pid, ps);
                invalidate();
                return true;
            }
            case MotionEvent.ACTION_MOVE: {
                int count = ev.getPointerCount();
                boolean changed = false;
                for (int i = 0; i < count; i++) {
                    int id = ev.getPointerId(i);
                    PointerState ps = pointers.get(id);
                    if (ps == null) continue;
                    float x = ev.getX(i);
                    float y = ev.getY(i);
                    if (ps.ownsDpad) {
                        changed |= updateDpadFromPoint(x, y);
                    } else if (ps.ownsStick) {
                        changed |= updateStickFromPoint(x, y);
                    } else if (ps.ownsRStick) {
                        changed |= updateRStickFromPoint(x, y);
                    } else {
                        PadButton hit = findButtonAt(x, y);
                        if (hit != ps.pressedButton) {
                            if (ps.pressedButton != null) {
                                decButton(ps.pressedButton);
                            }
                            ps.pressedButton = hit;
                            if (hit != null) {
                                incButton(hit);
                            }
                            changed = true;
                        }
                    }
                }
                if (changed) invalidate();
                return true;
            }
            case MotionEvent.ACTION_UP:
            case MotionEvent.ACTION_POINTER_UP: {
                PointerState ps = pointers.get(pid);
                if (ps != null) {
                    releasePointer(ps);
                    pointers.remove(pid);
                    invalidate();
                }
                return true;
            }
            case MotionEvent.ACTION_CANCEL: {
                releaseAll();
                return true;
            }
        }
        return super.onTouchEvent(ev);
    }

    private void assignPointerTarget(PointerState ps, float x, float y) {
        double distDpad = Math.hypot(x - dpadCx, y - dpadCy);
        double distStick = (leftMode == LeftControlMode.DUAL_PS1)
                ? Math.hypot(x - stickCx, y - stickCy)
                : Double.MAX_VALUE;
        boolean inStick = leftMode == LeftControlMode.DUAL_PS1 && !stickHidden && distStick <= stickRadius * 1.24f;
        boolean inDpad = !dpadHidden && distDpad <= dpadRadius * 1.22f;

        if (rightStickOn && !rStickHidden && Math.hypot(x - rStickCx, y - rStickCy) <= rStickRadius * 1.24f) {
            ps.ownsRStick = true;
            triggerHaptic();
            updateRStickFromPoint(x, y);
            return;
        }

        if (inStick && (!inDpad || distStick < distDpad)) {
            ps.ownsStick = true;
            triggerHaptic();
            updateStickFromPoint(x, y);
            return;
        }
        if (inDpad) {
            ps.ownsDpad = true;
            triggerHaptic();
            updateDpadFromPoint(x, y);
            return;
        }
        PadButton hit = findButtonAt(x, y);
        if (hit != null) {
            ps.pressedButton = hit;
            incButton(hit);
        }
    }

    private void releasePointer(PointerState ps) {
        if (ps.ownsDpad) {
            setHat(0, 0);
        }
        if (ps.ownsStick) {
            stickKnobX = stickCx;
            stickKnobY = stickCy;
            setAxis(0, 0);
        }
        if (ps.ownsRStick) {
            rKnobX = rStickCx;
            rKnobY = rStickCy;
            setRAxis(0, 0);
        }
        if (ps.pressedButton != null) {
            decButton(ps.pressedButton);
        }
    }

    private PadButton findButtonAt(float x, float y) {
        for (int i = buttons.size() - 1; i >= 0; i--) {
            PadButton b = buttons.get(i);
            if (!b.hidden && b.contains(x, y)) return b;
        }
        return null;
    }

    private void incButton(PadButton b) {
        b.pressCount++;
        if (b.isTurbo()) {
            triggerHaptic();
            if (!turboRunning) {
                turboRunning = true;
                turboHandler.post(turboTicker);
            }
            return;
        }
        Integer prev = activeCodeCounts.get(b.sendCode);
        int next = (prev == null ? 0 : prev) + 1;
        activeCodeCounts.put(b.sendCode, next);
        if (next == 1) {
            triggerHaptic();
            if (client != null) client.sendPadBtn(b.sendCode, true);
        }
    }

    private void decButton(PadButton b) {
        b.pressCount = Math.max(0, b.pressCount - 1);
        if (b.isTurbo()) {
            boolean stillHeld = false;
            for (PadButton other : buttons) {
                if (other.isTurbo() && other.sendCode == b.sendCode && other.pressCount > 0) {
                    stillHeld = true;
                    break;
                }
            }
            if (!stillHeld) {
                turboPhase.remove(b.sendCode);
                if (client != null && (!activeCodeCounts.containsKey(b.sendCode) || activeCodeCounts.get(b.sendCode) == 0)) {
                    client.sendPadBtn(b.sendCode, false);
                }
            }
            return;
        }
        Integer prev = activeCodeCounts.get(b.sendCode);
        int next = Math.max(0, (prev == null ? 0 : prev) - 1);
        activeCodeCounts.put(b.sendCode, next);
        if (next == 0 && (prev != null && prev > 0)) {
            if (client != null) client.sendPadBtn(b.sendCode, false);
        }
    }

    private boolean updateDpadFromPoint(float x, float y) {
        float dx = x - dpadCx;
        float dy = y - dpadCy;
        float dist = (float) Math.hypot(dx, dy);
        int hx = 0;
        int hy = 0;
        if (dist > dpadRadius * 0.22f) {
            double ang = Math.toDegrees(Math.atan2(dy, dx));
            if (ang >= -67.5 && ang <= 67.5) hx = 1;
            else if (ang >= 112.5 || ang <= -112.5) hx = -1;
            if (ang >= 22.5 && ang <= 157.5) hy = 1;
            else if (ang <= -22.5 && ang >= -157.5) hy = -1;
        }
        return setHat(hx, hy);
    }

    private boolean setHat(int hx, int hy) {
        if (hx == curHatX && hy == curHatY) return false;
        if (hx != 0 || hy != 0) triggerHaptic();
        curHatX = hx;
        curHatY = hy;
        if (client != null) client.sendPadHat(hx, hy);
        return true;
    }

    private boolean updateStickFromPoint(float x, float y) {
        float dx = x - stickCx;
        float dy = y - stickCy;
        float maxR = stickRadius * 0.92f;
        float dist = (float) Math.hypot(dx, dy);
        if (dist > maxR && dist > 0f) {
            float k = maxR / dist;
            dx *= k;
            dy *= k;
        }
        stickKnobX = stickCx + dx;
        stickKnobY = stickCy + dy;
        float nx = maxR > 0f ? (dx / maxR) : 0f;
        float ny = maxR > 0f ? (dy / maxR) : 0f;
        if (Math.abs(nx) < 0.14f) nx = 0f;
        if (Math.abs(ny) < 0.14f) ny = 0f;
        int ax = Math.round(nx * 32767f);
        int ay = Math.round(ny * 32767f);
        return setAxis(ax, ay);
    }

    private boolean setAxis(int ax, int ay) {
        boolean released = (ax == 0 && ay == 0 && (curAxisX != 0 || curAxisY != 0));
        if (!released && Math.abs(ax - curAxisX) < 1200 && Math.abs(ay - curAxisY) < 1200) {
            return false;
        }
        curAxisX = ax;
        curAxisY = ay;
        if (client != null) client.sendPadAxis(ax, ay);
        return true;
    }

    private void triggerHaptic() {
        if (hapticListener != null) {
            hapticListener.onPadHaptic();
        }
    }

    private static int withAlpha(int argb, int alpha) {
        return (argb & 0x00FFFFFF) | ((Math.max(0, Math.min(255, alpha))) << 24);
    }
}
