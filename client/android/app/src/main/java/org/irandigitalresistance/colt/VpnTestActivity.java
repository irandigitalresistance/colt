package org.irandigitalresistance.colt;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Intent;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.os.Build;
import android.os.Bundle;
import android.util.AtomicFile;
import android.view.View;
import android.view.WindowInsets;
import android.widget.ArrayAdapter;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.ScrollView;
import android.widget.Spinner;
import android.widget.TextView;

import org.irandigitalresistance.colt.coltbridge.Coltbridge;
import org.irandigitalresistance.colt.coltbridge.Session;
import org.json.JSONObject;

import java.io.File;
import java.io.IOException;
import java.util.List;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

public final class VpnTestActivity extends Activity {
    private static final int SAVE_ZIP = 304;
    private static final int NAVY = 0xff112338, TEAL = 0xff136968, MUTED = 0xff455d70;
    private final ExecutorService worker = Executors.newSingleThreadExecutor();
    private Session session;
    private LinearLayout body;
    private ScrollView scroll;
    private TextView results, status, overview, isp, echo;
    private Button longTest, copy, review, lookup, ping, save;
    private ProgressBar progress;
    private Spinner provider, location;
    private CheckBox shareOperator;
    private NetworkSnapshot snapshot;
    private NetworkReport report;
    private ProviderCatalog catalog;
    private String gateway;
    private byte[] pending;

    @Override public void onCreate(Bundle state) {
        super.onCreate(state);
        session = Coltbridge.newSession(new File(getFilesDir(), "colt").getAbsolutePath());
        LinearLayout outer = new LinearLayout(this);
        outer.setOrientation(LinearLayout.VERTICAL);
        outer.setBackgroundColor(NAVY);
        setContentView(outer);
        if (Build.VERSION.SDK_INT >= 30) {
            outer.setOnApplyWindowInsetsListener((v, insets) -> {
                var bars = insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
                v.setPadding(bars.left, bars.top, bars.right, bars.bottom);
                return insets;
            });
            outer.requestApplyInsets();
        }
        LinearLayout top = section(outer, NAVY);
        label(top, "COLT   /   DEVICE VPN", 12, 0xffbcd8dc, true);
        label(top, "Test All Methods", 26, Color.WHITE, true);
        scroll = new ScrollView(this);
        scroll.setBackgroundColor(0xfff1f4f7);
        outer.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        body = new LinearLayout(this);
        body.setPadding(dp(14), dp(12), dp(14), dp(12));
        body.setOrientation(LinearLayout.VERTICAL);
        scroll.addView(body);
        LinearLayout intro = section(body, Color.WHITE);
        progress = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal);
        progress.setIndeterminate(true);
        intro.addView(progress);
        results = label(intro, "Testing each method. Network details stay on this phone unless you save a report.", 16, NAVY, false);
        results.setTextIsSelectable(true);
        results.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        LinearLayout footer = section(outer, Color.WHITE);
        status = label(footer, "", 14, TEAL, false);
        status.setVisibility(View.GONE);
        status.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        LinearLayout actions = new LinearLayout(this);
        footer.addView(actions);
        copy = action(actions, "Copy results", false, this::copyResults);
        review = action(actions, "Network report", true, this::openReview);
        copy.setEnabled(false);
        review.setEnabled(false);
        longTest = action(footer, "Generate Diagnostics", false, () -> startActivity(new Intent(this, DiagnosticsActivity.class)));
        longTest.setEnabled(false);
        action(footer, "Close", false, this::finish);
        worker.execute(this::runTests);
    }

    private void runTests() {
        AtomicFile file = new AtomicFile(new File(getFilesDir(), "vpn-profile.colt"));
        try (var input = file.openRead()) {
            byte[] data = VpnActivity.readProfile(input);
            ProviderCatalog providers = new ProviderCatalog(this);
            try (NetworkSnapshot network = new NetworkSnapshot(this, providers)) {
                JSONObject test = new JSONObject(session.testVPNDiagnostics(data));
                JSONObject observed = network.finish();
                NetworkReport diagnostics = new NetworkReport(test, observed);
                // Keep the address in memory only for the optional, single-gateway ping.
                String host = test.getInt("version") == 2 ? VpnActivity.profileJson(data).getString("gateway") : null;
                runOnUiThread(() -> {
                    if (isDestroyed() || isFinishing()) return;
                    catalog = providers;
                    snapshot = network;
                    report = diagnostics;
                    gateway = host;
                    progress.setVisibility(View.GONE);
                    results.setText(test.optString("text"));
                    copy.setEnabled(true);
                    review.setEnabled(true);
                    longTest.setEnabled(true);
                    if (observed.optString("handover").equals("changed")) message("Network changed during this test.");
                });
            }
        } catch (Exception error) {
            runOnUiThread(() -> {
                if (isDestroyed()) return;
                progress.setVisibility(View.GONE);
                results.setText("Could not complete the tests. Check your VPN profile and try again.");
            });
        }
    }

    private void copyResults() {
        getSystemService(ClipboardManager.class).setPrimaryClip(
                ClipData.newPlainText("COLT results", results.getText()));
        message("Copied method results only.");
    }

    private void openReview() {
        if (save == null) buildReview();
        boolean show = results.getVisibility() == View.VISIBLE;
        results.setVisibility(show ? View.GONE : View.VISIBLE);
        body.getChildAt(0).setVisibility(show ? View.GONE : View.VISIBLE);
        for (int i = 1; i < body.getChildCount(); i++)
            body.getChildAt(i).setVisibility(show ? View.VISIBLE : View.GONE);
        review.setText(show ? "Method results" : "Network report");
        save.setVisibility(show ? View.VISIBLE : View.GONE);
        copy.setVisibility(show ? View.GONE : View.VISIBLE);
        status.setVisibility(View.GONE);
        scroll.scrollTo(0, 0);
    }

    private void buildReview() {
        LinearLayout connection = section(body, Color.WHITE);
        label(connection, "Network at test start", 19, NAVY, true);
        overview = label(connection, report.overview(catalog, true), 15, MUTED, false);
        shareOperator = new CheckBox(this);
        shareOperator.setText("Include mobile operator and MCC/MNC");
        shareOperator.setChecked(true);
        shareOperator.setVisibility(report.hasOperator() ? View.VISIBLE : View.GONE);
        shareOperator.setOnCheckedChangeListener((v, on) -> overview.setText(report.overview(catalog, on)));
        connection.addView(shareOperator);
        LinearLayout extras = section(body, Color.WHITE);
        label(extras, "Optional checks", 19, NAVY, true);
        boolean allowed = snapshot.canMeasure();
        if (!allowed) label(extras, "Checks need the same direct connection used for the test. A VPN, proxy or network change can affect attribution.", 14, MUTED, false);
        label(extras, "Look up the public network number (ASN) and whether the network appears to be in Iran. The service ipwho.is will see your IP address. Shared networks can affect the result.", 15, MUTED, false);
        isp = label(extras, "ISP lookup skipped", 15, TEAL, true);
        lookup = action(extras, "Look up ISP", false, () -> measure(true));
        lookup.setEnabled(allowed);
        if (gateway != null) {
            label(extras, "Send 3 pings to the profile gateway to estimate return hops and round-trip time. No router addresses are recorded.", 15, MUTED, false);
            echo = label(extras, "Gateway check skipped", 15, TEAL, true);
            ping = action(extras, "Check gateway", false, () -> measure(false));
            ping.setEnabled(allowed);
        }
        label(extras, "Optional results stay here unless you copy them. A copy adds the ASN or ping statistics to VPN diagnostics for up to 30 minutes as a separate pre-connection sample.", 14, MUTED, false);
        action(extras, "Copy measurements to VPN diagnostics", false, this::copyMeasurements);
        LinearLayout manual = section(body, Color.WHITE);
        label(manual, "Optional details", 19, NAVY, true);
        label(manual, "Your provider", 15, MUTED, false);
        provider = choose(manual, catalog.operators);
        label(manual, "Region or province", 15, MUTED, false);
        location = choose(manual, catalog.locations);
        label(manual, "A provider, date and province together may identify you. The ZIP includes your method results and the details you choose. It excludes IP addresses, profile keys and device identifiers. Nothing is uploaded automatically.", 14, MUTED, false);
        save = action((LinearLayout) copy.getParent(), "Review ZIP", true, this::preview);
    }

    private void copyMeasurements() {
        String asn = report.lookup.asn();
        GatewaySample path = report.path;
        if (asn == null && (path == null || path.status.equals("unavailable"))) {
            message("No measurements available to copy.");
            return;
        }
        try {
            var row = LiveSchema.event("optional", "asn", asn, "isp", asn == null ? null : catalog.byASN(asn));
            if (path != null && !path.status.equals("unavailable")) {
                int n = path.replies.size(), sum = 0, jitter = 0, previous = -1;
                for (var reply : path.replies) {
                    sum += reply.millis();
                    if (previous >= 0) jitter += Math.abs(previous - reply.millis());
                    previous = reply.millis();
                }
                row.put("sent", 3).put("echoes", n);
                if (n > 0) row.put("mean_ms", sum / n);
                if (n > 1) row.put("jitter_ms", jitter / (n - 1));
                if (path.assumedTTL() > 0) row.put("assumed_ttl", path.assumedTTL())
                        .put("estimated_hops", path.assumedTTL() - path.replies.get(0).ttl());
            }
            Live.record(row);
            message("Copied to local VPN diagnostics.");
        } catch (Exception ignored) { message("Measurements could not be copied."); }
    }

    private void measure(boolean findISP) {
        if (findISP && report.lookup.asn() != null) {
            report.lookup = new NetworkExtras.Lookup("skipped", null);
            isp.setText("ISP lookup skipped");
            lookup.setText("Look up ISP");
            return;
        }
        if (!findISP && report.path != null) {
            report.path = null;
            echo.setText("Gateway check skipped");
            ping.setText("Check gateway");
            return;
        }
        if (!snapshot.canMeasure()) {
            message("The connection changed. Run Test All Methods again.");
            return;
        }
        busy(true);
        message(findISP ? "Looking up the ISP…" : "Waiting for up to 3 replies…");
        worker.execute(() -> {
            NetworkExtras.Lookup found = new NetworkExtras.Lookup("unavailable", null);
            GatewaySample sample = new GatewaySample("unavailable", List.of());
            try {
                if (snapshot.canMeasure()) {
                    if (findISP) found = NetworkExtras.lookup();
                    else sample = NetworkExtras.ping(gateway);
                }
            } catch (Exception ignored) { /* Never display a network exception or its endpoint. */ }
            NetworkExtras.Lookup answer = found;
            GatewaySample pingResult = sample;
            runOnUiThread(() -> {
                if (isDestroyed() || isFinishing()) return;
                busy(false);
                if (!snapshot.canMeasure()) {
                    message("Connection changed. The extra result was discarded.");
                    return;
                }
                status.setVisibility(View.GONE);
                if (findISP) {
                    report.lookup = answer;
                    isp.setText(report.ispSummary(catalog));
                    lookup.setText(answer.asn() == null ? "Retry ISP lookup" : "Remove ISP result");
                } else {
                    report.path = pingResult;
                    echo.setText(pingResult.description());
                    ping.setText("Remove gateway result");
                }
            });
        });
    }

    private void busy(boolean busy) {
        lookup.setEnabled(!busy);
        if (ping != null) ping.setEnabled(!busy);
        save.setEnabled(!busy);
        review.setEnabled(!busy);
        longTest.setEnabled(!busy);
    }

    private void preview() {
        try {
            String json = report.json(((ProviderCatalog.Option) provider.getSelectedItem()).key(),
                    ((ProviderCatalog.Option) location.getSelectedItem()).key(), shareOperator.isChecked());
            var content = new TextView(this);
            content.setTextSize(13);
            content.setTypeface(Typeface.MONOSPACE);
            content.setTextIsSelectable(true);
            content.setPadding(dp(16), dp(12), dp(16), dp(12));
            content.setText(json);
            ScrollView window = new ScrollView(this);
            window.addView(content);
            new AlertDialog.Builder(this).setTitle("Review report.json").setView(window)
                    .setNegativeButton("Back", null).setPositiveButton("Save ZIP", (dialog, which) -> saveZip(json)).show();
        } catch (Exception invalid) {
            message("Could not prepare the network report.");
        }
    }

    private void saveZip(String json) {
        try {
            pending = NetworkReport.archive(json);
            startActivityForResult(new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                    .setType("application/zip").putExtra(Intent.EXTRA_TITLE, "COLT-network.zip"), SAVE_ZIP);
        } catch (Exception unavailable) {
            pending = null;
            message("Could not open the ZIP file picker.");
        }
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (request != SAVE_ZIP) return;
        byte[] zip = pending;
        pending = null;
        if (result != RESULT_OK || data == null || data.getData() == null || zip == null) return;
        var uri = data.getData();
        save.setEnabled(false);
        worker.execute(() -> {
            try (var stream = getContentResolver().openOutputStream(uri, "wt")) {
                if (stream == null) throw new IOException("No output");
                stream.write(zip);
            } catch (Exception failure) {
                runOnUiThread(() -> saved(false));
                return;
            }
            runOnUiThread(() -> saved(true));
        });
    }

    private void saved(boolean ok) {
        if (isDestroyed()) return;
        save.setEnabled(true);
        message(ok ? "ZIP saved. You can share it privately." : "Could not save the ZIP. Choose a different folder.");
    }

    private void message(String text) {
        status.setText(text);
        status.setVisibility(View.VISIBLE);
    }

    private int dp(int value) { return Math.round(value * getResources().getDisplayMetrics().density); }

    private LinearLayout section(LinearLayout parent, int color) {
        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        box.setPadding(dp(16), dp(10), dp(16), dp(10));
        GradientDrawable bg = new GradientDrawable();
        bg.setColor(color);
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(-1, -2);
        if (parent == body) {
            bg.setCornerRadius(dp(12));
            params.bottomMargin = dp(12);
        }
        box.setBackground(bg);
        parent.addView(box, params);
        return box;
    }

    private TextView label(LinearLayout parent, String text, int size, int color, boolean bold) {
        TextView view = new TextView(this);
        view.setTextColor(color);
        view.setTextSize(size);
        if (bold) view.setTypeface(Typeface.DEFAULT, Typeface.BOLD);
        view.setPadding(0, dp(4), 0, dp(4));
        view.setText(text);
        parent.addView(view);
        return view;
    }

    private Button action(LinearLayout parent, String text, boolean primary, Runnable press) {
        Button button = new Button(this);
        button.setText(text);
        button.setAllCaps(false);
        button.setTextSize(14);
        button.setTextColor(primary ? Color.WHITE : TEAL);
        button.setBackgroundTintList(android.content.res.ColorStateList.valueOf(primary ? TEAL : 0xffe6f0ef));
        button.setOnClickListener(v -> press.run());
        parent.addView(button, parent.getOrientation() == LinearLayout.HORIZONTAL
                ? new LinearLayout.LayoutParams(0, -2, 1) : new LinearLayout.LayoutParams(-1, -2));
        return button;
    }

    private Spinner choose(LinearLayout parent, List<ProviderCatalog.Option> options) {
        Spinner spinner = new Spinner(this, Spinner.MODE_DIALOG);
        var adapter = new ArrayAdapter<>(this, android.R.layout.simple_spinner_item, options);
        adapter.setDropDownViewResource(android.R.layout.simple_spinner_dropdown_item);
        spinner.setAdapter(adapter);
        spinner.setMinimumHeight(dp(48));
        parent.addView(spinner);
        return spinner;
    }

    @Override protected void onDestroy() {
        pending = null;
        session.cancel();
        worker.shutdownNow();
        super.onDestroy();
    }
}
