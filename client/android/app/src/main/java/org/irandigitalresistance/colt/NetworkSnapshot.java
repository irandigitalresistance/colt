package org.irandigitalresistance.colt;

import android.content.Context;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkInfo;
import android.os.Build;
import android.telephony.SubscriptionManager;
import android.telephony.TelephonyManager;

import org.json.JSONException;
import org.json.JSONObject;

import java.net.Inet4Address;
import java.net.Inet6Address;
import java.util.Objects;
import java.util.concurrent.atomic.AtomicBoolean;

/** Observe the default network during this test only. Never serialize a Network or LinkProperties. */
final class NetworkSnapshot implements AutoCloseable {
    private final ConnectivityManager manager;
    private final Network initial;
    private final AtomicBoolean changed = new AtomicBoolean();
    private boolean watching;
    private final JSONObject fields = new JSONObject();
    private final ConnectivityManager.NetworkCallback listener = new ConnectivityManager.NetworkCallback() {
        @Override public void onAvailable(Network network) {
            if (!Objects.equals(network, initial)) changed.set(true);
        }
        @Override public void onLost(Network network) {
            if (Objects.equals(network, initial)) changed.set(true);
        }
    };

    NetworkSnapshot(Context context, ProviderCatalog catalog) throws JSONException {
        this(context, catalog, null, true);
    }

    static JSONObject physical(Context context, ProviderCatalog catalog, Network link) throws JSONException {
        return new NetworkSnapshot(context, catalog, link, false).fields;
    }

    private NetworkSnapshot(Context context, ProviderCatalog catalog, Network linkNetwork, boolean watch) throws JSONException {
        manager = context.getSystemService(ConnectivityManager.class);
        initial = watch ? current() : linkNetwork;
        fields.put("transport", "unknown");
        if (manager == null) return;
        try {
            if (watch) {
                manager.registerDefaultNetworkCallback(listener);
                watching = true;
            }
        } catch (RuntimeException unavailable) {
            // The before and after snapshots can still detect some changes.
        }
        try {
            if (initial == null) {
                fields.put("transport", "offline");
                return;
            }
            NetworkCapabilities caps = manager.getNetworkCapabilities(initial);
            if (caps == null) return;
            String transport = transport(caps);
            fields.put("transport", transport);
            fields.put("validated", caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED));
            fields.put("captive", caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_CAPTIVE_PORTAL));
            fields.put("metered", !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED));
            int down = caps.getLinkDownstreamBandwidthKbps();
            int up = caps.getLinkUpstreamBandwidthKbps();
            if (down > 0) fields.put("down_kbps", down);
            if (up > 0) fields.put("up_kbps", up);
            LinkProperties link = manager.getLinkProperties(initial);
            if (link != null) describeLink(link);
            if (transport.equals("cellular")) describeMobile(context, catalog, caps);
        } catch (RuntimeException unsupported) {
            // Restricted APIs, missing telephony or incomplete OEM network data are optional.
        }
    }

    private Network current() {
        try {
            return manager == null ? null : manager.getActiveNetwork();
        } catch (RuntimeException unavailable) {
            return null;
        }
    }

    static String transport(NetworkCapabilities caps) {
        if (caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) return "vpn";
        if (caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)) return "wifi";
        if (caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR)) return "cellular";
        if (caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)) return "ethernet";
        return "other";
    }

    private void describeLink(LinkProperties link) throws JSONException {
        fields.put("proxy", link.getHttpProxy() != null);
        int mtu = Build.VERSION.SDK_INT >= 29 ? link.getMtu() : 0;
        if (mtu > 0 && mtu <= 65535) fields.put("mtu", mtu);
        int v4 = 0, v6 = 0;
        for (var address : link.getDnsServers()) {
            if (address instanceof Inet4Address) v4++;
            if (address instanceof Inet6Address) v6++;
        }
        fields.put("dns_v4", Math.min(255, v4));
        fields.put("dns_v6", Math.min(255, v6));
        boolean route4 = false, route6 = false;
        for (var route : link.getRoutes()) {
            if (!route.isDefaultRoute()) continue;
            var address = route.getDestination().getAddress();
            route4 |= address instanceof Inet4Address;
            route6 |= address instanceof Inet6Address;
        }
        fields.put("ipv4_default", route4);
        fields.put("ipv6_default", route6);
        if (Build.VERSION.SDK_INT >= 28) {
            fields.put("private_dns", !link.isPrivateDnsActive() ? "inactive" :
                    link.getPrivateDnsServerName() == null ? "active" : "strict");
        }
    }

    @SuppressWarnings("deprecation")
    private void describeMobile(Context context, ProviderCatalog catalog, NetworkCapabilities caps) throws JSONException {
        if (Build.VERSION.SDK_INT >= 28) {
            fields.put("roaming", !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_ROAMING));
        }
        // The network subtype may be redacted. Do not request phone-state or location access.
        try {
            NetworkInfo info = manager.getNetworkInfo(initial);
            if (info != null && info.getType() == ConnectivityManager.TYPE_MOBILE) {
                String radio = switch (info.getSubtype()) {
                    case 1, 2, 4, 7, 11, 16 -> "2G";
                    case 3, 5, 6, 8, 9, 10, 12, 14, 15, 17 -> "3G";
                    case 13, 19 -> "4G";
                    case 20 -> "5G";
                    default -> null;
                };
                if (radio != null) fields.put("radio", radio);
            }
        } catch (RuntimeException unavailable) { /* Optional estimate. */ }
        TelephonyManager phone = context.getSystemService(TelephonyManager.class);
        int sub = Build.VERSION.SDK_INT >= 30 ? SubscriptionManager.getActiveDataSubscriptionId()
                : SubscriptionManager.getDefaultDataSubscriptionId();
        if (phone == null || sub < 0) return;
        phone = phone.createForSubscriptionId(sub);
        String code = phone.getNetworkOperator();
        if (code != null && code.matches("[0-9]{5,6}") && !code.startsWith("000")) fields.put("plmn", code);
        String operator = ProviderCatalog.operatorForCode(code);
        if (operator == null) operator = catalog.operator(phone.getNetworkOperatorName());
        if (operator != null) fields.put("operator", operator);
    }

    JSONObject finish() throws JSONException {
        if (!Objects.equals(initial, current())) changed.set(true);
        fields.put("handover", changed.get() ? "changed" : watching ? "stable" : "unknown");
        close();
        return fields;
    }

    // Do not attempt to bypass a VPN, proxy or captive portal for optional follow-up measurements.
    boolean canMeasure() {
        if (initial == null || !initial.equals(current()) || changed.get()
                || !fields.optString("handover").equals("stable")) return false;
        try {
            NetworkCapabilities caps = manager.getNetworkCapabilities(initial);
            LinkProperties link = manager.getLinkProperties(initial);
            return caps != null && link != null && link.getHttpProxy() == null
                    && !fields.optBoolean("proxy", true) && !fields.optBoolean("captive", true)
                    && caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
                    && !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_CAPTIVE_PORTAL)
                    && !caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)
                    && transport(caps).equals(fields.optString("transport"));
        } catch (RuntimeException unavailable) {
            return false;
        }
    }

    @Override public void close() {
        if (watching) {
            watching = false;
            try { manager.unregisterNetworkCallback(listener); } catch (RuntimeException ignored) { }
        }
    }
}
