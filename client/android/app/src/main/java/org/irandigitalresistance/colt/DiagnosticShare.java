package org.irandigitalresistance.colt;

import android.app.Activity;
import android.content.ClipData;
import android.content.Context;
import android.content.Intent;
import android.graphics.Color;
import android.os.SystemClock;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.TextView;

import androidx.core.content.FileProvider;

import java.io.File;
import java.io.IOException;
import java.io.RandomAccessFile;
import java.nio.file.Files;
import java.time.Instant;
import java.time.ZoneOffset;
import java.time.format.DateTimeFormatter;
import java.util.Arrays;
import java.util.Comparator;
import java.util.Locale;
import java.util.concurrent.Executors;

/** Sharing has no service reference, profile access or networking dependency. */
final class DiagnosticShare {
    private static final int SAVE = 725;
    private static final DateTimeFormatter STAMP = DateTimeFormatter.ofPattern("yyyyMMdd-HHmmss", Locale.ROOT)
            .withZone(ZoneOffset.UTC);
    private static final java.util.concurrent.ExecutorService EXPORT = Executors.newSingleThreadExecutor();
    private final Activity host;
    private final Button export, save;
    private final TextView message;
    private File ready;

    DiagnosticShare(Activity activity, LinearLayout parent) {
        host = activity;
        export = new Button(host);
        export.setText("Export VPN Diagnostics");
        export.setAllCaps(false);
        export.setTextColor(Color.WHITE);
        export.setBackgroundTintList(android.content.res.ColorStateList.valueOf(Color.rgb(17, 103, 99)));
        export.setOnClickListener(v -> generate());
        parent.addView(export, new LinearLayout.LayoutParams(-1, -2));
        message = new TextView(host);
        message.setTextColor(Color.rgb(53, 74, 88));
        message.setTextSize(14);
        message.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        message.setText("Up to 30 minutes of activity times, network and operator details. Only share with someone you trust.");
        parent.addView(message);
        save = new Button(host);
        save.setAllCaps(false);
        save.setText("Save ZIP");
        save.setVisibility(View.GONE);
        save.setOnClickListener(v -> save());
        parent.addView(save, new LinearLayout.LayoutParams(-1, -2));
    }

    private void busy(boolean busy, String text) {
        export.setEnabled(!busy);
        save.setEnabled(!busy);
        message.setText(text);
    }

    private void generate() {
        busy(true, "Preparing your private ZIP…");
        EXPORT.execute(() -> {
            try {
                Live.flush();
                long now = System.currentTimeMillis(), mono = SystemClock.elapsedRealtime(), limit = Live.limit();
                var journal = Live.journal();
                var snapshot = journal.snapshot(now, mono, limit);
                byte[] zip = new LiveReport(BuildConfig.VERSION_NAME, journal.schema).build(snapshot, now, mono, limit);
                File result = store(host, now, limit, zip);
                host.runOnUiThread(() -> {
                    if (host.isFinishing() || host.isDestroyed()) return;
                    ready = result;
                    save.setVisibility(View.VISIBLE);
                    busy(false, "ZIP ready. Offline? Close the share menu and choose Save ZIP.");
                    try {
                        var uri = FileProvider.getUriForFile(host, host.getPackageName() + ".diagnostics", ready);
                        var send = new Intent(Intent.ACTION_SEND).setType("application/zip")
                                .putExtra(Intent.EXTRA_STREAM, uri).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
                        send.setClipData(ClipData.newUri(host.getContentResolver(), "VPN diagnostics", uri));
                        host.startActivity(Intent.createChooser(send, "Share VPN diagnostics"));
                    } catch (RuntimeException unavailable) {
                        message.setText("Sharing unavailable. Save the ZIP here and share it later.");
                    }
                });
            } catch (Exception failure) {
                host.runOnUiThread(() -> busy(false, "Could not prepare the ZIP. Check available storage and try again."));
            }
        });
    }

    private void save() {
        try {
            var intent = new Intent(Intent.ACTION_CREATE_DOCUMENT).setType("application/zip")
                    .addCategory(Intent.CATEGORY_OPENABLE).putExtra(Intent.EXTRA_TITLE, ready.getName());
            host.startActivityForResult(intent, SAVE);
        } catch (RuntimeException failure) { message.setText("No document picker is available."); }
    }

    boolean result(int request, int code, Intent data) {
        if (request != SAVE) return false;
        if (code != Activity.RESULT_OK || data == null || data.getData() == null) return true;
        File source = ready;
        busy(true, "Saving ZIP…");
        EXPORT.execute(() -> {
            try (var out = host.getContentResolver().openOutputStream(data.getData())) {
                if (out == null || source == null) throw new IOException();
                Files.copy(source.toPath(), out);
                out.flush();
            } catch (Exception failure) {
                host.runOnUiThread(() -> busy(false, "Could not save this ZIP. Export again and choose another folder."));
                return;
            }
            host.runOnUiThread(() -> busy(false, "ZIP saved. You can share it later."));
        });
        return true;
    }

    static void clean(Context app, long now, long limit) {
        try { store(app, now, limit, null); } catch (IOException ignored) { }
    }

    private static synchronized File store(Context app, long now, long limit, byte[] contents) throws IOException {
        File dir = new File(app.getCacheDir(), "vpn-share");
        if (!dir.isDirectory() && !dir.mkdirs() && !dir.isDirectory()) throw new IOException();
        try (var f = new RandomAccessFile(new File(app.getCacheDir(), "share.lock"), "rw");
             var lock = f.getChannel().lock()) {
            File[] files = dir.listFiles();
            if (files == null) throw new IOException();
            Arrays.sort(files, Comparator.comparingLong(File::lastModified).reversed());
            long remaining = limit / 4 - (contents == null ? 0 : contents.length);
            for (File old : files) {
                if (now - old.lastModified() > LiveJournal.WINDOW || old.length() > remaining)
                    Files.deleteIfExists(old.toPath());
                else remaining -= old.length();
            }
            if (contents == null) return null;
            File target = new File(dir, "COLT-Diagnostics-" + STAMP.format(Instant.ofEpochMilli(now)) + ".zip");
            Files.write(target.toPath(), contents);
            return target;
        }
    }
}
