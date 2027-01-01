package org.irandigitalresistance.colt;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.res.ColorStateList;
import android.graphics.Color;
import android.graphics.Insets;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.WindowInsets;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.RadioButton;
import android.widget.RadioGroup;
import android.widget.ScrollView;
import android.widget.TextView;

import org.irandigitalresistance.colt.coltbridge.Coltbridge;
import org.irandigitalresistance.colt.coltbridge.Session;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.util.Locale;
import java.util.UUID;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.ScheduledExecutorService;
import java.util.concurrent.ScheduledFuture;
import java.util.concurrent.TimeUnit;

public final class MainActivity extends Activity {
    private static final int OPEN_PROFILE = 100;
    private static final int SAVE_REPORT = 101;
    private static final long MIB = 1024L * 1024;
    private static final int PROFILE_LIMIT = 1024 * 1024;
    private static final String EXPERIMENT = "android";
    private static final int NAVY = Color.rgb(17, 35, 56);
    private static final int TEXT = Color.rgb(29, 48, 68);
    private static final int MUTED = Color.rgb(72, 96, 114);
    private static final int TEAL = Color.rgb(19, 110, 105);
    private static final int LIGHT = Color.rgb(241, 244, 247);

    private final ExecutorService worker = Executors.newSingleThreadExecutor();
    private final ScheduledExecutorService observer = Executors.newSingleThreadScheduledExecutor();
    private Session session;
    private SharedPreferences saved;
    private ScheduledFuture<?> refresh;
    private boolean destroyed;
    private boolean enrolled;
    private boolean busy;
    private boolean running;
    private volatile boolean pauseRequested;
    private boolean completed;
    private boolean hasEvents;
    private volatile String transferId = "";
    private String transferDirection = "download";
    private long transferBytes;
    private long limitMB = 50;
    private TextView profile;
    private TextView checks;
    private TextView status;
    private TextView progressText;
    private TextView journal;
    private Button importButton;
    private Button checkButton;
    private Button startButton;
    private Button pauseButton;
    private Button newButton;
    private Button settingsButton;
    private Button exportButton;
    private EditText size;
    private RadioGroup directions;
    private RadioButton download;
    private RadioButton upload;
    private ProgressBar progress;

    private DiagnosticShare diagnostics;

    @Override public void onCreate(Bundle state) {
        super.onCreate(state);
        saved = getSharedPreferences("transfer", MODE_PRIVATE);
        session = Coltbridge.newSession(new File(getFilesDir(), "colt").getAbsolutePath());
        transferId = saved.getString("id", "");
        transferDirection = saved.getString("direction", "download");
        transferBytes = saved.getLong("size", 0);
        completed = saved.getBoolean("complete", false);
        boolean resumeOnOpen = saved.getBoolean("resume_on_open", false);
        installScreen();
        runWorker(() -> {
            String info = session.profile();
            String log = session.logStatus();
            post(() -> {
                showProfile(info);
                showLogStatus(log);
                if (enrolled && !transferId.isEmpty() && !completed) {
                    if (resumeOnOpen) {
                        startTransfer();
                    } else {
                        status.setText("Saved transfer ready to resume.");
                    }
                }
            });
        }, error -> status.setText("Could not read the saved COLT state."));
    }

    @Override protected void onStart() {
        super.onStart();
        refresh = observer.scheduleWithFixedDelay(this::refreshTransfer, 0, 400, TimeUnit.MILLISECONDS);
    }

    @Override protected void onStop() {
        if (refresh != null) {
            refresh.cancel(false);
        }
        super.onStop();
    }

    @Override protected void onDestroy() {
        destroyed = true;
        pauseRequested = true;
        session.cancel();
        worker.shutdownNow();
        observer.shutdownNow();
        super.onDestroy();
    }

    private void installScreen() {
        getWindow().setStatusBarColor(NAVY);
        getWindow().setNavigationBarColor(LIGHT);
        LinearLayout outer = vertical();
        outer.setBackgroundColor(LIGHT);
        setContentView(outer);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            outer.setOnApplyWindowInsetsListener((view, insets) -> {
                Insets bars = insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
                view.setPadding(bars.left, bars.top, bars.right, bars.bottom);
                view.setBackgroundColor(NAVY);
                return insets;
            });
            outer.requestApplyInsets();
        }

        LinearLayout top = vertical();
        top.setBackgroundColor(NAVY);
        top.setPadding(dp(20), dp(15), dp(20), dp(16));
        outer.addView(top);
        LinearLayout title = horizontal(top);
        title.addView(text("COLT", 30, Color.WHITE, true), new LinearLayout.LayoutParams(0, -2, 1));
        Button updates = button("Check for updates", false,
                () -> startActivity(new Intent(this, UpdateActivity.class)));
        updates.setContentDescription("Check for updates on GitHub");
        title.addView(updates);
        top.addView(text("VPN and transfers · " + BuildConfig.VERSION_NAME, 14, Color.rgb(183, 206, 220), false));

        ScrollView scroll = new ScrollView(this);
        scroll.setFillViewport(true);
        scroll.setBackgroundColor(LIGHT);
        outer.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        LinearLayout body = vertical();
        body.setPadding(dp(16), dp(14), dp(16), dp(24));
        scroll.addView(body);

        LinearLayout vpn = card(body, "Device VPN");
        vpn.addView(text("Route this phone through a COLT gateway.", 15, TEXT, false));
        vpn.addView(button("Open device VPN", true,
                () -> startActivity(new Intent(this, VpnActivity.class))));
        diagnostics = new DiagnosticShare(this, vpn);

        LinearLayout connection = card(body, "Transfer server");
        profile = text("Import a .colt profile from your server.", 15, TEXT, false);
        connection.addView(profile);
        LinearLayout connectionActions = horizontal(connection);
        importButton = button("Import profile", true, this::openProfile);
        checkButton = button("Test All Methods", false, this::checkPaths);
        addAction(connectionActions, importButton);
        addAction(connectionActions, checkButton);
        checks = text("", 14, MUTED, false);
        checks.setTextIsSelectable(true);
        checks.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        checks.setPadding(0, dp(8), 0, 0);
        checks.setVisibility(View.GONE);
        connection.addView(checks);

        LinearLayout transfer = card(body, "Test transfer");
        directions = new RadioGroup(this);
        directions.setOrientation(RadioGroup.HORIZONTAL);
        directions.setLayoutParams(new LinearLayout.LayoutParams(-1, -2));
        download = radio("Download");
        upload = radio("Upload");
        directions.addView(download);
        directions.addView(upload);
        directions.check(transferDirection.equals("upload") ? upload.getId() : download.getId());
        transfer.addView(directions);

        LinearLayout sizeRow = horizontal(transfer);
        TextView sizeLabel = text("File size (MiB)", 15, TEXT, false);
        sizeRow.addView(sizeLabel, new LinearLayout.LayoutParams(0, -2, 1));
        size = new EditText(this);
        size.setId(View.generateViewId());
        sizeLabel.setLabelFor(size.getId());
        size.setSingleLine(true);
        size.setInputType(InputType.TYPE_CLASS_NUMBER);
        size.setGravity(Gravity.END);
        size.setText(Long.toString(transferBytes <= 0 ? 8 : transferBytes / MIB));
        sizeRow.addView(size, new LinearLayout.LayoutParams(dp(96), dp(48)));

        progress = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal);
        progress.setMax(1000);
        progress.setProgressTintList(ColorStateList.valueOf(TEAL));
        progress.setContentDescription("Verified transfer progress");
        LinearLayout.LayoutParams progressPlacement = new LinearLayout.LayoutParams(-1, dp(12));
        progressPlacement.topMargin = dp(8);
        transfer.addView(progress, progressPlacement);

        progressText = text("Ready when connected", 14, MUTED, false);
        progressText.setPadding(0, dp(8), 0, dp(7));
        transfer.addView(progressText);

        LinearLayout transferActions = horizontal(transfer);
        startButton = button("Start transfer", true, this::startTransfer);
        pauseButton = button("Pause", false, this::pauseTransfer);
        addAction(transferActions, startButton);
        addAction(transferActions, pauseButton);
        newButton = button("New transfer", false, this::resetTransfer);
        transfer.addView(newButton);
        status = text("", 14, TEXT, false);
        status.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        transfer.addView(status);

        LinearLayout diagnostics = card(body, "Diagnostics");
        journal = text("Rolling log limit · 50 MB", 14, MUTED, false);
        diagnostics.addView(journal);
        LinearLayout logActions = horizontal(diagnostics);
        settingsButton = button("Log limit", false, this::editLogLimit);
        exportButton = button("Export report", false, this::exportReport);
        addAction(logActions, settingsButton);
        addAction(logActions, exportButton);
        redraw();
    }

    private LinearLayout vertical() {
        LinearLayout layout = new LinearLayout(this);
        layout.setOrientation(LinearLayout.VERTICAL);
        return layout;
    }

    private LinearLayout horizontal(LinearLayout parent) {
        LinearLayout line = new LinearLayout(this);
        line.setGravity(Gravity.CENTER_VERTICAL);
        parent.addView(line, new LinearLayout.LayoutParams(-1, -2));
        return line;
    }

    private LinearLayout card(LinearLayout parent, String title) {
        LinearLayout card = vertical();
        card.setBackground(fill(Color.WHITE, 16, Color.rgb(215, 225, 233)));
        card.setPadding(dp(15), dp(14), dp(15), dp(14));
        LinearLayout.LayoutParams placement = new LinearLayout.LayoutParams(-1, -2);
        placement.bottomMargin = dp(12);
        parent.addView(card, placement);
        TextView heading = text(title, 19, NAVY, true);
        heading.setPadding(0, 0, 0, dp(6));
        if (Build.VERSION.SDK_INT >= 28) heading.setAccessibilityHeading(true);
        card.addView(heading);
        return card;
    }

    private TextView text(String value, int sp, int color, boolean bold) {
        TextView view = new TextView(this);
        view.setText(value);
        view.setTextSize(sp);
        view.setTextColor(color);
        view.setLineSpacing(dp(2), 1f);
        if (bold) {
            view.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        }
        return view;
    }

    private Button button(String label, boolean primary, Runnable click) {
        Button button = new Button(this);
        button.setText(label);
        button.setAllCaps(false);
        button.setTextSize(14);
        button.setMinHeight(dp(48));
        button.setMinimumHeight(dp(48));
        button.setTextColor(primary ? Color.WHITE : NAVY);
        int color = primary ? TEAL : Color.rgb(233, 241, 246);
        int pressed = primary ? Color.rgb(11, 80, 77) : Color.rgb(214, 230, 239);
        button.setBackground(new android.graphics.drawable.RippleDrawable(
                ColorStateList.valueOf(pressed), fill(color, 10, color), null));
        button.setPadding(dp(8), 0, dp(8), 0);
        button.setOnClickListener(v -> click.run());
        return button;
    }

    private void addAction(LinearLayout row, Button action) {
        LinearLayout.LayoutParams p = new LinearLayout.LayoutParams(0, -2, 1);
        p.topMargin = dp(8);
        p.bottomMargin = dp(2);
        if (row.getChildCount() != 0) {
            p.setMarginStart(dp(8));
        }
        row.addView(action, p);
    }

    private RadioButton radio(String label) {
        RadioButton button = new RadioButton(this);
        button.setId(View.generateViewId());
        button.setText(label);
        button.setTextColor(TEXT);
        button.setMinHeight(dp(48));
        button.setPadding(dp(6), 0, dp(10), 0);
        return button;
    }

    private GradientDrawable fill(int color, int radius, int stroke) {
        GradientDrawable d = new GradientDrawable();
        d.setColor(color);
        d.setCornerRadius(dp(radius));
        d.setStroke(dp(1), stroke);
        return d;
    }

    private int dp(int value) {
        return Math.round(value * getResources().getDisplayMetrics().density);
    }

    private void openProfile() {
        Intent intent = new Intent(Intent.ACTION_OPEN_DOCUMENT);
        intent.setType("*/*");
        intent.addCategory(Intent.CATEGORY_OPENABLE);
        startActivityForResult(intent, OPEN_PROFILE);
    }

    private void exportReport() {
        Intent intent = new Intent(Intent.ACTION_CREATE_DOCUMENT);
        intent.setType("application/json");
        intent.addCategory(Intent.CATEGORY_OPENABLE);
        intent.putExtra(Intent.EXTRA_TITLE, "colt-diagnostic.json");
        startActivityForResult(intent, SAVE_REPORT);
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (diagnostics.result(request, result, data)) return;
        if (result != RESULT_OK || data == null || data.getData() == null) {
            return;
        }
        Uri uri = data.getData();
        if (request == OPEN_PROFILE) {
            setBusy(true);
            runWorker(() -> {
                byte[] bytes = readProfile(uri);
                if (VpnActivity.isVpnProfile(bytes)) {
                    // Forward the selected document to the VPN process without replacing the transfer profile.
                    post(() -> {
                        setBusy(false);
                        startActivity(new Intent(this, VpnActivity.class).setData(uri)
                                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION));
                    });
                    return;
                }
                String imported = session.importProfile(bytes);
                post(() -> {
                    resetTransfer();
                    showProfile(imported);
                    checks.setVisibility(View.GONE);
                    status.setText("Profile imported.");
                    setBusy(false);
                });
            }, error -> {
                status.setText("Could not import this file. Select a .colt profile issued by your server.");
                setBusy(false);
            });
        } else if (request == SAVE_REPORT) {
            String id = transferId;
            runWorker(() -> {
                String json = session.diagnostic(EXPERIMENT, id);
                try (OutputStream out = getContentResolver().openOutputStream(uri, "wt")) {
                    if (out == null) {
                        throw new IllegalStateException("Output unavailable");
                    }
                    out.write(json.getBytes(StandardCharsets.UTF_8));
                }
                post(() -> status.setText("Diagnostic report saved."));
            }, error -> status.setText("Could not save the diagnostic report."));
        }
    }

    private byte[] readProfile(Uri uri) throws Exception {
        try (InputStream input = getContentResolver().openInputStream(uri);
             ByteArrayOutputStream output = new ByteArrayOutputStream()) {
            if (input == null) {
                throw new IllegalStateException("Profile unavailable");
            }
            byte[] buffer = new byte[8192];
            int n;
            while ((n = input.read(buffer)) != -1) {
                if (output.size() + n > PROFILE_LIMIT) {
                    throw new IllegalArgumentException("Profile too large");
                }
                output.write(buffer, 0, n);
            }
            return output.toByteArray();
        }
    }

    private void showProfile(String info) {
        try {
            enrolled = info != null && !info.isEmpty();
            if (enrolled) {
                JSONObject object = new JSONObject(info);
                profile.setText(object.getString("client_id") + " · " + object.getString("address"));
            }
        } catch (Exception error) {
            enrolled = false;
            profile.setText("Could not read this profile.");
        }
        redraw();
    }

    private void checkPaths() {
        pauseRequested = false;
        setBusy(true);
        checks.setText("Testing the transfer server…");
        checks.setVisibility(View.VISIBLE);
        status.setText("Checking the configured paths…");
        runWorker(() -> {
            String text = session.testTransfers(EXPERIMENT);
            post(() -> {
                checks.setText(text);
                status.setText("Transfer method tests complete.");
                setBusy(false);
            });
        }, error -> {
            checks.setText("Could not test the transfer profile.");
            status.setText("Could not check the configured paths.");
            setBusy(false);
        });
    }

    private void startTransfer() {
        if (transferId.isEmpty() || completed) {
            final long sizeMB;
            try {
                sizeMB = Long.parseLong(size.getText().toString());
                if (sizeMB < 1 || sizeMB > 128) {
                    throw new NumberFormatException();
                }
            } catch (NumberFormatException error) {
                size.setError("Choose 1 to 128 MiB");
                return;
            }
            transferId = "phone-" + UUID.randomUUID().toString();
            transferDirection = directions.getCheckedRadioButtonId() == upload.getId() ? "upload" : "download";
            transferBytes = sizeMB * MIB;
            completed = false;
            progress.setProgress(0);
        }
        String id = transferId;
        String direction = transferDirection;
        long bytes = transferBytes;
        pauseRequested = false;
        running = true;
        rememberTransfer();
        setBusy(true);
        status.setText("Transferring generated data…");
        runWorker(() -> {
            if (pauseRequested) {
                throw new InterruptedException("Transfer paused");
            }
            // Light pacing makes a manual interruption reproducible on fast links.
            JSONObject result = new JSONObject(session.run(EXPERIMENT, id, direction, bytes, 15));
            post(() -> {
                completed = result.optBoolean("completed");
                running = false;
                rememberTransfer();
                showProgress(result);
                status.setText(completed ? "Verified " + direction + " complete." : "Transfer ended.");
                setBusy(false);
            });
        }, error -> {
            if (!running) {
                status.setText("Paused. Resume to continue from saved progress.");
            } else {
                status.setText("Transfer interrupted. Check the paths, then resume.");
            }
            running = false;
            rememberTransfer();
            setBusy(false);
        });
    }

    private void pauseTransfer() {
        pauseRequested = true;
        running = false;
        rememberTransfer();
        session.cancel();
        status.setText("Pausing transfer…");
        redraw();
    }

    private void resetTransfer() {
        transferId = "";
        completed = false;
        rememberTransfer();
        progress.setProgress(0);
        progressText.setText("Ready when connected");
        status.setText("");
        redraw();
    }

    private void rememberTransfer() {
        saved.edit().putString("id", transferId).putString("direction", transferDirection)
                .putLong("size", transferBytes).putBoolean("complete", completed)
                .putBoolean("resume_on_open", running).apply();
    }

    private void refreshTransfer() {
        final String id = transferId;
        if (pauseRequested) {
            session.cancel();
        }
        try {
            if (!id.isEmpty()) {
                String value = session.progress(EXPERIMENT, id);
                if (value != null && !value.isEmpty()) {
                    JSONObject result = new JSONObject(value);
                    post(() -> {
                        if (id.equals(transferId)) {
                            showProgress(result);
                        }
                    });
                }
            }
            String log = session.logStatus();
            post(() -> showLogStatus(log));
        } catch (Exception ignored) {
            // The profile or checkpoint may not exist yet.
        }
    }

    private void showProgress(JSONObject result) {
        long bytes = result.optLong("verified");
        JSONObject spec = result.optJSONObject("spec");
        long total = spec == null ? 0 : spec.optLong("size");
        progress.setProgress(total == 0 ? 0 : (int) Math.min(1000, bytes * 1000 / total));
        String method = result.optString("method");
        String display = String.format(Locale.US, "%.2f / %.2f MiB verified", bytes / (double) MIB, total / (double) MIB);
        if (!method.isEmpty()) {
            display += " · " + methodLabel(method) + " · Attempt " + result.optInt("attempts");
        }
        progressText.setText(display);
    }

    private void showLogStatus(String value) {
        try {
            JSONObject log = new JSONObject(value);
            limitMB = log.getLong("limit_bytes") / 1_000_000;
            long used = log.getLong("used_bytes");
            journal.setText(String.format(Locale.US, "%.2f / %d MB retained · Newest events kept",
                    used / 1_000_000.0, limitMB));
            if (hasEvents != (used > 0)) {
                hasEvents = used > 0;
                redraw();
            }
        } catch (Exception ignored) {
            // The next update will read a new snapshot.
        }
    }

    private void editLogLimit() {
        EditText input = new EditText(this);
        input.setSingleLine(true);
        input.setInputType(InputType.TYPE_CLASS_NUMBER);
        input.setText(Long.toString(limitMB));
        input.selectAll();
        LinearLayout body = vertical();
        body.setPadding(dp(24), dp(8), dp(24), 0);
        body.addView(text("Limit in MB for VPN diagnostics including the share copy. Transfer logs have a separate allowance of the same size.", 15, TEXT, false));
        body.addView(input);
        AlertDialog dialog = new AlertDialog.Builder(this).setTitle("Rolling log limit")
                .setView(body).setNegativeButton("Cancel", null).setPositiveButton("Save", null).create();
        dialog.setOnShowListener(d -> dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v -> {
            final long amount;
            try {
                amount = Long.parseLong(input.getText().toString());
                if (amount < 1 || amount > Long.MAX_VALUE / 1_000_000) {
                    throw new NumberFormatException();
                }
            } catch (NumberFormatException error) {
                input.setError("Enter a positive size in MB");
                return;
            }
            dialog.dismiss();
            runWorker(() -> {
                String updated = session.setLogLimitMB(amount);
                DiagnosticShare.clean(this, System.currentTimeMillis(), Live.limit());
                Live.record("app", "state", "foreground");
                post(() -> showLogStatus(updated));
            }, error -> status.setText("Could not update the rolling log limit."));
        }));
        dialog.show();
    }

    private void setBusy(boolean value) {
        busy = value;
        redraw();
    }

    private void redraw() {
        boolean pending = !transferId.isEmpty() && !completed;
        importButton.setEnabled(!busy);
        checkButton.setEnabled(enrolled && !busy);
        startButton.setEnabled(enrolled && !busy);
        startButton.setText(pending ? "Resume transfer" : "Start transfer");
        pauseButton.setEnabled(running);
        newButton.setVisibility(transferId.isEmpty() ? View.GONE : View.VISIBLE);
        newButton.setEnabled(!busy);
        settingsButton.setEnabled(!busy);
        exportButton.setEnabled(enrolled && hasEvents && !busy);
        size.setEnabled(!busy && !pending);
        upload.setEnabled(!busy && !pending);
        download.setEnabled(!busy && !pending);
    }

    private static String methodLabel(String method) {
        switch (method) {
            case "https-h1": return "HTTP/1.1";
            case "https-h2": return "HTTP/2";
            case "lab-dns": return "Test DNS";
            default: return method;
        }
    }

    private void post(Runnable action) {
        runOnUiThread(() -> {
            if (!destroyed) {
                action.run();
            }
        });
    }

    private interface Work { void run() throws Exception; }
    private interface ErrorAction { void run(Exception error); }

    private void runWorker(Work task, ErrorAction failed) {
        worker.execute(() -> {
            try {
                task.run();
            } catch (Exception error) {
                post(() -> failed.run(error));
            }
        });
    }
}
