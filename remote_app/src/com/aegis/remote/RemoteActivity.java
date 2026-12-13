package com.aegis.remote;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ActivityNotFoundException;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.ActivityInfo;
import android.os.Bundle;
import android.os.SystemClock;
import android.os.Vibrator;
import android.speech.RecognizerIntent;
import android.text.Editable;
import android.text.TextWatcher;
import android.view.Gravity;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.View;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.InputMethodManager;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.SeekBar;
import android.widget.TextView;
import android.widget.Toast;

import java.util.ArrayList;
import java.util.Locale;

/** Control remoto Pro con Air Mouse por giroscopio, Trackpad real, teclado en vivo, voz y 4 pestanas. */
public class RemoteActivity extends Activity implements RemoteClient.Callback {

    private static final int REQ_VOICE = 301;
    private static final String PREFS = "aegis_remote_ui_prefs";
    private static final String KEY_GYRO_SENS = "gyro_sens";
    private static final String KEY_TP_SENS = "tp_sens";
    private static final String KEY_HAPTIC = "haptic_on";
    private static final String KEY_AUTO_LANDSCAPE = "auto_landscape";

    private final RemoteClient client = RemoteClient.getInstance();
    private AirMouseController airMouse;
    private Vibrator vibrator;
    private SharedPreferences uiPrefs;

    private View headerBar;
    private View modeSwitchBar;
    private View bottomNavBar;
    private View segTv;
    private View segArcade;
    private TextView txtSegTv;
    private TextView txtSegArcade;
    private TextView txtConsoleBadge;
    private TextView txtArcadeTitle;
    private TextView txtGyroStatus;
    private View btnGyroToggle;
    private View arcadeTopBar;
    private Button btnPadRotate;
    private Button btnLandProfile;
    private Button btnLandVertical;
    private Button btnLandTools;
    private Button btnLandCustomize;
    private PadEditBar padEditBar;
    private VirtualGamepadView virtualGamepad;
    private LinearLayout arcadeConsoleChips;

    private View panelControlTv;
    private View panelArcade;
    private View panelApps;
    private View panelSettings;
    private View keyboardDrawer;
    private LiveEditText edtLiveKb;

    private TextView txtNavControl;
    private TextView txtNavArcade;
    private TextView txtNavApps;
    private TextView txtNavSettings;

    private boolean hapticEnabled = true;
    private boolean autoLandscape = true;
    private float tpSensitivity = 1.5f;
    private boolean tvModeArcade = false;
    private boolean padLandscape = false;
    private boolean manualConsoleOverride = false;
    private String lastRemoteConsole = "tv";
    private int currentTab = 0;

    // Live keyboard state
    private String lastKbSnapshot = "";
    private boolean suppressKbWatcher = false;

    // Real HID trackpad state
    private float tpLastX;
    private float tpLastY;
    private float tpAccX;
    private float tpAccY;
    private float tpWheelAcc;
    private float tpTotalMove;
    private boolean tpMultiFinger = false;
    private long tpDownTime = 0L;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        client.setAppContext(this);
        if (!client.canResume()) {
            finish();
            return;
        }
        setContentView(R.layout.activity_remote);
        TabletLayout.apply(this);
        vibrator = (Vibrator) getSystemService(VIBRATOR_SERVICE);
        uiPrefs = getSharedPreferences(PREFS, MODE_PRIVATE);

        airMouse = new AirMouseController(this, client);
        hapticEnabled = uiPrefs.getBoolean(KEY_HAPTIC, true);
        autoLandscape = uiPrefs.getBoolean(KEY_AUTO_LANDSCAPE, true);
        float gyroSens = uiPrefs.getFloat(KEY_GYRO_SENS, 1.4f);
        tpSensitivity = uiPrefs.getFloat(KEY_TP_SENS, 1.5f);
        airMouse.setSensitivity(gyroSens);

        bindViews(gyroSens, tpSensitivity);
        selectTab(0);
        updateConsoleUi(client.getActiveConsole());
    }

    @Override
    protected void onResume() {
        super.onResume();
        client.setCallback(this);
        if (client.isConnected()) client.sendApps();
        // Mantener la pantalla encendida mientras se usa el mando.
        getWindow().addFlags(android.view.WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        // Reactiva el latido; si la conexion se cerro por estar en segundo plano, reconecta.
        if (!client.onAppForeground()) {
            finish();
            return;
        }
        if (client.isReconnecting()) {
            showReconnectBanner(getString(R.string.reconnect_lost));
        } else {
            hideReconnectBanner();
        }
        updateConsoleUi(client.getActiveConsole());
    }

    @Override
    protected void onPause() {
        super.onPause();
        getWindow().clearFlags(android.view.WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        if (isFinishing()) {
            // Atras / cerrar: no dejar la sesion viva ni "cerrada por segundo plano" colgada.
            client.disconnect();
        } else {
            client.onAppBackground();
        }
        if (airMouse != null && airMouse.isActive()) {
            airMouse.stop();
            updateGyroUi();
        }
        if (virtualGamepad != null) {
            virtualGamepad.releaseAll();
        }
    }

    @Override
    protected void onDestroy() {
        client.releaseCallback(this);
        super.onDestroy();
    }

    private void bindViews(float gyroSens, float tpSens) {
        headerBar = findViewById(R.id.header_bar);
        modeSwitchBar = findViewById(R.id.mode_switch_bar);
        bottomNavBar = findViewById(R.id.bottom_nav_bar);
        TextView txtEndpoint = findViewById(R.id.txt_remote_endpoint);
        txtEndpoint.setText(getString(R.string.remote_connected_to, client.getHostOnly()));
        txtConsoleBadge = findViewById(R.id.txt_console_badge);
        txtArcadeTitle = findViewById(R.id.txt_arcade_console_title);

        findViewById(R.id.btn_disconnect).setOnClickListener(v -> {
            client.disconnect();
            finish();
        });

        segTv = findViewById(R.id.seg_tv);
        segArcade = findViewById(R.id.seg_arcade);
        txtSegTv = findViewById(R.id.txt_seg_tv);
        txtSegArcade = findViewById(R.id.txt_seg_arcade);
        segTv.setOnClickListener(v -> {
            haptic();
            tvModeArcade = false;
            updateTopModeSwitch();
            client.sendMode("streaming");
            selectTab(0);
        });
        segArcade.setOnClickListener(v -> {
            haptic();
            tvModeArcade = true;
            updateTopModeSwitch();
            client.sendMode("arcade");
            selectTab(1);
        });
        updateTopModeSwitch();

        panelControlTv = findViewById(R.id.panel_control_tv);
        panelArcade = findViewById(R.id.panel_arcade);
        panelApps = findViewById(R.id.panel_apps);
        panelSettings = findViewById(R.id.panel_settings);
        keyboardDrawer = findViewById(R.id.keyboard_drawer);

        txtNavControl = findViewById(R.id.txt_nav_control);
        txtNavArcade = findViewById(R.id.txt_nav_arcade);
        txtNavApps = findViewById(R.id.txt_nav_apps);
        txtNavSettings = findViewById(R.id.txt_nav_settings);
        findViewById(R.id.nav_control).setOnClickListener(v -> selectTab(0));
        findViewById(R.id.nav_arcade).setOnClickListener(v -> selectTab(1));
        findViewById(R.id.nav_apps).setOnClickListener(v -> selectTab(2));
        findViewById(R.id.nav_settings).setOnClickListener(v -> selectTab(3));

        // Top 2x3 utility grid
        bindKey(R.id.btn_power, KeyEvent.KEYCODE_POWER);
        bindKey(R.id.btn_mute, KeyEvent.KEYCODE_VOLUME_MUTE);
        findViewById(R.id.btn_dock_top).setOnClickListener(v -> {
            haptic();
            client.sendDock("toggle");
        });
        bindKey(R.id.btn_top_home, KeyEvent.KEYCODE_HOME);
        bindKey(R.id.btn_top_back, KeyEvent.KEYCODE_BACK);
        findViewById(R.id.btn_top_settings).setOnClickListener(v -> {
            haptic();
            client.sendMode("settings");
        });

        // Navigation cluster: VOL | D-Pad | CH
        bindKey(R.id.btn_vol_up, KeyEvent.KEYCODE_VOLUME_UP);
        bindKey(R.id.btn_vol_down, KeyEvent.KEYCODE_VOLUME_DOWN);
        bindKey(R.id.btn_ch_up, KeyEvent.KEYCODE_CHANNEL_UP);
        bindKey(R.id.btn_ch_down, KeyEvent.KEYCODE_CHANNEL_DOWN);
        bindKey(R.id.btn_up, KeyEvent.KEYCODE_DPAD_UP);
        bindKey(R.id.btn_down, KeyEvent.KEYCODE_DPAD_DOWN);
        bindKey(R.id.btn_left, KeyEvent.KEYCODE_DPAD_LEFT);
        bindKey(R.id.btn_right, KeyEvent.KEYCODE_DPAD_RIGHT);
        bindKey(R.id.btn_ok, KeyEvent.KEYCODE_DPAD_CENTER);

        // Mid dock action + Media transport
        findViewById(R.id.btn_mid_dock).setOnClickListener(v -> {
            haptic();
            client.sendDock("toggle");
        });
        findViewById(R.id.btn_media_prev).setOnClickListener(v -> {
            haptic();
            client.sendMedia("prev");
        });
        findViewById(R.id.btn_media_play).setOnClickListener(v -> {
            haptic();
            client.sendMedia("play_pause");
        });
        findViewById(R.id.btn_media_next).setOnClickListener(v -> {
            haptic();
            client.sendMedia("next");
        });

        // Quick launch chips
        findViewById(R.id.btn_quick_games).setOnClickListener(v -> {
            haptic();
            client.sendMode("arcade");
        });
        bindLaunch(R.id.btn_quick_browser, "browser");

        // Controles web: atras, pestanas, zoom y teclas de video para el navegador de Aegis OS.
        View quickBrowser = findViewById(R.id.btn_quick_browser);
        if (quickBrowser != null && quickBrowser.getParent() instanceof LinearLayout) {
            float dens = getResources().getDisplayMetrics().density;
            LinearLayout quickRow = (LinearLayout) quickBrowser.getParent();
            Button webControls = new Button(this);
            webControls.setText(R.string.web_controls);
            webControls.setAllCaps(false);
            webControls.setBackgroundResource(R.drawable.bg_quick_chip);
            webControls.setTextSize(12f);
            webControls.setTextColor(getColor(R.color.text_primary));
            webControls.setPadding(Math.round(12 * dens), 0, Math.round(12 * dens), 0);
            LinearLayout.LayoutParams wlp = new LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.WRAP_CONTENT, Math.round(34 * dens));
            wlp.rightMargin = Math.round(8 * dens);
            webControls.setLayoutParams(wlp);
            webControls.setOnClickListener(v -> {
                haptic();
                ToolsDialogs.showBrowserTools(this, this::haptic);
            });
            quickRow.addView(webControls, quickRow.indexOfChild(quickBrowser) + 1);

            // Enviar a la TV: juegos, BIOS y fotos de fondo desde el celular.
            Button sendFile = new Button(this);
            sendFile.setText(R.string.send_to_tv);
            sendFile.setAllCaps(false);
            sendFile.setBackgroundResource(R.drawable.bg_quick_chip);
            sendFile.setTextSize(12f);
            sendFile.setTextColor(getColor(R.color.text_primary));
            sendFile.setPadding(Math.round(12 * dens), 0, Math.round(12 * dens), 0);
            LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.WRAP_CONTENT, Math.round(34 * dens));
            slp.rightMargin = Math.round(8 * dens);
            sendFile.setLayoutParams(slp);
            sendFile.setOnClickListener(v -> {
                haptic();
                FileSender.showMenu(this, this::haptic);
            });
            quickRow.addView(sendFile, quickRow.indexOfChild(webControls) + 1);
        }

        // Gyro Air Mouse + real HID trackpad
        btnGyroToggle = findViewById(R.id.btn_gyro_toggle);
        txtGyroStatus = findViewById(R.id.txt_gyro_status);
        btnGyroToggle.setOnClickListener(v -> toggleAirMouse());
        btnGyroToggle.setOnLongClickListener(v -> {
            if (airMouse != null) {
                airMouse.recenter();
                haptic();
                Toast.makeText(this, getString(R.string.cursor_recentered), Toast.LENGTH_SHORT).show();
                return true;
            }
            return false;
        });
        updateGyroUi();

        findViewById(R.id.btn_mouse_right).setOnClickListener(v -> {
            haptic();
            client.sendMouseClick(1);
        });
        setupRealTrackpad(findViewById(R.id.trackpad_surface));

        findViewById(R.id.btn_arcade_banner).setOnClickListener(v -> {
            haptic();
            tvModeArcade = true;
            updateTopModeSwitch();
            client.sendMode("arcade");
            selectTab(1);
        });

        findViewById(R.id.btn_voice_search).setOnClickListener(v -> launchVoiceSearch());
        findViewById(R.id.btn_open_keyboard).setOnClickListener(v -> setKeyboardDrawerOpen(true));

        setupLiveKeyboardDrawer();
        setupDynamicGamepad();
        populateAppsTab();
        setupSettingsTab(gyroSens, tpSens);
    }

    private void updateTopModeSwitch() {
        segTv.setSelected(!tvModeArcade);
        segArcade.setSelected(tvModeArcade);
        txtSegTv.setTextColor(getColor(!tvModeArcade ? R.color.accent_stream : R.color.text_secondary));
        txtSegArcade.setTextColor(getColor(tvModeArcade ? R.color.accent_arcade : R.color.text_secondary));
    }

    private void selectTab(int idx) {
        currentTab = idx;
        if (idx != 1 && virtualGamepad != null) {
            virtualGamepad.releaseAll();
        }
        if (idx != 1 && padLandscape) {
            setPadLandscape(false);
        }
        panelControlTv.setVisibility(idx == 0 ? View.VISIBLE : View.GONE);
        panelArcade.setVisibility(idx == 1 ? View.VISIBLE : View.GONE);
        panelApps.setVisibility(idx == 2 ? View.VISIBLE : View.GONE);
        if (idx == 2 && client.isConnected()) client.sendApps(); // lista al dia cada vez que se abre la pestana
        panelSettings.setVisibility(idx == 3 ? View.VISIBLE : View.GONE);
        if (idx != 0 && keyboardDrawer.getVisibility() == View.VISIBLE) {
            setKeyboardDrawerOpen(false);
        }

        txtNavControl.setTextColor(getColor(idx == 0 ? R.color.accent_stream : R.color.text_secondary));
        txtNavArcade.setTextColor(getColor(idx == 1 ? R.color.accent_arcade : R.color.text_secondary));
        txtNavApps.setTextColor(getColor(idx == 2 ? R.color.accent_stream : R.color.text_secondary));
        txtNavSettings.setTextColor(getColor(idx == 3 ? R.color.accent_stream : R.color.text_secondary));
    }

    private void toggleAirMouse() {
        haptic();
        if (airMouse.isActive()) {
            airMouse.stop();
        } else {
            if (!airMouse.isSupported()) {
                Toast.makeText(this, getString(R.string.no_gyro), Toast.LENGTH_SHORT).show();
                return;
            }
            if (!airMouse.start()) {
                Toast.makeText(this, getString(R.string.gyro_failed), Toast.LENGTH_SHORT).show();
            }
        }
        updateGyroUi();
    }

    private void updateGyroUi() {
        boolean on = airMouse != null && airMouse.isActive();
        btnGyroToggle.setSelected(on);
        txtGyroStatus.setText(getString(on ? R.string.gyro_on : R.string.gyro_off));
        txtGyroStatus.setTextColor(getColor(on ? R.color.accent_stream : R.color.text_primary));
    }

    private void setupRealTrackpad(final View pad) {
        pad.setOnTouchListener((v, ev) -> {
            int action = ev.getActionMasked();
            switch (action) {
                case MotionEvent.ACTION_DOWN:
                    tpLastX = ev.getX();
                    tpLastY = ev.getY();
                    tpAccX = 0f;
                    tpAccY = 0f;
                    tpWheelAcc = 0f;
                    tpTotalMove = 0f;
                    tpMultiFinger = false;
                    tpDownTime = SystemClock.uptimeMillis();
                    pad.getParent().requestDisallowInterceptTouchEvent(true);
                    return true;
                case MotionEvent.ACTION_POINTER_DOWN:
                    tpMultiFinger = true;
                    tpLastY = ev.getY(0);
                    return true;
                case MotionEvent.ACTION_MOVE:
                    float cx = ev.getX(0);
                    float cy = ev.getY(0);
                    float dx = cx - tpLastX;
                    float dy = cy - tpLastY;
                    tpLastX = cx;
                    tpLastY = cy;
                    tpTotalMove += (float) Math.hypot(dx, dy);

                    if (tpMultiFinger && ev.getPointerCount() >= 2) {
                        tpWheelAcc += dy * 0.08f;
                        int steps = (int) tpWheelAcc;
                        if (steps != 0) {
                            tpWheelAcc -= steps;
                            client.sendMouseWheel(-steps);
                        }
                    } else {
                        tpAccX += dx * tpSensitivity;
                        tpAccY += dy * tpSensitivity;
                        int ix = (int) tpAccX;
                        int iy = (int) tpAccY;
                        if (ix != 0 || iy != 0) {
                            tpAccX -= ix;
                            tpAccY -= iy;
                            client.sendMouseMove(ix, iy);
                        }
                    }
                    return true;
                case MotionEvent.ACTION_UP:
                case MotionEvent.ACTION_CANCEL:
                    pad.getParent().requestDisallowInterceptTouchEvent(false);
                    long dur = SystemClock.uptimeMillis() - tpDownTime;
                    if (action == MotionEvent.ACTION_UP && !tpMultiFinger && tpTotalMove < 18f && dur < 320L) {
                        haptic();
                        client.sendMouseClick(0);
                    }
                    return true;
            }
            return false;
        });
    }

    private void setupLiveKeyboardDrawer() {
        edtLiveKb = findViewById(R.id.edt_live_keyboard);
        findViewById(R.id.btn_kb_close).setOnClickListener(v -> setKeyboardDrawerOpen(false));

        edtLiveKb.setOnEmptyBackspaceListener(() -> {
            haptic();
            client.sendTextLive("del", "");
        });

        edtLiveKb.setOnEditorActionListener((tv, actionId, event) -> {
            if (actionId == EditorInfo.IME_ACTION_SEND
                    || actionId == EditorInfo.IME_ACTION_DONE
                    || (event != null && event.getKeyCode() == KeyEvent.KEYCODE_ENTER
                    && event.getAction() == KeyEvent.ACTION_DOWN)) {
                haptic();
                client.sendTextLive("enter", "");
                resetLiveEditText();
                return true;
            }
            return false;
        });

        edtLiveKb.addTextChangedListener(new TextWatcher() {
            @Override
            public void beforeTextChanged(CharSequence s, int start, int count, int after) {
            }

            @Override
            public void onTextChanged(CharSequence s, int start, int before, int count) {
            }

            @Override
            public void afterTextChanged(Editable s) {
                if (suppressKbWatcher) return;
                String curr = s.toString();
                if (curr.equals(lastKbSnapshot)) return;

                int cp = commonPrefixLen(lastKbSnapshot, curr);
                int dels = lastKbSnapshot.length() - cp;
                String added = curr.substring(cp);
                lastKbSnapshot = curr;

                for (int i = 0; i < dels; i++) {
                    client.sendTextLive("del", "");
                }
                if (!added.isEmpty()) {
                    client.sendTextLive("char", added);
                }
            }
        });

        findViewById(R.id.btn_kb_del).setOnClickListener(v -> {
            haptic();
            client.sendTextLive("del", "");
            Editable ed = edtLiveKb.getText();
            if (ed != null && ed.length() > 0) {
                suppressKbWatcher = true;
                ed.delete(ed.length() - 1, ed.length());
                lastKbSnapshot = ed.toString();
                suppressKbWatcher = false;
            }
        });
        findViewById(R.id.btn_kb_space).setOnClickListener(v -> {
            haptic();
            client.sendTextLive("space", "");
        });
        findViewById(R.id.btn_kb_esc).setOnClickListener(v -> {
            haptic();
            client.sendTextLive("esc", "");
        });
        findViewById(R.id.btn_kb_enter).setOnClickListener(v -> {
            haptic();
            client.sendTextLive("enter", "");
            resetLiveEditText();
        });
        findViewById(R.id.btn_kb_paste).setOnClickListener(v -> pasteClipboardLive());
        findViewById(R.id.btn_kb_clear_box).setOnClickListener(v -> resetLiveEditText());

        bindQuickText(R.id.btn_kb_com, ".com");
        bindQuickText(R.id.btn_kb_tv, ".tv");
        bindQuickText(R.id.btn_kb_yt, "youtube");
    }

    private void resetLiveEditText() {
        suppressKbWatcher = true;
        edtLiveKb.setText("");
        lastKbSnapshot = "";
        suppressKbWatcher = false;
    }

    private void pasteClipboardLive() {
        ClipboardManager cm = (ClipboardManager) getSystemService(CLIPBOARD_SERVICE);
        if (cm == null || !cm.hasPrimaryClip()) {
            Toast.makeText(this, getString(R.string.clipboard_empty), Toast.LENGTH_SHORT).show();
            return;
        }
        ClipData cd = cm.getPrimaryClip();
        if (cd == null || cd.getItemCount() == 0 || cd.getItemAt(0).getText() == null) return;
        String val = cd.getItemAt(0).getText().toString();
        if (!val.isEmpty()) {
            haptic();
            client.sendTextLive("paste", val);
            Toast.makeText(this, getString(R.string.clipboard_sent), Toast.LENGTH_SHORT).show();
        }
    }

    private void bindQuickText(int id, final String snippet) {
        findViewById(id).setOnClickListener(v -> {
            haptic();
            client.sendTextLive("char", snippet);
        });
    }

    private void setKeyboardDrawerOpen(boolean open) {
        keyboardDrawer.setVisibility(open ? View.VISIBLE : View.GONE);
        InputMethodManager imm = (InputMethodManager) getSystemService(INPUT_METHOD_SERVICE);
        if (open) {
            edtLiveKb.requestFocus();
            if (imm != null) imm.showSoftInput(edtLiveKb, InputMethodManager.SHOW_IMPLICIT);
        } else {
            if (imm != null) imm.hideSoftInputFromWindow(edtLiveKb.getWindowToken(), 0);
        }
    }

    private void launchVoiceSearch() {
        haptic();
        Intent i = new Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH);
        i.putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM);
        i.putExtra(RecognizerIntent.EXTRA_LANGUAGE, Locale.getDefault());
        i.putExtra(RecognizerIntent.EXTRA_PROMPT, getString(R.string.voice_prompt));
        try {
            startActivityForResult(i, REQ_VOICE);
        } catch (ActivityNotFoundException ex) {
            Toast.makeText(this, getString(R.string.no_voice), Toast.LENGTH_SHORT).show();
        }
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        super.onActivityResult(requestCode, resultCode, data);
        if (FileSender.handleResult(this, requestCode, resultCode, data)) return;
        if (requestCode == REQ_VOICE && resultCode == RESULT_OK && data != null) {
            ArrayList<String> matches = data.getStringArrayListExtra(RecognizerIntent.EXTRA_RESULTS);
            if (matches != null && !matches.isEmpty()) {
                String phrase = matches.get(0);
                client.sendTextLive("paste", phrase);
                client.sendTextLive("enter", "");
                Toast.makeText(this, getString(R.string.searching_for, phrase), Toast.LENGTH_SHORT).show();
            }
        }
    }

    private void setupDynamicGamepad() {
        virtualGamepad = findViewById(R.id.virtual_gamepad);
        arcadeTopBar = findViewById(R.id.arcade_top_bar);
        arcadeConsoleChips = findViewById(R.id.arcade_console_chips);
        btnPadRotate = findViewById(R.id.btn_pad_rotate);
        btnLandProfile = findViewById(R.id.btn_land_profile);
        btnLandVertical = findViewById(R.id.btn_land_vertical);

        virtualGamepad.setClient(client);
        virtualGamepad.setHapticListener(this::haptic);
        virtualGamepad.setPlayerSlot(client.getPlayerSlot());
        if (client.getPlayerSlot() == 0) {
            Toast.makeText(this, getString(R.string.pads_busy),
                    Toast.LENGTH_LONG).show();
        }

        btnPadRotate.setOnClickListener(v -> {
            haptic();
            setPadLandscape(!padLandscape);
        });
        if (btnLandVertical != null) {
            btnLandVertical.setOnClickListener(v -> {
                haptic();
                setPadLandscape(false);
            });
        }
        if (btnLandProfile != null) {
            btnLandProfile.setOnClickListener(v -> {
                haptic();
                showGamepadProfilePicker();
            });
        }

        float d = getResources().getDisplayMetrics().density;
        String[][] profiles = {
                {"auto", "Auto"},
                {"arcade", "Arcade"},
                {"neogeo", "NeoGeo"},
                {"snes", "SNES"},
                {"nes", "NES"},
                {"gba", "GBA"},
                {"gb", "GB/C"},
                {"genesis", "MD"},
                {"sms", "SMS"},
                {"ps1", "PS1"},
                {"psp", "PSP"},
                {"n64", "N64"},
                {"dreamcast", "DC"},
                {"pce", "PCE"},
                {"ngp", "NGP"},
                {"wswan", "WS"},
                {"lynx", "Lynx"},
                {"msx", "MSX"},
                {"atari2600", "Atari"}
        };
        for (final String[] p : profiles) {
            Button chip = new Button(this);
            chip.setText(p[1]);
            chip.setTag(p[0]);
            chip.setAllCaps(false);
            chip.setBackgroundResource(R.drawable.bg_pill_tab);
            chip.setTextSize(11f);
            chip.setPadding(Math.round(10 * d), 0, Math.round(10 * d), 0);
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.WRAP_CONTENT, Math.round(30 * d));
            lp.rightMargin = Math.round(6 * d);
            chip.setLayoutParams(lp);
            chip.setOnClickListener(v -> {
                haptic();
                if ("auto".equals(p[0])) {
                    manualConsoleOverride = false;
                    applyEffectiveGamepadProfile(lastRemoteConsole);
                } else {
                    manualConsoleOverride = true;
                    applyEffectiveGamepadProfile(p[0]);
                }
            });
            arcadeConsoleChips.addView(chip);
        }

        // Herramientas de emulador (estados, velocidad, discos, menu de RetroArch...). Barra superior en vertical.
        if (arcadeTopBar instanceof ViewGroup) {
            Button tools = new Button(this);
            tools.setText(R.string.pad_tools);
            tools.setAllCaps(false);
            tools.setBackgroundResource(R.drawable.bg_pill_tab);
            tools.setTextSize(11f);
            tools.setTextColor(getColor(R.color.accent_arcade));
            tools.setPadding(Math.round(10 * d), 0, Math.round(10 * d), 0);
            LinearLayout.LayoutParams tlp = new LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.WRAP_CONTENT, Math.round(30 * d));
            tlp.leftMargin = Math.round(8 * d);
            tools.setLayoutParams(tlp);
            tools.setOnClickListener(v -> {
                haptic();
                ToolsDialogs.showEmulatorTools(this, this::haptic);
            });
            ((ViewGroup) arcadeTopBar).addView(tools, 1);

            Button customize = new Button(this);
            customize.setText(R.string.pad_customize);
            customize.setAllCaps(false);
            customize.setBackgroundResource(R.drawable.bg_pill_tab);
            customize.setTextSize(11f);
            customize.setTextColor(getColor(R.color.accent_arcade));
            customize.setPadding(Math.round(10 * d), 0, Math.round(10 * d), 0);
            LinearLayout.LayoutParams clp = new LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.WRAP_CONTENT, Math.round(30 * d));
            clp.leftMargin = Math.round(8 * d);
            customize.setLayoutParams(clp);
            customize.setOnClickListener(v -> {
                haptic();
                enterPadEdit();
            });
            ((ViewGroup) arcadeTopBar).addView(customize, 2);
        }
        // Barra del modo personalizar, encima del mando.
        if (virtualGamepad.getParent() instanceof ViewGroup) {
            padEditBar = new PadEditBar(this, virtualGamepad, this::onPadEditExit);
            padEditBar.attachTo((ViewGroup) virtualGamepad.getParent());
        }
        // En horizontal la barra superior se oculta: el mismo boton va sobre el mando.
        if (btnLandProfile != null && btnLandProfile.getParent() instanceof FrameLayout) {
            btnLandTools = new Button(this);
            btnLandTools.setText(R.string.pad_tools);
            btnLandTools.setAllCaps(false);
            btnLandTools.setBackgroundResource(R.drawable.bg_pill_tab);
            btnLandTools.setTextSize(10f);
            btnLandTools.setTextColor(getColor(R.color.accent_arcade));
            btnLandTools.setPadding(Math.round(10 * d), 0, Math.round(10 * d), 0);
            FrameLayout.LayoutParams flp = new FrameLayout.LayoutParams(
                    FrameLayout.LayoutParams.WRAP_CONTENT, Math.round(28 * d),
                    Gravity.TOP | Gravity.CENTER_HORIZONTAL);
            flp.topMargin = Math.round(10 * d);
            btnLandTools.setLayoutParams(flp);
            btnLandTools.setVisibility(View.GONE);
            btnLandTools.setOnClickListener(v -> {
                haptic();
                ToolsDialogs.showEmulatorTools(this, this::haptic);
            });
            ((FrameLayout) btnLandProfile.getParent()).addView(btnLandTools);

            btnLandCustomize = new Button(this);
            btnLandCustomize.setText(R.string.pad_customize);
            btnLandCustomize.setAllCaps(false);
            btnLandCustomize.setBackgroundResource(R.drawable.bg_pill_tab);
            btnLandCustomize.setTextSize(10f);
            btnLandCustomize.setTextColor(getColor(R.color.accent_arcade));
            btnLandCustomize.setPadding(Math.round(10 * d), 0, Math.round(10 * d), 0);
            FrameLayout.LayoutParams clp2 = new FrameLayout.LayoutParams(
                    FrameLayout.LayoutParams.WRAP_CONTENT, Math.round(28 * d),
                    Gravity.TOP | Gravity.RIGHT);
            clp2.topMargin = Math.round(44 * d);
            clp2.rightMargin = Math.round(14 * d);
            btnLandCustomize.setLayoutParams(clp2);
            btnLandCustomize.setVisibility(View.GONE);
            btnLandCustomize.setOnClickListener(v -> {
                haptic();
                enterPadEdit();
            });
            ((FrameLayout) btnLandProfile.getParent()).addView(btnLandCustomize);
        }
        refreshConsoleChipSelection();
    }

    /** Abre el modo personalizar del mando (mover, agrandar, ocultar y reasignar botones). */
    private void enterPadEdit() {
        if (padEditBar != null) padEditBar.enter();
    }

    private void onPadEditExit() {
        Toast.makeText(this, getString(R.string.pad_saved), Toast.LENGTH_SHORT).show();
    }

    private void showGamepadProfilePicker() {
        final String[][] items = {
                {"auto", getString(R.string.profile_auto, lastRemoteConsole.toUpperCase(Locale.US))},
                {"arcade", "Arcade 6-Btn"},
                {"neogeo", "SNK Neo Geo"},
                {"snes", "Super Nintendo"},
                {"nes", "NES"},
                {"gba", "Game Boy Advance"},
                {"gb", "Game Boy / Color"},
                {"genesis", "Mega Drive 6-Btn"},
                {"sms", "Master System / GG"},
                {"ps1", "PlayStation"},
                {"psp", "PlayStation Portable (PSP)"},
                {"n64", "Nintendo 64"},
                {"dreamcast", "Dreamcast / NAOMI / Atomiswave"},
                {"pce", "PC Engine / SuperGrafx"},
                {"ngp", "Neo Geo Pocket / Color"},
                {"wswan", "WonderSwan / Color"},
                {"lynx", "Atari Lynx"},
                {"msx", "MSX / ColecoVision / Intellivision"},
                {"atari2600", "Atari 2600 / 5200 / 7800 / Vectrex"}
        };
        String[] labels = new String[items.length];
        for (int i = 0; i < items.length; i++) labels[i] = items[i][1];
        new AlertDialog.Builder(this, android.R.style.Theme_Material_Dialog_Alert)
                .setTitle(getString(R.string.profile_pick_title))
                .setItems(labels, (d, which) -> {
                    String key = items[which][0];
                    if ("auto".equals(key)) {
                        manualConsoleOverride = false;
                        applyEffectiveGamepadProfile(lastRemoteConsole);
                    } else {
                        manualConsoleOverride = true;
                        applyEffectiveGamepadProfile(key);
                    }
                })
                .setNegativeButton(getString(R.string.common_cancel), null)
                .show();
    }

    private void setPadLandscape(boolean landscape) {
        padLandscape = landscape;
        if (virtualGamepad != null) virtualGamepad.releaseAll();
        setRequestedOrientation(landscape
                ? ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
                : ActivityInfo.SCREEN_ORIENTATION_PORTRAIT);
        int chromeVis = landscape ? View.GONE : View.VISIBLE;
        if (headerBar != null) headerBar.setVisibility(chromeVis);
        if (modeSwitchBar != null) modeSwitchBar.setVisibility(chromeVis);
        if (bottomNavBar != null) bottomNavBar.setVisibility(chromeVis);
        if (arcadeTopBar != null) arcadeTopBar.setVisibility(chromeVis);
        if (txtArcadeTitle != null) txtArcadeTitle.setVisibility(chromeVis);
        int landVis = landscape ? View.VISIBLE : View.GONE;
        if (btnLandProfile != null) btnLandProfile.setVisibility(landVis);
        if (btnLandVertical != null) btnLandVertical.setVisibility(landVis);
        if (btnLandTools != null) btnLandTools.setVisibility(landVis);
        if (btnLandCustomize != null) btnLandCustomize.setVisibility(landVis);
        if (btnPadRotate != null) {
            btnPadRotate.setText(getString(landscape ? R.string.pad_vertical : R.string.pad_horizontal));
        }
    }

    private void applyEffectiveGamepadProfile(String key) {
        if (virtualGamepad == null) return;
        VirtualGamepadView.ConsoleProfile target = VirtualGamepadView.ConsoleProfile.fromSystemKey(key);
        virtualGamepad.setProfile(target);
        int slotNum = client.getPlayerSlot();
        String slotTag = slotNum > 0 ? "J" + slotNum : "TV";
        String modeTag = getString(manualConsoleOverride ? R.string.hud_manual : R.string.hud_auto);
        virtualGamepad.setHudBadge(target.displayName.toUpperCase(Locale.US) + "  \u2022  " + slotTag + "  \u2022  " + modeTag);
        if (txtArcadeTitle != null) {
            String autoTag = manualConsoleOverride ? getString(R.string.hud_tag_manual) : getString(R.string.hud_tag_auto, lastRemoteConsole.toUpperCase(Locale.US));
            String player = slotNum > 0 ? getString(R.string.hud_player, slotNum) : getString(R.string.hud_no_player);
            txtArcadeTitle.setText(getString(R.string.hud_pad_title, target.displayName, player, autoTag));
        }
        refreshConsoleChipSelection();
    }

    private void refreshConsoleChipSelection() {
        if (arcadeConsoleChips == null || virtualGamepad == null) return;
        String activeTag = manualConsoleOverride ? virtualGamepad.getProfile().key : "auto";
        for (int i = 0; i < arcadeConsoleChips.getChildCount(); i++) {
            View child = arcadeConsoleChips.getChildAt(i);
            if (!(child instanceof Button)) continue;
            Button b = (Button) child;
            boolean sel = activeTag.equals(b.getTag());
            b.setSelected(sel);
            b.setTextColor(getColor(sel ? R.color.accent_arcade : R.color.text_secondary));
        }
    }

    /** Apps reales de la TV: cada item es {id, nombre}. */
    private java.util.List<String[]> tvApps = new java.util.ArrayList<>();

    @Override
    public void onApps(java.util.List<String[]> apps) {
        tvApps = apps;
        populateAppsTab();
    }

    private void populateAppsTab() {
        LinearLayout container = findViewById(R.id.list_apps_container);
        container.removeAllViews();
        float d = getResources().getDisplayMetrics().density;
        // La lista sale de la TV (comando "apps"). Mientras no llega, o si la TV es vieja, se avisa en un texto.
        if (tvApps.isEmpty()) {
            TextView empty = new TextView(this);
            empty.setText(R.string.apps_empty);
            empty.setTextColor(getColor(R.color.text_secondary));
            empty.setPadding(0, 0, 0, Math.round(10 * d));
            container.addView(empty);
        }
        for (final String[] item : tvApps) {
            Button btn = new Button(this);
            btn.setText(item[1]);
            btn.setAllCaps(false);
            btn.setTextColor(getColor(R.color.text_primary));
            btn.setBackgroundResource(R.drawable.bg_remote_btn);
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT, Math.round(50 * d));
            lp.bottomMargin = Math.round(10 * d);
            btn.setLayoutParams(lp);
            btn.setOnClickListener(v -> {
                haptic();
                client.sendLaunch(item[0]);
            });
            container.addView(btn);
        }

        Button dockBtn = new Button(this);
        dockBtn.setText(R.string.dock_unfold);
        dockBtn.setAllCaps(false);
        dockBtn.setTextColor(getColor(R.color.accent_stream));
        dockBtn.setBackgroundResource(R.drawable.bg_remote_btn);
        LinearLayout.LayoutParams dlp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, Math.round(50 * d));
        dlp.bottomMargin = Math.round(10 * d);
        dockBtn.setLayoutParams(dlp);
        dockBtn.setOnClickListener(v -> {
            haptic();
            client.sendDock("toggle");
        });
        container.addView(dockBtn);
    }

    private void setupSettingsTab(float gyroSens, float tpSens) {
        TextView txtGyroLbl = findViewById(R.id.txt_gyro_sens_label);
        SeekBar seekGyro = findViewById(R.id.seek_gyro_sens);
        txtGyroLbl.setText(getString(R.string.sens_gyro, gyroSens));
        seekGyro.setProgress(Math.max(0, Math.min(22, Math.round((gyroSens - 0.4f) * 10f))));
        seekGyro.setOnSeekBarChangeListener(new SeekBar.OnSeekBarChangeListener() {
            @Override
            public void onProgressChanged(SeekBar sb, int p, boolean fromUser) {
                float val = 0.4f + (p * 0.1f);
                airMouse.setSensitivity(val);
                txtGyroLbl.setText(getString(R.string.sens_gyro, val));
                if (fromUser) uiPrefs.edit().putFloat(KEY_GYRO_SENS, val).apply();
            }
            @Override public void onStartTrackingTouch(SeekBar sb) {}
            @Override public void onStopTrackingTouch(SeekBar sb) {}
        });

        TextView txtTpLbl = findViewById(R.id.txt_tp_sens_label);
        SeekBar seekTp = findViewById(R.id.seek_tp_sens);
        txtTpLbl.setText(getString(R.string.sens_touchpad, tpSens));
        seekTp.setProgress(Math.max(0, Math.min(20, Math.round((tpSens - 0.6f) * 10f))));
        seekTp.setOnSeekBarChangeListener(new SeekBar.OnSeekBarChangeListener() {
            @Override
            public void onProgressChanged(SeekBar sb, int p, boolean fromUser) {
                tpSensitivity = 0.6f + (p * 0.1f);
                txtTpLbl.setText(getString(R.string.sens_touchpad, tpSensitivity));
                if (fromUser) uiPrefs.edit().putFloat(KEY_TP_SENS, tpSensitivity).apply();
            }
            @Override public void onStartTrackingTouch(SeekBar sb) {}
            @Override public void onStopTrackingTouch(SeekBar sb) {}
        });

        Button btnHaptic = findViewById(R.id.btn_set_haptic);
        btnHaptic.setText(getString(hapticEnabled ? R.string.haptic_on : R.string.haptic_off));
        btnHaptic.setOnClickListener(v -> {
            hapticEnabled = !hapticEnabled;
            uiPrefs.edit().putBoolean(KEY_HAPTIC, hapticEnabled).apply();
            btnHaptic.setText(getString(hapticEnabled ? R.string.haptic_on : R.string.haptic_off));
            haptic();
        });

        Button btnAutoLand = findViewById(R.id.btn_set_auto_landscape);
        btnAutoLand.setText(getString(autoLandscape ? R.string.autoland_on : R.string.autoland_off));
        btnAutoLand.setOnClickListener(v -> {
            autoLandscape = !autoLandscape;
            uiPrefs.edit().putBoolean(KEY_AUTO_LANDSCAPE, autoLandscape).apply();
            btnAutoLand.setText(getString(autoLandscape ? R.string.autoland_on : R.string.autoland_off));
            haptic();
        });

        findViewById(R.id.btn_set_open_tv_settings).setOnClickListener(v -> {
            haptic();
            client.sendMode("settings");
        });
        findViewById(R.id.btn_set_disconnect).setOnClickListener(v -> {
            client.disconnect();
            finish();
        });
    }

    private void bindKey(int id, final int keyCode) {
        findViewById(id).setOnClickListener(v -> {
            haptic();
            client.sendKey(keyCode);
        });
    }

    private void bindLaunch(int id, final String pkg) {
        findViewById(id).setOnClickListener(v -> {
            haptic();
            client.sendLaunch(pkg);
        });
    }

    private static int commonPrefixLen(String a, String b) {
        int n = Math.min(a.length(), b.length());
        int i = 0;
        while (i < n && a.charAt(i) == b.charAt(i)) {
            i++;
        }
        return i;
    }

    @SuppressWarnings("deprecation")
    private void haptic() {
        if (!hapticEnabled) return;
        try {
            if (vibrator != null && vibrator.hasVibrator()) {
                vibrator.vibrate(14L);
            }
        } catch (Throwable ignored) {
        }
    }

    private void updateConsoleUi(String systemKey) {
        String key = (systemKey == null || systemKey.isEmpty()) ? "tv" : systemKey.toLowerCase(Locale.US);
        lastRemoteConsole = key;
        String label = key.toUpperCase(Locale.US);
        if (txtConsoleBadge != null) {
            boolean isGame = !"tv".equals(key);
            int slotNum = client.getPlayerSlot();
            txtConsoleBadge.setText(isGame && slotNum > 0 ? label + "  J" + slotNum : label);
            txtConsoleBadge.setTextColor(getColor(isGame ? R.color.accent_arcade : R.color.accent_stream));
        }
        if (!"tv".equals(key)) {
            manualConsoleOverride = false;
            if (airMouse != null && airMouse.isActive()) {
                airMouse.stop();
                updateGyroUi();
            }
            applyEffectiveGamepadProfile(key);
            if (currentTab == 0) {
                tvModeArcade = true;
                updateTopModeSwitch();
                selectTab(1);
            }
            if (currentTab == 1 && autoLandscape && !padLandscape) {
                setPadLandscape(true);
            }
        } else if (!manualConsoleOverride) {
            if (padLandscape) {
                setPadLandscape(false);
            }
            if (currentTab == 1) {
                selectTab(0);
            }
            applyEffectiveGamepadProfile("arcade");
        }
    }

    @Override
    public void onBackPressed() {
        if (padEditBar != null && padEditBar.isShowing()) {
            padEditBar.exit();
            return;
        }
        if (keyboardDrawer != null && keyboardDrawer.getVisibility() == View.VISIBLE) {
            setKeyboardDrawerOpen(false);
            return;
        }
        if (padLandscape) {
            setPadLandscape(false);
            return;
        }
        if (currentTab != 0) {
            selectTab(0);
            return;
        }
        super.onBackPressed();
    }

    @Override
    public void onConnected(String host, int port) {
    }

    @Override
    public void onError(String message) {
        Toast.makeText(this, message, Toast.LENGTH_SHORT).show();
    }

    @Override
    public void onDisconnected() {
        hideReconnectBanner();
        Toast.makeText(this, getString(R.string.conn_closed), Toast.LENGTH_SHORT).show();
        finish();
    }

    @Override
    public void onReconnecting(int attempt, boolean noNetwork) {
        // Soltar todo: un boton que quedo apretado no debe seguir apretado en la TV.
        if (virtualGamepad != null) virtualGamepad.releaseAll();
        if (airMouse != null && airMouse.isActive()) {
            airMouse.stop();
            updateGyroUi();
        }
        String msg = noNetwork
                ? getString(R.string.reconnect_no_wifi)
                : getString(R.string.reconnect_lost);
        if (attempt > 1) msg += getString(R.string.reconnect_attempt, attempt);
        showReconnectBanner(msg);
    }

    @Override
    public void onReconnected(int playerSlot) {
        hideReconnectBanner();
        if (virtualGamepad != null) virtualGamepad.setPlayerSlot(playerSlot);
        updateConsoleUi(client.getActiveConsole());
        client.sendApps();
        haptic();
        Toast.makeText(this, getString(R.string.reconnected), Toast.LENGTH_SHORT).show();
    }

    private TextView reconnectBanner;

    /** Aviso amarillo arriba mientras se reconecta. Los botones no hacen nada hasta que vuelve. */
    private void showReconnectBanner(String msg) {
        if (reconnectBanner == null) {
            float d = getResources().getDisplayMetrics().density;
            reconnectBanner = new TextView(this);
            reconnectBanner.setPadding(Math.round(14 * d), Math.round(10 * d), Math.round(14 * d), Math.round(10 * d));
            reconnectBanner.setTextColor(0xFF12141A);
            reconnectBanner.setBackgroundColor(0xF2E3B341);
            reconnectBanner.setTextSize(14f);
            reconnectBanner.setGravity(Gravity.CENTER);
            reconnectBanner.setClickable(true);
            addContentView(reconnectBanner, new FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.TOP));
        }
        reconnectBanner.setText(msg);
        reconnectBanner.setVisibility(View.VISIBLE);
        reconnectBanner.bringToFront();
    }

    private void hideReconnectBanner() {
        if (client.isUpdateRequired()) {
            showUpdateBanner(client.getUpdateUrl());
            return;
        }
        if (reconnectBanner != null) reconnectBanner.setVisibility(View.GONE);
    }

    /** La TV usa un protocolo mas nuevo: aviso "Actualiza la app" que abre el enlace /AegisRemote.apk de la TV. */
    private void showUpdateBanner(final String url) {
        showReconnectBanner(getString(R.string.update_app));
        reconnectBanner.setOnClickListener(v -> {
            if (url == null || url.isEmpty()) return;
            try {
                startActivity(new Intent(Intent.ACTION_VIEW, android.net.Uri.parse(url)));
            } catch (Throwable ignored) {
            }
        });
    }

    @Override
    public void onUpdateRequired(String apkUrl) {
        showUpdateBanner(apkUrl);
    }

    @Override
    public void onConsoleChanged(String systemKey) {
        updateConsoleUi(systemKey);
    }
}
