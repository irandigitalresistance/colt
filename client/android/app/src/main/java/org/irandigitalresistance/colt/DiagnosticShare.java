package org.irandigitalresistance.colt;

import android.app.Activity;
import android.content.ClipData;
import android.content.Context;
import android.content.Intent;
import android.graphics.Color;
import android.widget.Button;
import android.widget.LinearLayout;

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

/** Sharing has no service reference, profile access or networking dependency. */
final class DiagnosticShare {
    private static final DateTimeFormatter STAMP = DateTimeFormatter.ofPattern("yyyyMMdd-HHmmss", Locale.ROOT)
            .withZone(ZoneOffset.UTC);
    static void add(Activity host, LinearLayout parent) {
        Button open = new Button(host);
        open.setText("Generate Diagnostics");
        open.setAllCaps(false);
        open.setTextColor(Color.WHITE);
        open.setBackgroundTintList(android.content.res.ColorStateList.valueOf(Color.rgb(17, 103, 99)));
        open.setOnClickListener(v -> host.startActivity(new Intent(host, DiagnosticsActivity.class)));
        parent.addView(open, new LinearLayout.LayoutParams(-1, -2));
    }

    static File[] reports(Context app) {
        File dir = new File(app.getCacheDir(), "vpn-share");
        File[] files = dir.listFiles(f -> f.isFile() && !Files.isSymbolicLink(f.toPath()) &&
                f.getName().matches("COLT-Diagnostics-[0-9]{8}-[0-9]{6}(?:-[a-f0-9]{32})?[.]zip"));
        if (files == null) return new File[0];
        Arrays.sort(files, Comparator.comparingLong(File::lastModified).reversed());
        return files;
    }

    static void share(Activity host, File file) {
        var uri = FileProvider.getUriForFile(host, host.getPackageName() + ".diagnostics", file);
        var send = new Intent(Intent.ACTION_SEND).setType("application/zip")
                .putExtra(Intent.EXTRA_STREAM, uri).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
        send.setClipData(ClipData.newUri(host.getContentResolver(), "VPN diagnostics", uri));
        host.startActivity(Intent.createChooser(send, "Share VPN diagnostics"));
    }

    static void clean(Context app, long now, long limit) {
        try { store(app, now, limit, null); } catch (IOException ignored) { }
    }

    static synchronized File store(Context app, long now, long limit, byte[] contents) throws IOException {
        File dir = new File(app.getCacheDir(), "vpn-share");
        if (!dir.isDirectory() && !dir.mkdirs() && !dir.isDirectory()) throw new IOException();
        try (var f = new RandomAccessFile(new File(app.getCacheDir(), "share.lock"), "rw");
             var lock = f.getChannel().lock()) {
            File[] files = reports(app);
            int kept = contents == null ? 0 : 1;
            long remaining = limit / 4 - (contents == null ? 0 : contents.length);
            for (File old : files) {
                if (now - old.lastModified() > 7L * 86400000 || old.length() > remaining || kept >= 3)
                    Files.deleteIfExists(old.toPath());
                else { remaining -= old.length(); kept++; }
            }
            if (contents == null) return null;
            File target = new File(dir, "COLT-Diagnostics-" + STAMP.format(Instant.ofEpochMilli(now)) + "-"
                    + java.util.UUID.randomUUID().toString().replace("-", "") + ".zip");
            Files.write(target.toPath(), contents);
            return target;
        }
    }
}
