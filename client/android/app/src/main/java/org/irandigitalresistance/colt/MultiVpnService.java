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

    @Override public int onStartCommand(Intent intent, int flags, int id) {
        if (intent != null && STOP.equals(intent.getAction())) {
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
        activeMethods("Checking methods…");
        timer.post(new Runnable() {
            @Override public void run() {
                if (!stopping) {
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

    private void runDevice() {
        AtomicFile profile = new AtomicFile(new File(getFilesDir(), "vpn-profile.colt"));
        try (InputStream input = profile.openRead()) {
            byte[] data = VpnActivity.readProfile(input);
            if (!stopping) session.runDevice(data, this);
        } catch (Exception error) {
            if (!stopping) activeMethods("Could not start the VPN. Check the profile and permissions.");
        } finally {
            shutdown();
            stopSelf();
        }
    }

    @Override public synchronized long openDevice(String dns) throws Exception {
        if (stopping) throw new IOException("Stopped");
        device = new Builder().setSession("COLT").setMtu(1280)
                .addAddress("10.252.0.1", 30).addAddress("fd8a:9a18:1234::1", 126)
                .addRoute("0.0.0.0", 0).addRoute("::", 0).addDnsServer(dns).establish();
        if (device == null) throw new IOException("VPN permission required");
        return device.getFd();
    }

    @Override public boolean protectSocket(long fd) { return !stopping && protect((int) fd); }

    @Override public synchronized void activeMethods(String status) {
        if (stopping) return;
        FileOutputStream out = null;
        try {
            out = state.startWrite();
            out.write(status.getBytes(StandardCharsets.UTF_8));
            state.finishWrite(out);
            getSystemService(NotificationManager.class).notify(23, notice(status));
        } catch (IOException ignored) {
            if (out != null) state.failWrite(out);
        }
    }

    @Override public void onRevoke() { shutdown(); stopSelf(); }

    // Android holds a binding for the lifetime of the interface. Close it
    // explicitly before waiting for onDestroy.
    private synchronized void shutdown() {
        if (stopping) return;
        stopping = true;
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
    }

    @Override public void onDestroy() {
        shutdown();
        super.onDestroy();
    }
}
