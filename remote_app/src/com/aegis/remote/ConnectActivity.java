package com.aegis.remote;

import android.app.Activity;
import android.content.Intent;
import android.content.SharedPreferences;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.view.View;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.TextView;

import java.util.Map;

/** Pantalla inicial de autodescubrimiento Wi-Fi y autoconexion rapida para AegisRemote. */
public class ConnectActivity extends Activity implements RemoteClient.Callback, DiscoveryManager.Listener {

    private static final String PREFS = "aegis_remote_connect";
    private static final String KEY_HOST = "last_host";
    private static final String KEY_PORT = "last_port";

    private EditText edtHost;
    private EditText edtPort;
    private EditText edtPin;
    private Button btnConnect;
    private TextView txtStatus;
    private TextView txtEmpty;
    private TextView txtToggleManual;
    private LinearLayout listDiscovered;
    private LinearLayout cardManualFields;

    private DiscoveryManager discovery;
    private boolean autoConnectPending = true;
    private boolean connecting = false;
    private boolean manualExpanded = false;
    private TextView txtUpdate;
    private Button btnWake;
    private final Handler wolHandler = new Handler(Looper.getMainLooper());
    /** Hora (uptimeMillis) hasta la que se reintenta conectar tras mandar Wake-on-LAN; 0 = no activo. */
    private long wolUntil = 0;
    /** Enlace de emparejar recibido por intent (aegisremote://pair?... o http://ip:puerto/pair?pin=...). */
    private PairLink pendingPair;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        setContentView(R.layout.activity_connect);
        TabletLayout.apply(this);

        edtHost = findViewById(R.id.edt_host);
        edtPort = findViewById(R.id.edt_port);
        edtPin = findViewById(R.id.edt_pin);
        btnConnect = findViewById(R.id.btn_connect);
        txtStatus = findViewById(R.id.txt_connect_status);
        txtEmpty = findViewById(R.id.txt_discovery_empty);
        txtToggleManual = findViewById(R.id.txt_toggle_manual);
        listDiscovered = findViewById(R.id.list_discovered);
        cardManualFields = findViewById(R.id.card_manual_fields);

        SharedPreferences sp = getSharedPreferences(PREFS, MODE_PRIVATE);
        edtHost.setText(sp.getString(KEY_HOST, ""));
        edtPort.setText(String.valueOf(sp.getInt(KEY_PORT, 8766)));
        edtPin.setText(PinStore.load(sp));
        txtUpdate = findViewById(R.id.txt_update);
        btnWake = findViewById(R.id.btn_wake);
        btnWake.setOnClickListener(v -> onWakeClicked());
        requestLocalNetworkPermissionIfNeeded();
        handlePairIntent(getIntent());

        discovery = new DiscoveryManager(this, this);
        btnConnect.setOnClickListener(v -> attemptConnect(false));
        txtToggleManual.setOnClickListener(v -> {
            manualExpanded = !manualExpanded;
            cardManualFields.setVisibility(manualExpanded ? View.VISIBLE : View.GONE);
            txtToggleManual.setText(manualExpanded
                    ? getString(R.string.connect_manual_hide)
                    : getString(R.string.connect_manual_toggle));
        });
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        setIntent(intent);
        handlePairIntent(intent);
        if (pendingPair != null) startPendingPair();
    }

    /** Lee un enlace de emparejar (ver PairLink) y rellena IP, puerto y PIN. */
    private void handlePairIntent(Intent intent) {
        if (intent == null || !Intent.ACTION_VIEW.equals(intent.getAction()) || intent.getData() == null) return;
        Uri data = intent.getData();
        intent.setData(null); // un solo uso: al girar la pantalla no se repite
        PairLink pl = PairLink.parse(data.toString());
        if (pl == null) {
            txtStatus.setTextColor(getColor(R.color.status_error));
            txtStatus.setText(getString(R.string.connect_pair_invalid));
            return;
        }
        autoConnectPending = false;
        pendingPair = pl; // G-1: nada se rellena ni se conecta hasta que el usuario confirme
    }

    /** G-1: siempre pregunta "Conectar a la TV <ip>?" antes de rellenar, conectar o guardar. */
    private void startPendingPair() {
        if (pendingPair == null || isFinishing()) return;
        final PairLink pl = pendingPair;
        pendingPair = null;
        new android.app.AlertDialog.Builder(this)
                .setMessage(getString(R.string.connect_pair_confirm, pl.host))
                .setPositiveButton(R.string.connect_pair_yes, (d, w) -> {
                    edtHost.setText(pl.host);
                    edtPort.setText(String.valueOf(pl.port));
                    edtPin.setText(pl.pin);
                    txtStatus.setTextColor(getColor(R.color.accent_blue));
                    txtStatus.setText(getString(R.string.connect_pair_filled, pl.host));
                    attemptConnect(true);
                })
                .setNegativeButton(R.string.connect_pair_no, null)
                .show();
    }

    /**
     * Android nuevo (17+) pide el permiso "Red local" para hablar con equipos de la LAN. En versiones anteriores
     * no existe y no se pide nada. Si se niega, la conexion manual igual puede fallar: ver docs/handover/w6_apk.md.
     */
    private void requestLocalNetworkPermissionIfNeeded() {
        if (Build.VERSION.SDK_INT < 37) return;
        try {
            String perm = "android.permission.ACCESS_LOCAL_NETWORK";
            if (checkSelfPermission(perm) != android.content.pm.PackageManager.PERMISSION_GRANTED) {
                requestPermissions(new String[]{perm}, 7001);
            }
        } catch (Throwable ignored) {
        }
    }

    @Override
    protected void onResume() {
        super.onResume();
        connecting = false;
        btnConnect.setEnabled(true);
        RemoteClient.getInstance().setAppContext(this);
        RemoteClient.getInstance().setCallback(this);
        discovery.start();
        if (pendingPair != null) startPendingPair();
    }

    @Override
    protected void onPause() {
        super.onPause();
        discovery.stop();
    }

    @Override
    protected void onDestroy() {
        wolHandler.removeCallbacksAndMessages(null);
        RemoteClient.getInstance().releaseCallback(this);
        super.onDestroy();
    }

    private void attemptConnect(boolean autoTriggered) {
        if (connecting) return;
        String host = edtHost.getText().toString().trim();
        String portStr = edtPort.getText().toString().trim();
        String pin = edtPin.getText().toString().trim();
        if (host.isEmpty()) {
            txtStatus.setTextColor(getColor(R.color.text_secondary));
            txtStatus.setText(getString(R.string.connect_waiting));
            return;
        }
        int port = 8766;
        try {
            if (!portStr.isEmpty()) port = Integer.parseInt(portStr);
        } catch (NumberFormatException ignored) {
        }
        if (pin.length() != 4) {
            if (!autoTriggered) {
                txtStatus.setTextColor(getColor(R.color.text_secondary));
                txtStatus.setText(getString(R.string.connect_enter_pin));
                edtPin.requestFocus();
            }
            return;
        }
        connecting = true;
        btnConnect.setEnabled(false);
        txtStatus.setTextColor(getColor(R.color.accent_blue));
        txtStatus.setText(autoTriggered
                ? getString(R.string.connect_autoconnecting, host)
                : getString(R.string.connect_connecting, host, port));
        RemoteClient.getInstance().connect(host, port, pin);
    }

    @Override
    public void onConnected(String host, int port) {
        connecting = false;
        wolUntil = 0;
        wolHandler.removeCallbacksAndMessages(null);
        btnWake.setVisibility(View.GONE);
        final android.content.Context appCtx = getApplicationContext();
        final String wolHost = host;
        new Thread(() -> WolStore.learnFromStatus(appCtx, wolHost), "wol-learn").start();
        autoConnectPending = false;
        btnConnect.setEnabled(true);
        getSharedPreferences(PREFS, MODE_PRIVATE)
                .edit()
                .putString(KEY_HOST, host)
                .putInt(KEY_PORT, port)
                .apply();
        PinStore.save(getSharedPreferences(PREFS, MODE_PRIVATE), edtPin.getText().toString().trim());
        startActivity(new Intent(this, RemoteActivity.class));
    }

    @Override
    public void onError(String message) {
        connecting = false;
        autoConnectPending = false;
        btnConnect.setEnabled(true);
        if (wolActive()) {
            // Encendiendo: el error es normal mientras el equipo arranca; se reintenta.
            txtStatus.setTextColor(getColor(R.color.accent_blue));
            txtStatus.setText(getString(R.string.wol_starting));
            wolHandler.postDelayed(() -> {
                if (wolActive() && !connecting) attemptConnect(true);
            }, 3000);
            return;
        }
        wolUntil = 0;
        txtStatus.setTextColor(getColor(R.color.status_error));
        txtStatus.setText(message);
        if (!edtHost.getText().toString().trim().isEmpty()) btnWake.setVisibility(View.VISIBLE);
    }

    private boolean wolActive() {
        return wolUntil != 0 && android.os.SystemClock.uptimeMillis() < wolUntil;
    }

    /** Boton "Encender": manda Wake-on-LAN y reintenta conectar unos 60 s. */
    private void onWakeClicked() {
        final String host = edtHost.getText().toString().trim();
        final android.content.Context appCtx = getApplicationContext();
        if (host.isEmpty() || WolStore.macFor(appCtx, host).isEmpty()) {
            txtStatus.setTextColor(getColor(R.color.text_secondary));
            txtStatus.setText(getString(R.string.wol_no_mac));
            return;
        }
        wolUntil = android.os.SystemClock.uptimeMillis() + Wol.RETRY_WINDOW_MS;
        autoConnectPending = true;
        txtStatus.setTextColor(getColor(R.color.accent_blue));
        txtStatus.setText(getString(R.string.wol_starting));
        new Thread(() -> {
            final boolean ok = WolStore.send(appCtx, host);
            runOnUiThread(() -> {
                if (isFinishing()) return;
                if (!ok) {
                    wolUntil = 0;
                    txtStatus.setTextColor(getColor(R.color.status_error));
                    txtStatus.setText(getString(R.string.wol_send_failed));
                    return;
                }
                wolHandler.postDelayed(() -> {
                    if (wolActive() && !connecting) attemptConnect(true);
                }, 5000);
            });
        }, "wol-send").start();
    }

    @Override
    public void onDisconnected() {
        connecting = false;
        btnConnect.setEnabled(true);
    }

    @Override
    public void onConsoleChanged(String systemKey) {
    }

    @Override
    public void onUpdateRequired(final String apkUrl) {
        if (apkUrl == null || apkUrl.isEmpty()) return;
        txtUpdate.setVisibility(View.VISIBLE);
        txtUpdate.setOnClickListener(v -> {
            try {
                startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse(apkUrl)));
            } catch (Throwable ignored) {
            }
        });
    }

    @Override
    public void onReconnecting(int attempt, boolean noNetwork) {
    }

    @Override
    public void onReconnected(int playerSlot) {
    }

    @Override
    public void onDevicesChanged(Map<String, DiscoveryManager.DeviceEndpoint> devices) {
        listDiscovered.removeAllViews();
        if (devices.isEmpty()) {
            txtEmpty.setVisibility(View.VISIBLE);
            if (!edtHost.getText().toString().trim().isEmpty()) btnWake.setVisibility(View.VISIBLE);
            return;
        }
        txtEmpty.setVisibility(View.GONE);
        btnWake.setVisibility(View.GONE);
        float density = getResources().getDisplayMetrics().density;
        DiscoveryManager.DeviceEndpoint single = devices.size() == 1
                ? devices.values().iterator().next()
                : null;

        for (final DiscoveryManager.DeviceEndpoint dev : devices.values()) {
            Button btn = new Button(this);
            btn.setText(dev.name + "  •  " + dev.host);
            btn.setAllCaps(false);
            btn.setTextColor(getColor(R.color.text_primary));
            btn.setBackgroundResource(R.drawable.bg_remote_btn);
            btn.setMinHeight(Math.round(48 * density));
            int padH = Math.round(16 * density);
            int padV = Math.round(10 * density);
            btn.setPadding(padH, padV, padH, padV);
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT);
            lp.bottomMargin = Math.round(8 * density);
            btn.setLayoutParams(lp);
            btn.setOnClickListener(v -> {
                edtHost.setText(dev.host);
                edtPort.setText(String.valueOf(dev.port));
                if (dev.pin != null && dev.pin.length() == 4) {
                    edtPin.setText(dev.pin);
                }
                String pin = edtPin.getText().toString().trim();
                if (pin.length() == 4) {
                    attemptConnect(false);
                } else {
                    edtPin.requestFocus();
                    txtStatus.setTextColor(getColor(R.color.text_secondary));
                    txtStatus.setText(getString(R.string.connect_selected_enter_pin, dev.name));
                }
            });
            listDiscovered.addView(btn);
        }

        if (single != null) {
            edtHost.setText(single.host);
            edtPort.setText(String.valueOf(single.port));
            if (single.pin != null && single.pin.length() == 4) {
                edtPin.setText(single.pin);
            }
            String savedPin = edtPin.getText().toString().trim();
            SharedPreferences lp = getSharedPreferences(PREFS, MODE_PRIVATE);
            boolean known = LanHost.isLastConnected(lp.getString(KEY_HOST, ""), lp.getInt(KEY_PORT, 8766), single.host, single.port);
            if (autoConnectPending && !connecting && savedPin.length() == 4 && known) {
                autoConnectPending = false;
                attemptConnect(true);
            } else if (!connecting && savedPin.length() == 4 && !known) {
                // M-1: un equipo nuevo pide un toque del usuario (no se manda el PIN solo)
                txtStatus.setTextColor(getColor(R.color.text_secondary));
                txtStatus.setText(getString(R.string.connect_detected_tap, single.name));
            } else if (!connecting && savedPin.length() != 4) {
                edtPin.requestFocus();
                txtStatus.setTextColor(getColor(R.color.text_secondary));
                txtStatus.setText(getString(R.string.connect_detected_enter_pin, single.name));
            }
        }
    }
}
