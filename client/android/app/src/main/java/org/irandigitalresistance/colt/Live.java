package org.irandigitalresistance.colt;

import android.app.ActivityManager;
import android.content.Context;
import android.os.Build;
import android.os.SystemClock;

import org.json.JSONObject;

import java.io.File;
import java.nio.file.Files;
import java.util.Set;
import java.util.concurrent.ArrayBlockingQueue;
import java.util.concurrent.ThreadPoolExecutor;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;

/** Per-process bounded queue. No disk I/O or JSON parsing on Go callbacks. */
final class Live {
    private static android.app.Application app;
    private static long lastClean;
    private static volatile LiveJournal journal;
    private static final AtomicInteger missed = new AtomicInteger();
    private static final ThreadPoolExecutor writer = new ThreadPoolExecutor(1, 1, 20, TimeUnit.SECONDS,
            new ArrayBlockingQueue<>(512), r -> new Thread(r, "vpn-observer"),
            (r, pool) -> missed.incrementAndGet());
    static { writer.allowCoreThreadTimeOut(true); }

    static void initialize(Context context) {
        app = (android.app.Application) context.getApplicationContext();
        writer.execute(() -> {
            try {
                long now = System.currentTimeMillis();
                long budget = limit();
                journal().trim(now, budget);
                DiagnosticShare.clean(app, now, budget);
                if (Build.VERSION.SDK_INT >= 30) {
                    for (var exit : app.getSystemService(ActivityManager.class)
                            .getHistoricalProcessExitReasons(app.getPackageName(), 0, 8)) {
                        long age = now - exit.getTimestamp();
                        if (age < 0 || age > LiveJournal.WINDOW) continue;
                        String name = exit.getProcessName();
                        String process = name.endsWith(":vpn") ? "vpn" : name.endsWith(":methods") ? "methods" : "app";
                        record("exit", "process", process, "occurred_ms", exit.getTimestamp(), "exit_code", exit.getReason());
                    }
                }
            } catch (Exception ignored) { /* Platform support varies. */ }
        });
    }

    static synchronized LiveJournal journal() {
        if (journal == null) {
            Set<String> keys = Set.of();
            try { keys = new ProviderCatalog(app).keys(); } catch (Exception ignored) { }
            journal = new LiveJournal(new File(app.getFilesDir(), "vpn-history"), new LiveSchema(keys));
        }
        return journal;
    }

    static long limit() {
        File file = new File(app.getFilesDir(), "colt/event-retention.json");
        try {
            if (file.length() > 0 && file.length() < 1024) {
                long n = new JSONObject(new String(Files.readAllBytes(file.toPath()),
                        java.nio.charset.StandardCharsets.UTF_8)).getLong("max_bytes");
                if (n >= 1_000_000L) return n;
            }
        } catch (Exception ignored) { }
        return LiveJournal.DEFAULT;
    }

    static void record(String kind, Object... pairs) { record(LiveSchema.event(kind, pairs)); }
    static void record(JSONObject row) { enqueue(row, null); }
    static void fromEngine(String json) {
        if (json != null && json.length() <= 2048) enqueue(null, json);
    }

    private static void enqueue(JSONObject row, String message) {
        long now = System.currentTimeMillis(), mono = SystemClock.elapsedRealtime();
        writer.execute(() -> {
            try {
                int lost = missed.getAndSet(0);
                long budget = limit();
                if (now - lastClean >= 60_000 || lastClean > now) {
                    DiagnosticShare.clean(app, now, budget);
                    lastClean = now;
                }
                if (lost > 0) journal().append(LiveSchema.event("gap", "dropped", lost), now, mono, budget);
                JSONObject entry = row != null ? row : new JSONObject(message);
                journal().append(entry, now, mono, budget);
                if ("traffic".equals(entry.optString("kind")) && journal().schema.accepts(entry)) {
                    // A zero-byte local freshness marker lets the UI warn during a stall.
                    // It is separate from the service heartbeat and never controls routing.
                    File marker = new File(app.getCacheDir(), "vpn-stall");
                    if (entry.optLong("unanswered_ms") >= 12_000) {
                        if (!marker.createNewFile()) marker.setLastModified(now);
                    } else if (marker.exists()) Files.deleteIfExists(marker.toPath());
                }
            } catch (Exception ignored) { missed.incrementAndGet(); }
        });
    }

    static void flush() throws InterruptedException {
        var barrier = new java.util.concurrent.CountDownLatch(1);
        writer.execute(barrier::countDown);
        barrier.await(1, TimeUnit.SECONDS);
    }

    private Live() {}
}
