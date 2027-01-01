package org.irandigitalresistance.colt;

import android.app.ActivityManager;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkRequest;
import android.os.Build;
import android.os.Handler;
import android.os.HandlerThread;
import android.os.PowerManager;

import org.json.JSONObject;

import java.util.HashMap;
import java.util.Map;
import java.util.Objects;

/** System signals only. No probes, DNS calls, phone state or location permissions. */
final class AndroidSignals implements AutoCloseable {
    private final Context app;
    private final ConnectivityManager cm;
    private final HandlerThread thread = new HandlerThread("vpn-link");
    private final Handler handler;
    private final Map<Network, String> physical = new HashMap<>();
    private Network last;
    private boolean observed;
    private volatile boolean registered;
    private boolean settled;
    private ProviderCatalog catalog;
    private String previousLink = "", previousTunnel = "";

    AndroidSignals(Context context) {
        app = context.getApplicationContext();
        cm = app.getSystemService(ConnectivityManager.class);
        thread.start();
        handler = new Handler(thread.getLooper());
        handler.post(() -> {
            try { catalog = new ProviderCatalog(app); } catch (Exception ignored) { }
            power(app);
        });
        try {
            var request = new NetworkRequest.Builder()
                    .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                    .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN).build();
            cm.registerNetworkCallback(request, links, handler);
            registered = true;
        } catch (RuntimeException ignored) { }
        try { cm.registerDefaultNetworkCallback(current, handler); } catch (RuntimeException ignored) { }
        IntentFilter filter = new IntentFilter();
        filter.addAction(Intent.ACTION_SCREEN_OFF);
        filter.addAction(Intent.ACTION_SCREEN_ON);
        filter.addAction(PowerManager.ACTION_DEVICE_IDLE_MODE_CHANGED);
        filter.addAction(PowerManager.ACTION_POWER_SAVE_MODE_CHANGED);
        filter.addAction(ConnectivityManager.ACTION_RESTRICT_BACKGROUND_CHANGED);
        try {
            if (Build.VERSION.SDK_INT >= 33) app.registerReceiver(receiver, filter, null, handler, Context.RECEIVER_NOT_EXPORTED);
            else app.registerReceiver(receiver, filter, null, handler);
        } catch (RuntimeException ignored) { }
        handler.postDelayed(heartbeat, 800);
    }

    private final Runnable heartbeat = new Runnable() {
        @Override public void run() {
            settled = true;
            previousLink = previousTunnel = "";
            observe();
            power(app);
            handler.postDelayed(this, 30_000);
        }
    };
    private final BroadcastReceiver receiver = new BroadcastReceiver() {
        @Override public void onReceive(Context context, Intent intent) { power(context); }
    };

    static void power(Context context) {
        JSONObject row = powerSnapshot(context);
        if (row != null) Live.record(row);
    }

    static JSONObject powerSnapshot(Context context) {
        try {
            PowerManager pm = context.getSystemService(PowerManager.class);
            ConnectivityManager cm = context.getSystemService(ConnectivityManager.class);
            String saver = switch (cm.getRestrictBackgroundStatus()) {
                case ConnectivityManager.RESTRICT_BACKGROUND_STATUS_DISABLED -> "off";
                case ConnectivityManager.RESTRICT_BACKGROUND_STATUS_ENABLED -> "on";
                case ConnectivityManager.RESTRICT_BACKGROUND_STATUS_WHITELISTED -> "exempt";
                default -> "unknown";
            };
            JSONObject row = LiveSchema.event("system", "data_saver", saver, "power_save", pm.isPowerSaveMode(),
                    "doze", pm.isDeviceIdleMode(), "interactive", pm.isInteractive(),
                    "exempt", pm.isIgnoringBatteryOptimizations(context.getPackageName()));
            if (Build.VERSION.SDK_INT >= 28) row.put("restricted", context.getSystemService(ActivityManager.class).isBackgroundRestricted());
            return row;
        } catch (Exception ignored) { return null; }
    }

    private final ConnectivityManager.NetworkCallback links = new ConnectivityManager.NetworkCallback() {
        @Override public void onAvailable(Network n) {
            physical.put(n, "unknown");
            Live.record("link", "state", "available");
        }
        @Override public void onCapabilitiesChanged(Network n, NetworkCapabilities caps) {
            physical.put(n, NetworkSnapshot.transport(caps));
            observe();
        }
        @Override public void onLinkPropertiesChanged(Network n, LinkProperties p) { observe(); }
        @Override public void onLost(Network n) {
            Live.record("link", "state", "lost", "transport", physical.remove(n));
            observe();
        }
        @Override public void onBlockedStatusChanged(Network n, boolean blocked) {
            Live.record("link", "state", blocked ? "blocked" : "unblocked");
        }
    };
    private final ConnectivityManager.NetworkCallback current = new ConnectivityManager.NetworkCallback() {
        @Override public void onAvailable(Network n) { observe(); }
        @Override public void onLost(Network n) { observe(); }
        @Override public void onCapabilitiesChanged(Network n, NetworkCapabilities caps) { observe(); }
        @Override public void onLinkPropertiesChanged(Network n, LinkProperties p) { observe(); }
    };

    private void observe() {
        try {
            Network selected = cm.getActiveNetwork();
            NetworkCapabilities caps = selected == null ? null : cm.getNetworkCapabilities(selected);
            boolean vpn = caps != null && caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN);
            JSONObject tunnel = LiveSchema.event("tunnel", "active", vpn);
            if (vpn) {
                tunnel.put("validated", caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED));
                LinkProperties link = cm.getLinkProperties(selected);
                if (Build.VERSION.SDK_INT >= 29 && link != null && link.getMtu() > 0) tunnel.put("mtu", link.getMtu());
            }
            if (!previousTunnel.equals(tunnel.toString())) {
                previousTunnel = tunnel.toString();
                Live.record(tunnel);
            }
            Network under = physical.containsKey(selected) ? selected : null;
            if (vpn && physical.size() > 1) {
                for (Network candidate : physical.keySet()) {
                    var linkCaps = cm.getNetworkCapabilities(candidate);
                    if (linkCaps == null) continue;
                    boolean matches = false;
                    for (int type : new int[]{NetworkCapabilities.TRANSPORT_WIFI, NetworkCapabilities.TRANSPORT_CELLULAR,
                            NetworkCapabilities.TRANSPORT_ETHERNET}) {
                        if (caps.hasTransport(type) && linkCaps.hasTransport(type)) matches = true;
                    }
                    if (!matches) continue;
                    if (under != null) { under = null; break; }
                    under = candidate;
                }
            }
            if (under == null && physical.size() == 1) under = physical.keySet().iterator().next();
            JSONObject row;
            if (under != null) row = NetworkSnapshot.physical(app, catalog, under);
            else if (registered && physical.isEmpty() && (observed || settled) && (vpn || caps == null))
                row = LiveSchema.event("network", "transport", "offline");
            else row = LiveSchema.event("network", "transport", "unknown");
            row.put("kind", "network");
            String signature = row.toString();
            boolean changed = observed && !Objects.equals(last, under);
            row.put("handover", changed ? "changed" : observed ? "stable" : "unknown");
            if (changed || !previousLink.equals(signature)) {
                previousLink = signature;
                Live.record(row);
            }
            last = under;
            observed = observed || under != null;
        } catch (Exception ignored) { /* Leave unavailable measurements unknown. */ }
    }

    @Override public void close() {
        handler.removeCallbacksAndMessages(null);
        try { cm.unregisterNetworkCallback(links); } catch (RuntimeException ignored) { }
        try { cm.unregisterNetworkCallback(current); } catch (RuntimeException ignored) { }
        try { app.unregisterReceiver(receiver); } catch (RuntimeException ignored) { }
        thread.quitSafely();
    }
}
