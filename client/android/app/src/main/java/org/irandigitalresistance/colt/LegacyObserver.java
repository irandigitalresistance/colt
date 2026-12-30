package org.irandigitalresistance.colt;

import android.content.Context;
import android.os.SystemClock;

import com.wireguard.android.backend.GoBackend;
import com.wireguard.android.backend.Tunnel;

import java.util.concurrent.Executors;
import java.util.concurrent.ScheduledExecutorService;
import java.util.concurrent.TimeUnit;

/** Version 1 exposes peer counters and an epoch handshake, never DNS headers. */
final class LegacyObserver {
    private static ScheduledExecutorService worker;
    private static AndroidSignals signals;
    private long started, last, tx, rx;

    static synchronized void start(Context context, GoBackend backend, Tunnel tunnel) {
        if (worker != null) return;
        signals = new AndroidSignals(context);
        Live.record("service", "state", "running", "profile", 1);
        var observer = new LegacyObserver();
        worker = Executors.newSingleThreadScheduledExecutor();
        worker.scheduleWithFixedDelay(() -> observer.read(backend, tunnel), 0, 5, TimeUnit.SECONDS);
    }

    static synchronized void stop() {
        if (worker == null) return;
        worker.shutdown();
        worker = null;
        signals.close();
        Live.record("service", "state", "stopped", "profile", 1);
    }

    private void read(GoBackend backend, Tunnel tunnel) {
        try {
            if (backend.getState(tunnel) != Tunnel.State.UP) { stop(); return; }
            var stats = backend.getStatistics(tunnel);
            long now = SystemClock.elapsedRealtime();
            long sent = stats.totalTx(), received = stats.totalRx();
            long latest = 0;
            for (var key : stats.peers()) {
                var peer = stats.peer(key);
                if (peer != null) latest = Math.max(latest, peer.latestHandshakeEpochMillis());
            }
            if (last == 0) started = now;
            if (last == 0 || (now - started) / 30_000 != (last - started) / 30_000) {
                Live.record("service", "state", "running", "profile", 1);
                Live.record("method", "protocol", "udp", "method", "wireguard", "reason", "legacy");
            }
            long window = Math.max(1, now - last);
            long up = last > 0 ? Math.max(0, sent - tx) : 0;
            long down = last > 0 ? Math.max(0, received - rx) : 0;
            long age = System.currentTimeMillis() - latest;
            Live.record("traffic", "tx", sent, "rx", received, "duration_ms", now - started,
                    "sent", up, "received", down, "window_ms", last > 0 ? window : 0,
                    "up_bps", 1000 * up / window, "down_bps", 1000 * down / window,
                    "handshake", latest > 0 && age >= 0 && age < 180_000);
            last = now;
            tx = sent;
            rx = received;
        } catch (RuntimeException ignored) { Live.record("gap", "dropped", 1); }
    }

    private LegacyObserver() {}
}
