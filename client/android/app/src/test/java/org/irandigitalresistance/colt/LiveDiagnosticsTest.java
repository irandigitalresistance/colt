package org.irandigitalresistance.colt;

import org.json.JSONObject;
import org.junit.Rule;
import org.junit.Test;
import org.junit.rules.TemporaryFolder;

import java.io.ByteArrayInputStream;
import java.io.File;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.StandardOpenOption;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Set;
import java.util.zip.ZipInputStream;

import static org.junit.Assert.*;

public class LiveDiagnosticsTest {
    @Rule public TemporaryFolder temp = new TemporaryFolder();
    private final LiveSchema schema = new LiveSchema(Set.of("irancell"));
    private final long now = System.currentTimeMillis();

    private JSONObject row(long offset, String kind, Object... parts) throws Exception {
        return LiveSchema.event(kind, parts).put("v", 1).put("utc_ms", now + offset).put("mono_ms", 100_000 + offset);
    }

    private JSONObject health(long offset, String protocol, String status, String role) throws Exception {
        return row(offset, "health", "protocol", protocol, "role", role, "method", "wireguard",
                "count", 1, "mean_ms", 610, "max_ms", 610, "age_ms", 0, "result", status);
    }

    private JSONObject traffic(long offset, int sent, int received) throws Exception {
        return row(offset, "traffic", "sent", sent, "received", received, "tx", 240, "rx", 120,
                "duration_ms", offset, "up_bps", 1, "down_bps", 0, "window_ms", 4000);
    }

    @Test public void storageBoundExpiryTornWriteAndReopen() throws Exception {
        File dir = temp.newFolder();
        var journal = new LiveJournal(dir, schema);
        long limit = 100_000;
        for (int i = 0; i < 900; i++) {
            journal.append(traffic(i, 30, 20), now, 5000+i, limit);
            if (i % 20 == 0) {
                long n = 0;
                for (File f : dir.listFiles()) n += f.length();
                assertTrue(n <= limit * 3 / 4);
            }
        }
        var reopened = new LiveJournal(dir, schema);
        var rows = reopened.snapshot(now, 6000, limit).rows();
        assertTrue(rows.size() > 0 && rows.size() < 900);
        assertEquals(899, rows.get(rows.size()-1).getInt("duration_ms"));
        for (File f : dir.listFiles()) if (f.getName().endsWith(".jsonl"))
            Files.write(f.toPath(), "{\"private_key\":\"secret".getBytes(StandardCharsets.UTF_8), StandardOpenOption.APPEND);
        reopened.append(row(1000, "service", "state", "running"), now, 6100, limit);
        var repaired = reopened.snapshot(now, 6200, limit).rows();
        assertEquals("running", repaired.get(repaired.size()-1).getString("state"));
        assertTrue(reopened.snapshot(now, 2_000_000, limit).rows().isEmpty());
        assertTrue(reopened.snapshot(now + LiveJournal.WINDOW + 5000, 0, limit).rows().isEmpty());
    }

    @Test public void rejectsArbitraryStringsAndUnknownColumnsTwice() throws Exception {
        List<JSONObject> bad = List.of(
                row(1, "app", "state", "secret"), row(2, "method", "method", "192.0.2.1"),
                row(3, "dns", "name", "private.example"), row(4, "network", "operator", "private"),
                row(5, "service", "secret", "private"), row(6, "traffic", "tx", "123"),
                row(7, "health", "result", "credential"), row(8, "optional", "asn", "AS99999999999"),
                row(9, "system", "interactive", "true"), row(10, "raw", "key", "secret"));
        var j = new LiveJournal(temp.newFolder(), schema);
        for (var e : bad) {
            assertFalse(schema.accepts(e));
            j.append(e, now, 2000, LiveJournal.DEFAULT);
        }
        assertTrue(j.snapshot(now, 3000, LiveJournal.DEFAULT).rows().isEmpty());
        var files = unpack(new LiveReport("0.0.25", schema)
                .build(new LiveJournal.Snapshot(bad, false), now, 2000, LiveJournal.DEFAULT));
        assertEquals(13, files.size());
        assertTrue(files.get("timeline.jsonl").isEmpty());
        assertTrue(new JSONObject(files.get("summary.json")).getBoolean("truncated"));
        for (String value : files.values()) {
            for (String token : List.of("secret", "192.0.2.1", "private.example", "credential", "AS99999999999"))
                assertFalse(value.contains(token));
        }
    }

    @Test public void distinguishDnsStallAndRecoveryFromIdle() throws Exception {
        var rows = new ArrayList<JSONObject>();
        rows.add(row(0, "service", "state", "running", "profile", 2));
        rows.add(row(1, "method", "protocol", "tcp", "method", "wireguard", "reason", "initial"));
        rows.add(health(3, "tcp", "ok", "active"));
        rows.add(health(5, "udp", "timeout", "active"));
        rows.add(row(10, "dns", "result", "servfail", "count", 3, "mean_ms", 15, "max_ms", 16, "age_ms", 2));
        for (int i = 1; i <= 3; i++) rows.add(traffic(i * 4000, 50, 0));
        JSONObject outage = new LiveAnalysis().summarize(rows, now+12000, 112000, false);
        assertEquals("possible_stall", outage.getString("internet"));
        for (String code : List.of("udp_only", "slow_gateway", "dns_gateway", "stall"))
            assertTrue(outage.getJSONArray("findings").toString().contains(code));
        rows.add(traffic(15000, 0, 0));
        assertEquals("possible_stall", new LiveAnalysis().summarize(rows, now+15000, 115000, false).getString("internet"));
        rows.add(traffic(16000, 80, 90));
        rows.add(row(17000, "method", "protocol", "udp", "method", "offline", "reason", "no_healthy_route"));
        for (int i=0; i<3; i++) rows.add(health(18000+i,"udp","timeout","retry"));
        rows.add(row(19000, "method", "protocol", "udp", "method", "wireguard", "reason", "recovered"));
        rows.add(row(20000, "network", "transport", "offline", "handover", "changed"));
        rows.add(row(21000, "system", "restricted", true));
        JSONObject report = new LiveAnalysis().summarize(rows, now+22000, 122000, false);
        assertEquals("no_underlying_link", report.getString("internet"));
        assertEquals(3, report.getInt("retry_checks"));
        assertEquals(1, report.getInt("recoveries"));
        for (String code : List.of("traffic_resumed", "repeated_udp", "udp_recovery", "network_change", "outage", "background"))
            assertTrue(report.getJSONArray("findings").toString().contains(code));
        rows.clear();
        rows.add(row(0, "service", "state", "running", "profile", 1));
        for (int i = 1; i <= 9; i++) rows.add(traffic(i * 4000, 0, 0));
        JSONObject silent = new LiveAnalysis().summarize(rows, now+37000, 137000, false);
        assertEquals("unverified", silent.getString("internet"));
        assertFalse(silent.getBoolean("possible_stall_observed"));
        assertTrue(silent.getJSONArray("findings").toString().contains("idle"));
    }

    @Test public void recentExitOverridesAStaleRunningState() throws Exception {
        var rows = List.of(row(0, "service", "state", "running", "profile", 2),
                health(1, "tcp", "ok", "active"),
                row(4000, "exit", "process", "methods", "occurred_ms", now+3000, "exit_code", 10));
        JSONObject report = new LiveAnalysis().summarize(rows, now+5000, 105000, false);
        assertEquals("process_exited", report.getString("service_last"));
        assertEquals("no_recent_active_reply", report.getString("gateway"));
    }

    @Test public void archiveHasCompleteTypedProjectionAndNoRawStream() throws Exception {
        var rows = List.of(row(0, "service", "state", "running", "profile", 2),
                row(1, "network", "transport", "cellular", "operator", "irancell", "handover", "stable"),
                health(2, "udp", "timeout", "active"), traffic(4000, 3, 0));
        var contents = new LiveReport("0.0.25", schema).build(new LiveJournal.Snapshot(rows, false), now+4000, 104000, 1_000_000);
        assertTrue(contents.length < 250000);
        var files = unpack(contents);
        assertEquals(13, files.size());
        assertEquals(4, files.get("timeline.jsonl").lines().count());
        assertEquals(1, files.get("errors.jsonl").lines().count());
        for (var entry : files.entrySet()) if (entry.getKey().endsWith(".json"))
            assertEquals(LiveSchema.VERSION, new JSONObject(entry.getValue()).getString("schema"));
        assertEquals(4, new JSONObject(files.get("simulator-feedback.json")).getJSONArray("events").length());
        assertTrue(files.get("summary.txt").contains("timeout"));
    }

    private HashMap<String, String> unpack(byte[] data) throws Exception {
        var files = new HashMap<String, String>();
        try (ZipInputStream in = new ZipInputStream(new ByteArrayInputStream(data))) {
            for (var e = in.getNextEntry(); e != null; e = in.getNextEntry())
                assertNull(files.put(e.getName(), new String(in.readAllBytes(), StandardCharsets.UTF_8)));
        }
        return files;
    }
}
