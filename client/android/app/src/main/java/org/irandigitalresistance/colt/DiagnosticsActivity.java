package org.irandigitalresistance.colt;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.graphics.Color;
import android.graphics.Typeface;
import android.net.ConnectivityManager;
import android.net.NetworkCapabilities;
import android.os.Build;
import android.os.Bundle;
import android.os.SystemClock;
import android.text.format.Formatter;
import android.util.AtomicFile;
import android.view.View;
import android.view.WindowInsets;
import android.view.WindowManager;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.RadioButton;
import android.widget.RadioGroup;
import android.widget.ScrollView;
import android.widget.TextView;

import org.irandigitalresistance.colt.coltbridge.Coltbridge;
import org.irandigitalresistance.colt.coltbridge.DiagnosticsObserver;
import org.irandigitalresistance.colt.coltbridge.Session;

import java.io.File;
import java.io.IOException;
import java.nio.file.Files;
import java.util.Locale;
import java.util.concurrent.Executors;

/** Active tests run in the main process, never in the device VPN service. */
public final class DiagnosticsActivity extends Activity {
    private static final int SAVE = 725, INK = 0xff112338, TEAL = 0xff106864;
    private static final java.util.concurrent.ExecutorService WORK = Executors.newSingleThreadExecutor();
    private LinearLayout files;
    private TextView status, clock;
    private Button start, history, stop, close;
    private RadioButton five, ten;
    private CheckBox isp, ping;
    private ProgressBar progress;
    private Session session;
    private boolean running;
    private long began;
    private File saving;

    @Override public void onCreate(Bundle state) {
        super.onCreate(state);
        session = Coltbridge.newSession(new File(getFilesDir(), "colt").getAbsolutePath());
        ScrollView scroll = new ScrollView(this);
        scroll.setBackgroundColor(0xfff3f6f8);
        setContentView(scroll);
        if (Build.VERSION.SDK_INT >= 30) {
            scroll.setOnApplyWindowInsetsListener((v, insets) -> {
                var bars = insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
                v.setPadding(bars.left, bars.top, bars.right, bars.bottom);
                return insets;
            });
            scroll.requestApplyInsets();
        }
        LinearLayout body = column(scroll);
        body.setPadding(dp(20), dp(20), dp(20), dp(20));
        label(body, "COLT   /   VPN", 13, TEAL);
        label(body, "Generate Diagnostics", 25, INK);
        label(body, "Disconnect the VPN and keep this screen open. Every configured method sends small test messages to your gateway. Allow for mobile data and protocol overhead.", 15, INK);
        RadioGroup duration = new RadioGroup(this);
        duration.setOrientation(LinearLayout.HORIZONTAL);
        body.addView(duration);
        five = choice(duration, "5 minutes");
        ten = choice(duration, "10 minutes");
        five.setChecked(true);
        isp = option(body, "Identify ISP via ipwho.is (it sees your public IP)");
        ping = option(body, "Ping my gateway 3 times to estimate return hops");
        label(body, "The ZIP includes timing, data sizes, network and available operator details. No browsing contents, keys or IP addresses. Share only with someone you trust.", 14, INK);
        start = action(body, "Start stability test", this::runTest);
        history = action(body, "Package recent VPN history", this::history);
        progress = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal);
        body.addView(progress);
        clock = label(body, "", 16, TEAL);
        status = label(body, "", 15, INK);
        status.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        stop = action(body, "Stop & save", () -> {
            stop.setEnabled(false);
            session.cancel();
            status.setText("Finishing this report…");
        });
        files = column(body);
        label(body, "Up to three recent ZIPs in temporary storage. Delete removes the local ZIP only. Save a copy if you need it later.", 13, INK);
        close = action(body, "Close", this::finish);
        if (Build.VERSION.SDK_INT >= 33) {
            getOnBackInvokedDispatcher().registerOnBackInvokedCallback(
                    android.window.OnBackInvokedDispatcher.PRIORITY_DEFAULT, this::back);
        }
        busy(false, false);
    }

    private RadioButton choice(RadioGroup group, String name) {
        RadioButton button = new RadioButton(this);
        button.setId(View.generateViewId());
        button.setText(name);
        button.setTextColor(INK);
        group.addView(button);
        return button;
    }
    private CheckBox option(LinearLayout group, String name) {
        CheckBox button = new CheckBox(this);
        button.setText(name);
        button.setTextColor(INK);
        group.addView(button);
        return button;
    }
    private TextView label(LinearLayout parent, String value, int size, int color) {
        TextView text = new TextView(this);
        text.setText(value);
        text.setTextSize(size);
        text.setTextColor(color);
        if (size >= 16) text.setTypeface(Typeface.DEFAULT_BOLD);
        text.setPadding(0, dp(4), 0, dp(6));
        parent.addView(text);
        return text;
    }
    private int dp(int value) { return Math.round(value * getResources().getDisplayMetrics().density); }
    private LinearLayout column(android.view.ViewGroup parent) {
        LinearLayout layout = new LinearLayout(this);
        layout.setOrientation(LinearLayout.VERTICAL);
        parent.addView(layout, -1, -2);
        return layout;
    }
    private Button action(LinearLayout parent, String name, Runnable click) {
        Button button = new Button(this);
        button.setAllCaps(false);
        button.setText(name);
        button.setTextColor(Color.WHITE);
        button.setBackgroundTintList(android.content.res.ColorStateList.valueOf(name.equals("Delete") ? 0xff993b33 : TEAL));
        button.setOnClickListener(v -> click.run());
        if (parent.getOrientation() == LinearLayout.HORIZONTAL)
            parent.addView(button, new LinearLayout.LayoutParams(0, -2, 1));
        else parent.addView(button, -1, -2);
        return button;
    }

    private void busy(boolean working, boolean timed) {
        running = working;
        for (View v : new View[]{start, history, five, ten, isp, ping, close}) v.setEnabled(!working);
        files.setVisibility(working ? View.GONE : View.VISIBLE);
        stop.setVisibility(timed ? View.VISIBLE : View.GONE);
        stop.setEnabled(false);
        progress.setVisibility(working ? View.VISIBLE : View.GONE);
        progress.setIndeterminate(!timed);
        clock.setVisibility(timed ? View.VISIBLE : View.GONE);
        if (timed) {
            getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
            began = SystemClock.elapsedRealtime();
            progress.setMax(ten.isChecked() ? 600 : 300);
            tick.run();
        } else {
            getWindow().clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
            clock.removeCallbacks(tick);
        }
    }

    private final Runnable tick = new Runnable() {
        public void run() {
            if (!running) return;
            int seconds = (int) ((SystemClock.elapsedRealtime() - began) / 1000);
            progress.setProgress(seconds);
            clock.setText(String.format(Locale.ROOT, "%d:%02d / %d:00", seconds / 60, seconds % 60, progress.getMax() / 60));
            clock.postDelayed(this, 1000);
        }
    };

    private void runTest() {
        var cm = getSystemService(ConnectivityManager.class);
        var caps = cm == null ? null : cm.getNetworkCapabilities(cm.getActiveNetwork());
        if (caps != null && caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) {
            status.setText("Disconnect your VPN first, or package recent history while connected.");
            return;
        }
        int minutes = ten.isChecked() ? 10 : 5;
        boolean lookup = isp.isChecked(), echo = ping.isChecked();
        busy(true, true);
        status.setText("Checking the imported profile…");
        WORK.execute(() -> {
            AtomicFile profile = new AtomicFile(new File(getFilesDir(), "vpn-profile.colt"));
            try (var input = profile.openRead()) {
                ProviderCatalog catalog = new ProviderCatalog(this);
                var dir = new File(getCacheDir(), "vpn-share");
                var observer = new DiagnosticsObserver() {
                    public void progress(String text) {
                        runOnUiThread(() -> {
                            if (!running || isDestroyed()) return;
                            if (text.startsWith("Starting")) stop.setEnabled(true);
                            status.setText(text);
                        });
                    }
                    public String network() {
                        try (var network = new NetworkSnapshot(DiagnosticsActivity.this, catalog)) {
                            return network.finish().put("system", AndroidSignals.powerSnapshot(DiagnosticsActivity.this)).toString();
                        } catch (Exception unavailable) { return "{}"; }
                    }
                };
                String path = session.generateDiagnostics(VpnActivity.readProfile(input), dir.getAbsolutePath(),
                        minutes, lookup, echo, observer);
                DiagnosticShare.clean(this, System.currentTimeMillis(), Live.limit());
                complete(new File(path).isFile() ? "✓ Diagnostics generated. Share the ZIP below or delete it." :
                        "The ZIP exceeded your storage budget. Increase the diagnostics limit.");
            } catch (java.io.FileNotFoundException missing) {
                complete("Import a .colt VPN profile before starting the stability test.");
            } catch (Exception failed) {
                complete("No ZIP saved. Check your profile and storage, and wait for at least one check before stopping.");
            }
        });
    }

    private void complete(String message) {
        runOnUiThread(() -> {
            if (isDestroyed() || isFinishing()) return;
            busy(false, false);
            status.setText(message);
            refresh();
        });
    }

    private void history() {
        busy(true, false);
        status.setText("Preparing up to 30 minutes of recent VPN history…");
        WORK.execute(() -> {
            try {
                Live.flush();
                long now = System.currentTimeMillis(), mono = SystemClock.elapsedRealtime(), limit = Live.limit();
                var journal = Live.journal();
                var snapshot = journal.snapshot(now, mono, limit);
                byte[] zip = new LiveReport(BuildConfig.VERSION_NAME, journal.schema).build(snapshot, now, mono, limit);
                DiagnosticShare.store(this, now, limit, zip);
                complete("✓ Diagnostics generated. Share the ZIP below or delete it.");
            } catch (Exception failure) { complete("Unable to package VPN history. Check available storage."); }
        });
    }

    private void refresh() {
        files.removeAllViews();
        for (File file : DiagnosticShare.reports(this)) {
            label(files, file.getName() + "  ·  " + Formatter.formatFileSize(this, file.length()), 14, INK);
            LinearLayout actions = new LinearLayout(this);
            files.addView(actions);
            action(actions, "Share", () -> {
                try { DiagnosticShare.share(this, file); }
                catch (RuntimeException unavailable) { status.setText("Use Save ZIP to share this file later."); }
            });
            action(actions, "Save ZIP", () -> {
                saving = file;
                try {
                    var intent = new Intent(Intent.ACTION_CREATE_DOCUMENT).setType("application/zip")
                            .addCategory(Intent.CATEGORY_OPENABLE).putExtra(Intent.EXTRA_TITLE, file.getName());
                    startActivityForResult(intent, SAVE);
                } catch (RuntimeException unavailable) { status.setText("Document picker unavailable."); }
            });
            action(actions, "Delete", () -> new AlertDialog.Builder(this).setTitle("Delete this diagnostics ZIP?")
                    .setMessage("Copies you shared or saved elsewhere will remain.")
                    .setNegativeButton("Cancel", null).setPositiveButton("Delete", (d, which) -> {
                        status.setText(file.delete() ? "ZIP deleted." : "Could not delete the ZIP.");
                        refresh();
                    }).show());
        }
    }

    @Override protected void onActivityResult(int request, int code, Intent data) {
        super.onActivityResult(request, code, data);
        if (request != SAVE || code != RESULT_OK || data == null || data.getData() == null || saving == null) return;
        File source = saving;
        busy(true, false);
        WORK.execute(() -> {
            try (var out = getContentResolver().openOutputStream(data.getData())) {
                if (out == null) throw new IOException();
                Files.copy(source.toPath(), out);
                out.flush();
            } catch (Exception failure) { complete("Could not save this ZIP."); return; }
            complete("ZIP saved. You can share it later.");
        });
    }

    @Override protected void onResume() {
        super.onResume();
        if (!running) refresh();
    }
    private void back() {
        if (running) status.setText("Choose Stop & save before leaving.");
        else finish();
    }

    @Override public boolean onKeyDown(int code, android.view.KeyEvent event) {
        if (Build.VERSION.SDK_INT < 33 && code == android.view.KeyEvent.KEYCODE_BACK && running) {
            back();
            return true;
        }
        return super.onKeyDown(code, event);
    }
    @Override protected void onDestroy() {
        clock.removeCallbacks(tick);
        session.cancel();
        super.onDestroy();
    }
}
