package org.irandigitalresistance.colt;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Intent;
import android.net.VpnService;
import android.os.Handler;
import android.os.Looper;
import android.os.ParcelFileDescriptor;
import android.util.AtomicFile;

import org.irandigitalresistance.colt.coltbridge.Coltbridge;
import org.irandigitalresistance.colt.coltbridge.Device;
import org.irandigitalresistance.colt.coltbridge.Session;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;

// The legacy WireGuard backend runs in :vpn. This service owns its Go runtime
// and keeps the same Android interface while the active routes change.
public final class MultiVpnService extends VpnService implements Device {
    static final String STOP = "org.irandigitalresistance.colt.DISCONNECT";
    private static final String CHANNEL = "colt-device";
    private final Handler timer = new Handler(Looper.getMainLooper());
    private volatile Session session;
    private volatile boolean stopping;
    private AtomicFile state;
    private ParcelFileDescriptor device;
    private AndroidSignals signals;
    private volatile String selection = "";
    private volatile boolean established;

    @Override public void diagnostic(String message) { Live.fromEngine(message); }

    @Override public int onStartCommand(Intent intent, int flags, int id) {
        if (intent != null && STOP.equals(intent.getAction())) {
            Live.record("service", "state", "stopping", "profile", 2);
            shutdown();
            stopSelf();
            return START_NOT_STICKY;
        }
        if (intent == null || session != null) return START_NOT_STICKY;
        state = new AtomicFile(new File(getFilesDir(), "methods.status"));
        NotificationManager notifications = getSystemService(NotificationManager.class);
        notifications.createNotificationChannel(new NotificationChannel(CHANNEL, "COLT VPN",
                NotificationManager.IMPORTANCE_LOW));
        startForeground(23, notice("Testing available methods…"));
        Live.record("service", "profile", 2, "state", "starting", "foreground", true);
        signals = new AndroidSignals(this);
        activeMethods("Checking methods…");
        timer.post(new Runnable() {
            int ticks;
            @Override public void run() {
                if (!stopping) {
                    if (++ticks % 15 == 0) {
                        Live.record("service", "state", established ? "running" : "starting", "profile", 2,
                                "foreground", true, "mtu", established ? 1280 : null);
                        String[] pair = selection.split(" ");
                        if (pair.length == 5 && !"checking".equals(pair[1])) {
                            Live.record("method", "protocol", "tcp", "method", pair[1], "reason", "snapshot");
                            Live.record("method", "protocol", "udp", "method", pair[4], "reason", "snapshot");
                        }
                    }
                    state.getBaseFile().setLastModified(System.currentTimeMillis());
                    timer.postDelayed(this, 2000);
                }
            }
        });
        session = Coltbridge.newSession(new File(getFilesDir(), "colt").getAbsolutePath());
        new Thread(this::runDevice, "COLT-device").start();
        return START_NOT_STICKY;
    }

    private Notification notice(String text) {
        PendingIntent open = PendingIntent.getActivity(this, 0,
                new Intent(this, VpnActivity.class), PendingIntent.FLAG_IMMUTABLE);
        return new Notification.Builder(this, CHANNEL).setSmallIcon(R.drawable.ic_colt)
                .setContentTitle("COLT VPN").setContentText(text).setOngoing(true)
                .setOnlyAlertOnce(true).setContentIntent(open).build();
    }

    private boolean useCompanion;

    private void runDevice() {
        AtomicFile profile = new AtomicFile(new File(getFilesDir(), "vpn-profile.colt"));
        try (InputStream input = profile.openRead()) {
            byte[] data = VpnActivity.readProfile(input);
            useCompanion = new org.json.JSONObject(new String(data, StandardCharsets.UTF_8))
                    .optBoolean("local_socks", false);
            if (!stopping) session.runDevice(data, this);
        } catch (Exception error) {
            if (!stopping) Live.record("service", "state", "failed", "profile", 2);
            if (!stopping) activeMethods("Could not start the VPN. Check the profile and permissions.");
        } finally {
            shutdown();
            stopSelf();
        }
    }

    @Override public synchronized long openDevice(String dns) throws Exception {
        if (stopping) throw new IOException("Stopped");
        Builder builder = new Builder().setSession("COLT").setMtu(1280)
                .addAddress("10.252.0.1", 30).addAddress("fd8a:9a18:1234::1", 126)
                .addRoute("0.0.0.0", 0).addRoute("::", 0).addDnsServer(dns);
        // Only the optional companion needs independent transport sockets.
        // Never allow a profile to supply package names or URL endpoints.
        if (useCompanion) {
            try {
                builder.addDisallowedApplication("org.torproject.android");
            } catch (android.content.pm.PackageManager.NameNotFoundException absent) {
                // All direct methods remain available without a companion.
            }
        }
        device = builder.establish();
        if (device == null) throw new IOException("VPN permission required");
        established = true;
        Live.record("service", "state", "running", "profile", 2, "foreground", true, "mtu", 1280);
        return device.getFd();
    }

    @Override public boolean protectSocket(long fd) { return !stopping && protect((int) fd); }

    @Override public synchronized void activeMethods(String status) {
        if (stopping) return;
        selection = status;
        FileOutputStream out = null;
        try {
            out = state.startWrite();
            out.write(status.getBytes(StandardCharsets.UTF_8));
            state.finishWrite(out);
            NotificationManager notifications = getSystemService(NotificationManager.class);
            if (notifications.areNotificationsEnabled()) notifications.notify(23, notice(status));
        } catch (IOException ignored) {
            if (out != null) state.failWrite(out);
        }
    }

    @Override public void onRevoke() {
        Live.record("service", "state", "revoked", "profile", 2);
        shutdown();
        stopSelf();
    }

    // Android holds a binding for the lifetime of the interface. Close it
    // explicitly before waiting for onDestroy.
    private synchronized void shutdown() {
        if (stopping) return;
        stopping = true;
        if (signals != null) signals.close();
        timer.removeCallbacksAndMessages(null);
        if (session != null) session.cancel();
        if (device != null) {
            try { device.close(); } catch (IOException ignored) { }
        }
        if (state != null) {
            try {
                if (!new String(state.readFully(), StandardCharsets.UTF_8).startsWith("Could not")) state.delete();
            } catch (IOException ignored) { state.delete(); }
        }
        stopForeground(STOP_FOREGROUND_REMOVE);
        Live.record("service", "state", "stopped", "foreground", false, "profile", 2);
    }

    @Override public void onDestroy() {
        shutdown();
        super.onDestroy();
    }
}
