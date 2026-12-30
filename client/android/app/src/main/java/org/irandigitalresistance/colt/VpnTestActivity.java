package org.irandigitalresistance.colt;

import android.app.Activity;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.os.Bundle;
import android.util.AtomicFile;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.irandigitalresistance.colt.coltbridge.Coltbridge;
import org.irandigitalresistance.colt.coltbridge.Session;

import java.io.File;
import java.io.InputStream;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

public final class VpnTestActivity extends Activity {
    private final ExecutorService worker = Executors.newSingleThreadExecutor();
    private Session session;
    private TextView results;
    private Button copy;

    @Override public void onCreate(Bundle state) {
        super.onCreate(state);
        setTitle("Test All Methods");
        session = Coltbridge.newSession(new File(getFilesDir(), "colt").getAbsolutePath());
        int gap = Math.round(20 * getResources().getDisplayMetrics().density);
        LinearLayout column = new LinearLayout(this);
        column.setOrientation(LinearLayout.VERTICAL);
        column.setPadding(gap, gap, gap, gap);
        ScrollView scroll = new ScrollView(this);
        scroll.addView(column);
        setContentView(scroll);
        results = new TextView(this);
        results.setTextSize(16);
        results.setTextIsSelectable(true);
        results.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        results.setText("Testing every configured method…");
        results.setPadding(0, 0, 0, gap);
        column.addView(results);
        copy = new Button(this);
        copy.setAllCaps(false);
        copy.setText("Copy results");
        copy.setEnabled(false);
        copy.setOnClickListener(view -> {
            ClipboardManager clipboard = getSystemService(ClipboardManager.class);
            clipboard.setPrimaryClip(ClipData.newPlainText("COLT results", results.getText()));
            copy.setText("Copied");
        });
        column.addView(copy);
        Button close = new Button(this);
        close.setText("Close");
        close.setAllCaps(false);
        close.setOnClickListener(view -> finish());
        column.addView(close);
        worker.execute(this::runTests);
    }

    private void runTests() {
        AtomicFile file = new AtomicFile(new File(getFilesDir(), "vpn-profile.colt"));
        try (InputStream input = file.openRead()) {
            String report = session.testVPN(VpnActivity.readProfile(input));
            runOnUiThread(() -> {
                if (!isDestroyed()) {
                    results.setText(report);
                    copy.setEnabled(true);
                }
            });
        } catch (Exception error) {
            runOnUiThread(() -> {
                if (!isDestroyed()) {
                    results.setText("Could not start the tests. Import a valid COLT VPN profile.");
                }
            });
        }
    }

    @Override protected void onDestroy() {
        session.cancel();
        worker.shutdownNow();
        super.onDestroy();
    }
}
