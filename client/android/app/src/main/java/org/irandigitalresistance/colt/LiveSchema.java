package org.irandigitalresistance.colt;

import org.json.JSONObject;

import java.util.Arrays;
import java.util.HashMap;
import java.util.Map;
import java.util.Set;

/** The sole boundary for events entering storage or leaving the app. No free text. */
final class LiveSchema {
    static final String VERSION = "colt-live/v1";
    private static final String COMMON = "v utc_ms mono_ms kind ";
    private static final String CHECK = "result count mean_ms max_ms jitter_ms age_ms";
    private static final Map<String, String> FIELDS = new HashMap<>();
    private static final Map<String, Set<String>> ENUM = new HashMap<>();
    private static final Set<String> FLAGS = words("validated captive roaming metered proxy ipv4_default ipv6_default " +
            "power_save doze interactive exempt restricted foreground handshake active");
    private static final Set<String> METHODS = words("wireguard openvpn-tcp openvpn-udp shadowsocks shadowsocks-2022 " +
            "hysteria2 hysteria tuic https-connect ssh vless-tls vless-ws vless-http vless-grpc vless-httpupgrade vless-quic vmess-tls vmess-ws vmess-http vmess-grpc vmess-httpupgrade vmess-quic trojan-tls trojan-ws trojan-http trojan-grpc trojan-httpupgrade trojan-quic connect-udp connect-ip openconnect amneziawg-go naive-h2 naive-h3 bale offline none " +
            "socks-shadowsocks socks-shadowsocks-2022 ech-hysteria2 ech-hysteria ech-tuic ech-https-connect " +
            "socks-https-connect socks-ssh ech-vless-tls socks-vless-tls ech-vless-ws socks-vless-ws ech-vless-http " +
            "socks-vless-http ech-vless-grpc socks-vless-grpc ech-vless-httpupgrade socks-vless-httpupgrade " +
            "ech-vless-quic ech-vmess-tls socks-vmess-tls ech-vmess-ws socks-vmess-ws ech-vmess-http socks-vmess-http " +
            "ech-vmess-grpc socks-vmess-grpc ech-vmess-httpupgrade socks-vmess-httpupgrade ech-vmess-quic " +
            "ech-trojan-tls socks-trojan-tls ech-trojan-ws socks-trojan-ws ech-trojan-http socks-trojan-http " +
            "ech-trojan-grpc socks-trojan-grpc ech-trojan-httpupgrade socks-trojan-httpupgrade ech-trojan-quic " +
            "ech-connect-udp ech-connect-ip ech-naive-h2 socks-naive-h2 ech-naive-h3");
    static {
        FIELDS.put("health", "protocol method role " + CHECK);
        FIELDS.put("dns", CHECK);
        FIELDS.put("method", "protocol method previous reason");
        FIELDS.put("traffic", "tx rx sent received window_ms up_bps down_bps duration_ms dropped handshake incoming_data outgoing_data resets unanswered_ms idle_ms");
        FIELDS.put("service", "state profile foreground mtu");
        FIELDS.put("network", "transport handover validated captive metered roaming proxy mtu dns_v4 dns_v6 " +
                "ipv4_default ipv6_default private_dns up_kbps down_kbps plmn operator radio");
        FIELDS.put("link", "state transport");
        FIELDS.put("tunnel", "active validated mtu");
        FIELDS.put("system", "power_save doze interactive exempt restricted data_saver");
        FIELDS.put("app", "state");
        FIELDS.put("exit", "process exit_code occurred_ms");
        FIELDS.put("memory", "level");
        FIELDS.put("optional", "asn isp echoes sent mean_ms jitter_ms estimated_hops assumed_ttl");
        FIELDS.put("gap", "dropped");
        ENUM.put("method", METHODS);
        ENUM.put("previous", METHODS);
        ENUM.put("protocol", words("tcp udp"));
        ENUM.put("role", words("active candidate retry"));
        ENUM.put("reason", words("initial recovered active_check_failed no_healthy_route legacy snapshot"));
        ENUM.put("result", words("ok timeout refused reset unreachable transport meeting-required meeting-invalid meeting-expired data-disabled meeting-unavailable peer-unavailable gateway-auth dns_error no_answer nxdomain servfail truncated"));
        ENUM.put("state", words("starting running stopping stopped revoked failed denied requested ready lost available " +
                "foreground background vpn_open vpn_close blocked unblocked"));
        ENUM.put("process", words("app methods vpn"));
        ENUM.put("transport", words("wifi ethernet cellular vpn offline other unknown"));
        ENUM.put("handover", words("changed stable unknown"));
        ENUM.put("private_dns", words("active inactive strict"));
        ENUM.put("radio", words("2G 3G 4G 5G"));
        ENUM.put("data_saver", words("off on exempt unknown"));
    }

    private final Set<String> providers;

    LiveSchema(Set<String> providers) { this.providers = providers; }

    private static Set<String> words(String text) {
        return Set.copyOf(Arrays.asList(text.split(" ")));
    }

    boolean accepts(JSONObject row) {
        if (row == null || row.optInt("v") != 1 || !row.has("mono_ms") || !row.has("utc_ms")) return false;
        String fields = FIELDS.get(row.optString("kind"));
        if (fields == null || !(row.opt("kind") instanceof String)) return false;
        String allowed = " " + COMMON + fields + " ";
        for (var keys = row.keys(); keys.hasNext();) {
            String key = keys.next();
            if (key.isEmpty() || key.contains(" ") || !allowed.contains(" " + key + " ")) return false;
            Object x = row.opt(key);
            if (key.equals("kind")) continue;
            if (FLAGS.contains(key)) {
                if (!(x instanceof Boolean)) return false;
            } else if (ENUM.containsKey(key)) {
                if (!(x instanceof String) || !ENUM.get(key).contains(x)) return false;
            } else if (key.equals("operator") || key.equals("isp")) {
                if (!(x instanceof String) || !providers.contains(x)) return false;
            } else if (key.equals("plmn")) {
                if (!(x instanceof String s) || !s.matches("(?!000)[0-9]{5,6}")) return false;
            } else if (key.equals("asn")) {
                if (!(x instanceof String s) || !s.matches("AS[1-9][0-9]{0,9}") ||
                        Long.parseLong(s.substring(2)) > 4294967295L) return false;
            } else if (!(x instanceof Integer || x instanceof Long) || ((Number)x).longValue() < 0) return false;
        }
        return true;
    }

    static JSONObject event(String kind, Object... pairs) {
        try {
            JSONObject row = new JSONObject().put("kind", kind);
            for (int i = 0; i < pairs.length; i += 2) row.put((String)pairs[i], pairs[i+1]);
            return row;
        } catch (Exception ignored) { return new JSONObject(); }
    }
}
