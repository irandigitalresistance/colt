package org.irandigitalresistance.colt;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.UUID;
import java.util.zip.ZipEntry;
import java.util.zip.ZipOutputStream;

/** Platform-neutral, deterministic apart from the per-export report identifier. */
final class LiveReport {
    private static final Map<String, String> SECTIONS = new LinkedHashMap<>();
    static {
        SECTIONS.put("connection", "service tunnel");
        SECTIONS.put("network", "network link optional");
        SECTIONS.put("methods", "method");
        SECTIONS.put("health-checks", "health");
        SECTIONS.put("traffic", "traffic");
        SECTIONS.put("dns", "dns");
        SECTIONS.put("android-system", "app system exit memory gap");
    }
    private final String appVersion;
    private final LiveSchema schema;

    LiveReport(String appVersion, LiveSchema schema) {
        this.appVersion = appVersion;
        this.schema = schema;
    }

    private static String explain(JSONObject s) throws Exception {
        StringBuilder text = new StringBuilder("COLT VPN diagnostics · UTC\n");
        text.append(LiveAnalysis.time(s.optLong("retained_from_ms"))).append(" to ")
                .append(LiveAnalysis.time(s.optLong("generated_utc_ms"))).append("\n\n");
        text.append("Last service state was ").append(s.optString("service_last").replace('_', ' '))
                .append(s.optBoolean("service_stale") ? " (stale)" : "")
                .append(". Last methods were TCP ").append(s.optString("tcp"))
                .append(" and UDP ").append(s.optString("udp")).append(".\n");
        text.append("The last observed network was ").append(s.optString("link_last")).append(". ");
        text.append(switch (s.optString("internet")) {
            case "possible_stall" -> "Traffic may still be stalled. Incoming data has not resumed.";
            case "no_underlying_link" -> "Android reported no network available to carry the VPN.";
            case "no_healthy_route" -> "Neither TCP nor UDP had a working gateway method.";
            case "android_validated_only" -> "Android marked the VPN as validated. Access to individual sites is unverified.";
            default -> "There is too little evidence to determine current internet access.";
        }).append('\n');
        text.append("Gateway checks including backups failed ").append(s.optLong("failed_checks"))
                .append(" of ").append(s.optLong("checks")).append(" times. Last verified reply was ")
                .append(LiveAnalysis.time(s.optLong("last_gateway_ms"))).append(".\n");
        text.append("Observed ").append(s.optLong("dns_answers")).append(" DNS answers and ")
                .append(s.optLong("dns_errors")).append(" DNS errors. Last answer was ")
                .append(LiveAnalysis.time(s.optLong("last_dns_answer_ms"))).append(".\n");
        text.append("Last tunnel sample showed ").append(s.optLong("tx")).append(" bytes sent and ")
                .append(s.optLong("rx")).append(" received. Last incoming sample was ")
                .append(LiveAnalysis.time(s.optLong("last_incoming_ms"))).append(".\n");
        text.append(s.optBoolean("possible_stall_observed") ? "Possible traffic stall observed.\n" :
                "No sustained outgoing-only pattern was observed. Silence alone is inconclusive.\n");
        text.append("Recorded ").append(s.optLong("retry_checks")).append(" offline retry checks and ")
                .append(s.optLong("recoveries")).append(" gateway recoveries or fallbacks.\n");
        if (s.optBoolean("truncated") || s.optLong("dropped") > 0) text.append("Some observations were omitted. The timeline is incomplete.\n");
        text.append("\nEvidence and possible causes, most recent 80 findings\n");
        JSONArray findings = s.getJSONArray("findings");
        if (findings.length() == 0) text.append("No specific cause was established in this window.\n");
        for (int i = 0; i < findings.length(); i++) {
            var f = findings.getJSONObject(i);
            text.append(LiveAnalysis.time(f.getLong("utc_ms"))).append(" · ").append(f.getString("certainty"))
                    .append(" · TCP ").append(f.optString("tcp")).append(", UDP ").append(f.optString("udp"))
                    .append(" · ").append(f.getString("detail"));
            if (f.has("duration_ms")) text.append(" (").append(f.optLong("duration_ms")).append(" ms)");
            text.append('\n');
        }
        return text.append("\nNo independent internet test was performed. Gateway replies do not prove internet access. ")
                .append("DNS covers visible UDP/53 only. Failed checks are not a packet loss measurement. ")
                .append("Android validation and timing correlations do not prove a cause.\n").toString();
    }

    byte[] build(LiveJournal.Snapshot snapshot, long now, long mono, long limit) throws Exception {
        List<JSONObject> events = new ArrayList<>();
        Set<String> exits = new HashSet<>();
        boolean truncated = snapshot.truncated();
        for (var row : snapshot.rows()) {
            if (!schema.accepts(row)) { truncated = true; continue; }
            if ("exit".equals(row.optString("kind")) &&
                    !exits.add(row.optString("process") + "/" + row.optLong("occurred_ms"))) continue;
            events.add(row);
        }
        while (true) {
            byte[] zip = pack(events, now, mono, truncated);
            if (zip.length <= Math.min(limit / 4, 4_000_000L)) return zip;
            if (events.size() < 2) throw new IOException("Archive exceeds the configured budget");
            events = events.subList((events.size() + 2) / 3, events.size());
            truncated = true;
        }
    }

    private static boolean extension(String method) {
        return method.startsWith("ech-") || method.startsWith("socks-");
    }

    private byte[] pack(List<JSONObject> events, long now, long mono, boolean truncated) throws Exception {
        String id = UUID.randomUUID().toString().replace("-", "");
        JSONObject summary = new LiveAnalysis().summarize(events, now, mono, truncated)
                .put("app_version", appVersion).put("report_id", id);
        JSONObject manifest = new JSONObject().put("schema", LiveSchema.VERSION)
                .put("generated_utc_ms", now).put("app_version", appVersion).put("report_id", id)
                .put("events", events.size()).put("truncated", truncated)
                .put("time", "UTC epoch ms and elapsed realtime ms. JSONL rows have v=1.")
                .put("health", "Verified COLT transactions, active and standby. Jitter is mean absolute successive latency change.")
                .put("traffic", "TUN interface bytes or legacy peer counters. Rates are bytes per second. Data counts omit TCP control-only segments.")
                .put("dns", "Visible UDP/53 header outcomes. Missing evidence is unknown.")
                .put("network", "OS observations. Optional pre-connection samples are separate. Return hops are TTL estimates.")
                .put("privacy", "Local observations only. No raw messages or addresses.");
        ByteArrayOutputStream bytes = new ByteArrayOutputStream();
        try (ZipOutputStream zip = new ZipOutputStream(bytes)) {
            zip.setLevel(3);
            entry(zip, "summary.txt", explain(summary));
            entry(zip, "summary.json", summary.toString());
            for (boolean errors : new boolean[]{false, true}) {
                begin(zip, errors ? "errors.jsonl" : "timeline.jsonl");
                for (var e : events) {
                    if (errors && !failure(e)) continue;
                    write(zip, e.toString() + "\n");
                }
                zip.closeEntry();
            }
            for (var section : SECTIONS.entrySet()) {
                Set<String> kinds = Set.of(section.getValue().split(" "));
                begin(zip, section.getKey() + ".json");
                write(zip, "{\"schema\":\"" + LiveSchema.VERSION + "\",\"events\":[");
                writeRows(zip, events, kinds);
                zip.closeEntry();
            }
            begin(zip, "simulator-feedback.json");
            // v1 readers have a closed vocabulary. Keep all extensions in the
            // detailed timeline and mark this compatibility subset incomplete.
            List<JSONObject> compatible = new ArrayList<>();
            for (var event : events) {
                if (!extension(event.optString("method")) && !extension(event.optString("previous"))) {
                    compatible.add(event);
                }
            }
            String head = new JSONObject().put("schema", LiveSchema.VERSION).put("report_id", id)
                    .put("app_version", appVersion).put("generated_utc_ms", now).put("truncated", truncated || compatible.size() != events.size()).toString();
            write(zip, head.substring(0, head.length() - 1) + ",\"events\":[");
            writeRows(zip, compatible, null);
            zip.closeEntry();
            entry(zip, "manifest.json", manifest.toString());
        }
        return bytes.toByteArray();
    }

    private static boolean failure(JSONObject e) {
        return e.has("result") && !"ok".equals(e.optString("result")) ||
                Set.of("failed", "denied", "lost", "revoked", "blocked").contains(e.optString("state")) ||
                "offline".equals(e.optString("method")) || "offline".equals(e.optString("transport")) ||
                e.optLong("dropped") > 0 || e.optLong("resets") > 0 || "exit".equals(e.optString("kind"));
    }

    private static void writeRows(OutputStream out, List<JSONObject> events, Set<String> kinds) throws IOException {
        boolean comma = false;
        for (var e : events) {
            if (kinds != null && !kinds.contains(e.optString("kind"))) continue;
            if (comma) out.write(',');
            write(out, e.toString());
            comma = true;
        }
        write(out, "]}");
    }

    private static void begin(ZipOutputStream zip, String name) throws IOException {
        ZipEntry entry = new ZipEntry(name);
        entry.setTime(0);
        zip.putNextEntry(entry);
    }

    private static void write(OutputStream out, String text) throws IOException {
        out.write(text.getBytes(StandardCharsets.UTF_8));
    }

    private static void entry(ZipOutputStream zip, String name, String content) throws IOException {
        begin(zip, name);
        write(zip, content);
        zip.closeEntry();
    }
}
