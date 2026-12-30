package org.irandigitalresistance.colt;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.Calendar;
import java.util.GregorianCalendar;
import java.util.UUID;
import java.util.zip.ZipEntry;
import java.util.zip.ZipOutputStream;

/** Private feedback format. One test keeps one random report ID, including across repeat saves. */
final class NetworkReport {
    private final String id = UUID.randomUUID().toString().replace("-", "");
    private final JSONObject test;
    private final JSONObject network;
    NetworkExtras.Lookup lookup = new NetworkExtras.Lookup("skipped", null);
    GatewaySample path;

    NetworkReport(JSONObject test, JSONObject network) {
        this.test = test;
        this.network = network;
    }

    private static String yesNo(JSONObject fields, String key) {
        return !fields.has(key) ? "unknown" : fields.optBoolean(key) ? "yes" : "no";
    }

    boolean hasOperator() { return network.has("operator") || network.has("plmn"); }

    String ispSummary(ProviderCatalog catalog) {
        if (lookup.asn() == null) return "ISP unavailable. You can select your provider below.";
        String key = catalog.byASN(lookup.asn());
        return lookup.asn() + " · " + (key == null ? "Outside the provider catalog" : catalog.name(key))
                + (lookup.verification().equals("different") ? " · Outside Iran indicated" : " · Iran indicated");
    }

    String overview(ProviderCatalog catalog, boolean shareOperator) {
        StringBuilder text = new StringBuilder(test.optString("date")).append(" UTC · ")
                .append(network.optString("transport")).append(" · ").append(network.optString("handover"));
        if (network.has("radio")) text.append(" · ").append(network.optString("radio"));
        if ("cellular".equals(network.optString("transport"))) {
            if (shareOperator) {
                String name = catalog.name(network.optString("operator"));
                text.append("\nRegistered operator  ").append(name.isEmpty() ? "unknown" : name);
                if (network.has("plmn")) text.append(" · MCC/MNC ").append(network.optString("plmn"));
            }
            text.append("\nRoaming  ").append(yesNo(network, "roaming"));
        }
        text.append("\nInternet validated  ").append(yesNo(network, "validated"))
                .append(" · Metered  ").append(yesNo(network, "metered"))
                .append("\nCaptive portal  ").append(yesNo(network, "captive"))
                .append(" · Proxy  ").append(yesNo(network, "proxy"))
                .append("\nDefault routes · IPv4 ").append(yesNo(network, "ipv4_default"))
                .append(" · IPv6 ").append(yesNo(network, "ipv6_default"))
                .append("\nDNS servers · IPv4 ").append(network.optString("dns_v4", "—"))
                .append(" · IPv6 ").append(network.optString("dns_v6", "—"))
                .append("\nPrivate DNS  ").append(network.optString("private_dns", "unknown"))
                .append(" · MTU ").append(network.optString("mtu", "unknown"));
        if (network.has("down_kbps") || network.has("up_kbps")) {
            text.append("\nAndroid link estimates (kbit/s)\nDown ").append(network.optString("down_kbps", "—"))
                    .append(" · Up ").append(network.optString("up_kbps", "—"));
        }
        if ("changed".equals(network.optString("handover"))) {
            text.append("\nThe network changed. Run again on a single connection for a provider comparison.");
        }
        return text.toString();
    }

    String json(String provider, String location, boolean shareOperator) throws JSONException {
        JSONObject snapshot = new JSONObject(network.toString());
        if (!shareOperator) {
            snapshot.remove("operator");
            snapshot.remove("plmn");
        }
        JSONObject colt = new JSONObject()
                .put("app_version", BuildConfig.VERSION_NAME)
                .put("duration_ms", test.getLong("duration_ms"))
                .put("network", snapshot)
                .put("methods", test.getJSONArray("methods"));
        if (path != null) {
            JSONArray replies = new JSONArray();
            for (var reply : path.replies) {
                replies.put(new JSONObject().put("ttl", reply.ttl()).put("rtt_ms", reply.millis()));
            }
            JSONObject ping = new JSONObject().put("status", path.status).put("replies", replies);
            int initial = path.assumedTTL();
            if (initial > 0) {
                ping.put("assumed_initial_ttl", initial);
                ping.put("estimated_return_hops", initial - path.replies.get(0).ttl());
            }
            colt.put("gateway_echo", ping);
        }
        JSONObject body = new JSONObject()
                .put("schema", "colt-diagnostics/v1")
                .put("report_id", id)
                .put("observed_date", test.getString("date"))
                .put("profile", "colt-vpn-v" + test.getInt("version"))
                .put("tests_version", 1)
                .put("mode", "online")
                .put("verification", lookup.verification())
                .put("attempts", new JSONArray())
                .put("colt", colt);
        if (!provider.isEmpty()) body.put("reported_isp", provider);
        if (!location.isEmpty()) body.put(location.startsWith("ir-") ? "province" : "region", location);
        if (lookup.asn() != null) body.put("observed_asn", lookup.asn());
        return body.toString(2) + "\n";
    }

    static byte[] archive(String reviewedJson) throws IOException {
        byte[] raw = reviewedJson.getBytes(StandardCharsets.UTF_8);
        if (raw.length > 65536) throw new IOException("Report too large");
        ByteArrayOutputStream buffer = new ByteArrayOutputStream();
        try (ZipOutputStream zip = new ZipOutputStream(buffer)) {
            ZipEntry entry = new ZipEntry("report.json");
            entry.setTime(new GregorianCalendar(1980, Calendar.JANUARY, 1).getTimeInMillis());
            zip.putNextEntry(entry);
            zip.write(raw);
            zip.closeEntry();
        }
        if (buffer.size() > 65536) throw new IOException("Archive too large");
        return buffer.toByteArray();
    }
}
