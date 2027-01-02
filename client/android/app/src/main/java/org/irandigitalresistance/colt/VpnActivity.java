package org.irandigitalresistance.colt;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.graphics.Color;
import android.graphics.Typeface;
import android.net.Uri;
import android.net.VpnService;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.util.AtomicFile;
import android.view.View;
import android.view.WindowInsets;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import com.wireguard.android.backend.GoBackend;
import com.wireguard.android.backend.Statistics;
import com.wireguard.android.backend.Tunnel;
import com.wireguard.config.Config;
import com.wireguard.config.InetNetwork;

import org.json.JSONObject;


import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileNotFoundException;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.net.Inet4Address;
import java.net.Inet6Address;
import java.nio.charset.StandardCharsets;
import java.util.Locale;
import java.util.Set;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

public final class VpnActivity extends Activity {
    private static final int PICK_PROFILE = 200;
    private static final int VPN_PERMISSION = 201;
    private static final int MAX_PROFILE_BYTES = 64 * 1024;
    private static final ExecutorService NETWORK = Executors.newSingleThreadExecutor();
    private static final Tunnel TUNNEL = new Tunnel() {
        @Override public String getName() { return "COLT-VPN"; }
        @Override public void onStateChange(State state) {
            if (state == State.DOWN) LegacyObserver.stop();
        }
    };
    private static GoBackend backend;

    private final Handler timer = new Handler(Looper.getMainLooper());
    private boolean visible;
    private boolean working;
    private boolean active;
    private Profile profile;
    private long pairedMethods;
    private AtomicFile profileFile;
    private TextView enrollment;
    private TextView status;
    private TextView usage;
    private TextView feedback;
    private Button importButton;
    private Button connectButton;
    private Button testButton;
    private TextView testHint;

    private record Profile(String label, Config config, int methods, boolean ech, boolean localProxy) { }
    private volatile String methodStatus = "";
    private volatile boolean possibleStall;
    private record Counters(boolean active, boolean handshake, long received, long sent) { }

    private static GoBackend backend(Context context) {
        if (backend == null) {
            backend = new GoBackend(context.getApplicationContext());
        }
        return backend;
    }

    @Override public void onCreate(Bundle state) {
        super.onCreate(state);
        profileFile = new AtomicFile(new File(getFilesDir(), "vpn-profile.colt"));
        buildScreen();
        try (InputStream input = profileFile.openRead()) {
            byte[] saved = readProfile(input);
            profile = parse(saved, true);
        } catch (FileNotFoundException absent) {
            // The import button enrolls the first profile.
        } catch (Exception invalid) {
            feedback.setText("The saved profile could not be read. Import a new VPN profile.");
        }
        renderControls();
        Uri picked = getIntent().getData();
        if (state == null && picked != null) {
            importProfile(picked);
        }
    }

    @Override protected void onResume() {
        super.onResume();
        visible = true;
        poll();
    }

    @Override protected void onPause() {
        visible = false;
        timer.removeCallbacksAndMessages(null);
        super.onPause();
    }

    private void buildScreen() {
        ScrollView scroll = new ScrollView(this);
        scroll.setFillViewport(true);
        scroll.setBackgroundColor(Color.rgb(241, 244, 247));
        LinearLayout column = new LinearLayout(this);
        column.setOrientation(LinearLayout.VERTICAL);
        column.setPadding(dp(24), dp(20), dp(24), dp(28));
        scroll.addView(column);
        setContentView(scroll);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            scroll.setOnApplyWindowInsetsListener((view, insets) -> {
                var bars = insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
                view.setPadding(bars.left, bars.top, bars.right, bars.bottom);
                return insets;
            });
            scroll.requestApplyInsets();
        }
        getWindow().getDecorView().setSystemUiVisibility(
                View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR | View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR);

        Button back = new Button(this);
        back.setText("Back to COLT");
        back.setAllCaps(false);
        back.setOnClickListener(v -> finish());
        column.addView(back, new LinearLayout.LayoutParams(-2, dp(48)));

        TextView heading = addText(column, "Device VPN", 34, 24);
        heading.setTypeface(Typeface.DEFAULT, Typeface.BOLD);
        addText(column, "One profile · Automatic method selection", 15, 4);
        status = addText(column, "Checking VPN state…", 22, 28);
        status.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        enrollment = addText(column, "", 15, 10);
        usage = addText(column, "", 15, 16);
        DiagnosticShare.add(this, column);

        connectButton = new Button(this);
        connectButton.setAllCaps(false);
        connectButton.setOnClickListener(v -> {
            if (active) {
                change(false);
            } else {
                Intent permission = VpnService.prepare(this);
                if (permission == null) {
                    change(true);
                } else {
                    startActivityForResult(permission, VPN_PERMISSION);
                }
            }
        });
        LinearLayout.LayoutParams action = new LinearLayout.LayoutParams(-1, dp(56));
        action.topMargin = dp(24);
        column.addView(connectButton, action);

        importButton = new Button(this);
        importButton.setText(getString(R.string.import_vpn_or_bale));
        importButton.setAllCaps(false);
        importButton.setOnClickListener(v -> {
            Intent intent = new Intent(Intent.ACTION_OPEN_DOCUMENT);
            intent.setType("*/*");
            intent.addCategory(Intent.CATEGORY_OPENABLE);
            startActivityForResult(intent, PICK_PROFILE);
        });
        column.addView(importButton, new LinearLayout.LayoutParams(-1, dp(52)));
        testButton = new Button(this);
        testButton.setText("Test All Methods");
        testButton.setAllCaps(false);
        testButton.setOnClickListener(v -> {
            if (!working && !active && profile != null) {
                startActivity(new Intent(this, VpnTestActivity.class));
            }
        });
        column.addView(testButton, new LinearLayout.LayoutParams(-1, dp(52)));
        testHint = addText(column, "", 14, 8);
        feedback = addText(column, "", 15, 12);
        feedback.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
    }

    private TextView addText(LinearLayout column, String value, int size, int margin) {
        TextView view = new TextView(this);
        view.setText(value);
        view.setTextSize(size);
        view.setTextColor(Color.rgb(29, 48, 68));
        LinearLayout.LayoutParams place = new LinearLayout.LayoutParams(-1, -2);
        place.topMargin = dp(margin);
        column.addView(view, place);
        return view;
    }

    private int dp(int value) {
        return Math.round(value * getResources().getDisplayMetrics().density);
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (result != RESULT_OK) {
            if (request == VPN_PERMISSION) Live.record("service", "state", "denied");
            return;
        }
        if (request == VPN_PERMISSION) {
            change(true);
        } else if (request == PICK_PROFILE && data != null && data.getData() != null) {
            importProfile(data.getData());
        }
    }

    private void importProfile(Uri uri) {
        working = true;
        feedback.setText("");
        renderControls();
        NETWORK.execute(() -> {
            if (readCounters().active()) {
                finishWork(() -> feedback.setText("Disconnect COLT before replacing the VPN profile."));
                return;
            }
            try (InputStream input = getContentResolver().openInputStream(uri)) {
                byte[] bytes = readProfile(input);
                if ("colt-bale".equals(profileJson(bytes).optString("kind"))) {
                    if (profile == null || profile.config() != null) {
                        throw new ProfileError(getString(R.string.bale_needs_profile));
                    }
                    byte[] saved = profileFile.readFully();
                    long count;
                    try {
                        count = ProfileProvider.request(this, "pair", saved, bytes).getLong("paired");
                    } catch (Exception invalid) {
                        throw new ProfileError(getString(R.string.bale_bad_grant));
                    }
                    finishWork(() -> {
                        pairedMethods = count;
                        feedback.setText(getString(R.string.bale_paired_hint));
                    });
                    return;
                }
                Profile parsed = parse(bytes, false);
                ProfileProvider.request(this, "forget", null, null);
                FileOutputStream output = profileFile.startWrite();
                try {
                    output.write(bytes);
                    profileFile.finishWrite(output);
                } catch (IOException error) {
                    profileFile.failWrite(output);
                    throw error;
                }
                finishWork(() -> {
                    profile = parsed;
                    pairedMethods = 0;
                    feedback.setText("VPN profile imported.");
                });
            } catch (ProfileError error) {
                finishWork(() -> feedback.setText(error.getMessage()));
            } catch (Exception error) {
                finishWork(() -> feedback.setText("Could not read this VPN profile. Save the original .colt file to Downloads and select it again."));
            }
        });
    }

    private static final class ProfileError extends IOException {
        ProfileError(String message) { super(message); }
    }

    static byte[] readProfile(InputStream input) throws IOException {
        if (input == null) {
            throw new IOException("Profile unavailable");
        }
        ByteArrayOutputStream output = new ByteArrayOutputStream();
        byte[] buffer = new byte[4096];
        int n;
        while ((n = input.read(buffer)) != -1) {
            if (output.size() + n > MAX_PROFILE_BYTES) {
                throw new ProfileError("This file is too large for a VPN profile. Select the original .colt file.");
            }
            output.write(buffer, 0, n);
        }
        return output.toByteArray();
    }

    static JSONObject profileJson(byte[] bytes) throws Exception {
        String source = new String(bytes, StandardCharsets.UTF_8);
        if (source.startsWith("\uFEFF")) {
            source = source.substring(1);
        }
        return new JSONObject(source);
    }

    static boolean isVpnProfile(byte[] bytes) throws Exception {
        String kind = profileJson(bytes).optString("kind");
        return "colt-vpn".equals(kind) || "colt-bale".equals(kind);
    }

    private Profile parse(byte[] bytes, boolean restore) throws Exception {
        JSONObject json = profileJson(bytes);
        if (!"colt-vpn".equals(json.optString("kind"))) {
            throw new ProfileError("Select a VPN .colt file here. For a transfer profile, use Import profile on the home screen.");
        }
        int version = json.getInt("version");
        if (version != 1 && version != 2) {
            throw new ProfileError("This VPN profile version is unsupported. Update COLT or request a compatible file.");
        }
        String label = json.getString("label");
        if (!label.matches("[a-z0-9][a-z0-9-]{0,62}")) {
            throw new IOException("Invalid COLT VPN profile");
        }
        if (version == 2) {
            var methods = json.getJSONArray("methods");
            if (methods.length() == 0 || json.getString("certificate").isEmpty()
                    || json.getString("gateway").isEmpty() || json.getString("dns").isEmpty()) {
                throw new ProfileError("This VPN profile is incomplete. Request the original .colt file.");
            }
            Set<String> ids = new java.util.HashSet<>();
            Set<Integer> ports = new java.util.HashSet<>();
            for (int i = 0; i < methods.length(); i++) {
                JSONObject method = methods.getJSONObject(i);
                int port = method.getInt("port");
                String id = method.getString("id");
                if (port < 1 || port > 65535 || !ports.add(port) || id.isEmpty()
                        || !ids.add(id) || method.getString("secret").isEmpty()) {
                    throw new ProfileError("This VPN profile contains invalid methods. Request a fresh .colt file.");
                }
            }
            Bundle inspection = ProfileProvider.request(this, "inspect", bytes, null);
            int pathCount = inspection.getInt("paths");
            if (restore) pairedMethods = inspection.getLong("paired");
            return new Profile(label, null, pathCount, json.has("ech_config"), json.optBoolean("local_socks"));
        }
        Config config = Config.parse(new ByteArrayInputStream(json.getString("wireguard").getBytes(StandardCharsets.UTF_8)));
        var local = config.getInterface();
        if (config.getPeers().size() != 1
                || !local.getExcludedApplications().isEmpty() || !local.getIncludedApplications().isEmpty()
                || local.getAddresses().stream().noneMatch(a -> a.getAddress() instanceof Inet4Address)
                || local.getAddresses().stream().noneMatch(a -> a.getAddress() instanceof Inet6Address)
                || local.getDnsServers().isEmpty()) {
            throw new IOException("Expected a single gateway with DNS and full-device coverage");
        }
        var gateway = config.getPeers().get(0);
        Set<InetNetwork> defaultRoutes = Set.of(InetNetwork.parse("0.0.0.0/0"), InetNetwork.parse("::/0"));
        if (gateway.getEndpoint().isEmpty() || !gateway.getAllowedIps().equals(defaultRoutes)) {
            throw new IOException("Expected IPv4 and IPv6 default routes through the gateway");
        }
        return new Profile(label, config, 1, false, false);
    }

    private void change(boolean connect) {
        if (working || (connect && profile == null)) {
            return;
        }
        Live.record("service", "state", connect ? "requested" : "stopping",
                "profile", profile != null && profile.config() == null ? 2 : 1);
        if (profile != null && profile.config() == null) {
            Intent service = new Intent().setClassName(this, getPackageName() + ".MultiVpnService");
            working = true;
            renderControls();
            try {
                if (connect) startForegroundService(service);
                else startService(service.setAction(MultiVpnService.STOP));
                feedback.setText(connect ? "Starting the device VPN…" : "Stopping the device VPN…");
                NETWORK.execute(() -> {
                    Counters next = readCounters();
                    for (int i = 0; i < 30 && next.active() != connect; i++) {
                        android.os.SystemClock.sleep(100);
                        next = readCounters();
                    }
                    Counters counters = next;
                    finishWork(() -> {
                        feedback.setText("");
                        render(counters);
                    });
                });
            } catch (Exception error) {
                Live.record("service", "state", "failed", "profile", 2);
                finishWork(() -> feedback.setText("Could not change the device VPN."));
            }
            return;
        }
        Config config = connect ? profile.config() : null;
        working = true;
        feedback.setText(connect ? "Starting VPN…" : "Disconnecting…");
        renderControls();
        NETWORK.execute(() -> {
            try {
                backend(this).setState(TUNNEL, connect ? Tunnel.State.UP : Tunnel.State.DOWN, config);
                if (connect) LegacyObserver.start(this, backend(this), TUNNEL);
                else LegacyObserver.stop();
                Counters counters = readCounters();
                finishWork(() -> {
                    feedback.setText("");
                    render(counters);
                });
            } catch (Exception error) {
                Live.record("service", "state", "failed", "profile", 1);
                finishWork(() -> feedback.setText(connect
                        ? "Could not start the VPN. Check the profile and Android VPN permission."
                        : "Could not stop the VPN. You can also disconnect from Android VPN settings."));
            }
        });
    }

    private Counters readCounters() {
        if (profile == null) return new Counters(false, false, 0, 0);
        if (profile.config() == null) {
            File state = new File(getFilesDir(), "methods.status");
            methodStatus = "";
            long age = System.currentTimeMillis() - new File(getCacheDir(), "vpn-stall").lastModified();
            possibleStall = age >= 0 && age < 10_000;
            if (System.currentTimeMillis() - state.lastModified() < 7000) {
                try {
                    methodStatus = new String(new AtomicFile(state).readFully(), StandardCharsets.UTF_8);
                } catch (IOException ignored) { }
            }
            return new Counters(!methodStatus.isEmpty() && !methodStatus.startsWith("Could not"),
                    methodStatus.startsWith("TCP ") && !methodStatus.startsWith("TCP offline")
                    && !methodStatus.startsWith("TCP checking"), 0, 0);
        }
        GoBackend connection = backend(this);
        if (connection.getState(TUNNEL) != Tunnel.State.UP) {
            return new Counters(false, false, 0, 0);
        }
        Statistics stats = connection.getStatistics(TUNNEL);
        boolean handshake = false;
        for (var key : stats.peers()) {
            var peer = stats.peer(key);
            handshake |= peer != null && peer.latestHandshakeEpochMillis() > 0;
        }
        return new Counters(true, handshake, stats.totalRx(), stats.totalTx());
    }

    private void poll() {
        if (!visible) {
            return;
        }
        if (!working) {
            NETWORK.execute(() -> {
                Counters counters = readCounters();
                runOnUiThread(() -> {
                    if (visible && !working) {
                        render(counters);
                    }
                });
            });
        }
        timer.postDelayed(this::poll, 1200);
    }

    private void finishWork(Runnable update) {
        runOnUiThread(() -> {
            if (!isDestroyed()) {
                working = false;
                update.run();
                renderControls();
            }
        });
    }

    private void render(Counters counters) {
        active = counters.active();
        String state = active ? (counters.handshake() ? "VPN active · Internet unverified" : "Checking gateway…") : "VPN disconnected";
        if (active && methodStatus.startsWith("TCP offline")) state = "VPN active · TCP unavailable";
        else if (active && methodStatus.endsWith("UDP offline")) state = "VPN active · UDP unavailable";
        else if (active && possibleStall) state = "VPN active · Traffic may be stalled";
        if (!state.contentEquals(status.getText())) {
            status.setText(state);
        }
        String counts = active ? String.format(Locale.US, "Received %,d bytes  ·  Sent %,d bytes",
                counters.received(), counters.sent()) : "";
        if (profile != null && profile.config() == null) counts = methodStatus;
        if (!counts.contentEquals(usage.getText())) {
            usage.setText(counts);
        }
        renderControls();
    }

    private void renderControls() {
        enrollment.setText(profile == null ? "Import a .colt profile from your gateway."
                : "Profile " + profile.label() + "  ·  " + Math.max(pairedMethods, profile.methods())
                + (profile.methods() == 1 ? " method" : " paths")
                + (profile.ech() ? "  ·  ECH" : "")
                + (profile.localProxy() ? "  ·  " + getString(R.string.local_companion) : "  ·  All apps")
                + (pairedMethods > 0 ? "  ·  " + getString(R.string.bale_paired) : ""));
        connectButton.setText(active ? "Disconnect VPN" : "Connect VPN");
        connectButton.setEnabled(!working && (active || profile != null));
        importButton.setEnabled(!working && !active);
        testButton.setEnabled(!working && !active && profile != null);
        testHint.setText(active ? "Disconnect COLT to test a fresh handshake."
                : "Checks each method without changing device routes. Choose Network report after the test to review or save details.");
    }
}
