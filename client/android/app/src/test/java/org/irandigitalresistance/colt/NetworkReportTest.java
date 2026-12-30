package org.irandigitalresistance.colt;

import org.json.JSONArray;
import org.json.JSONObject;
import org.junit.Test;

import java.io.ByteArrayInputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.zip.ZipInputStream;

import static org.junit.Assert.*;

public class NetworkReportTest {
    @Test public void providerSignalsAreIndependent() throws Exception {
        String catalogJson = new String(Files.readAllBytes(Path.of("src/main/assets/networks.json")), StandardCharsets.UTF_8);
        ProviderCatalog catalog = new ProviderCatalog(new JSONObject(catalogJson));
        assertEquals(52, catalog.operators.size());
        assertEquals(37, catalog.locations.size());
        assertEquals("irancell", ProviderCatalog.operatorForCode("43235"));
        assertEquals("mci", catalog.operator("MCCI"));
        assertNull(ProviderCatalog.operatorForCode("99999"));
        assertNull(catalog.operator("private-test-name"));
        var result = NetworkExtras.parseLookup("{\"success\":true,\"country_code\":\"IR\","
                + "\"ip\":\"192.0.2.7\",\"connection\":{\"asn\":31549}}");
        assertEquals("consistent", result.verification());
        assertEquals("AS31549", result.asn());
        assertEquals("shatel", catalog.byASN(result.asn()));
        assertEquals("different", NetworkExtras.parseLookup(
                "{\"success\":true,\"country_code\":\"NL\",\"connection\":{\"asn\":65537}}").verification());
        assertThrows(Exception.class, () -> NetworkExtras.parseLookup(
                "{\"success\":true,\"country_code\":\"NL\",\"connection\":{\"asn\":\"private-test-name\"}}"));
        assertThrows(Exception.class, () -> NetworkExtras.parseLookup("{\"success\":false}"));
    }

    @Test public void echoHasExplicitAssumptionsAndNeverStoresAddresses() {
        String reply = "64 bytes from 192.0.2.44: icmp_seq=1 ttl=51 time=27.8 ms\n";
        String footer = "3 packets transmitted, 2 received";
        var sample = GatewaySample.parse(reply + reply.replace("seq=1", "seq=2") + footer);
        assertEquals(64, sample.assumedTTL());
        assertEquals(28, sample.replies.get(0).millis());
        assertTrue(sample.description().contains("hops 13"));
        assertFalse(sample.description().contains("192.0.2"));
        assertEquals(0, GatewaySample.parse(reply + "icmp_seq=2 ttl=52 time=25 ms\n" + footer).assumedTTL());
        assertEquals("no-reply", GatewaySample.parse("3 packets transmitted, 0 received").status);
        assertEquals("unavailable", GatewaySample.parse("permission denied").status);
        assertEquals("unavailable", GatewaySample.parse("3 packets transmitted, 2 received").status);
    }

    @Test public void archiveIsExactlyWhatWasReviewed() throws Exception {
        JSONObject network = new JSONObject().put("transport", "cellular").put("operator", "mci")
                .put("plmn", "43211").put("handover", "stable");
        JSONObject test = new JSONObject().put("methods", new JSONArray()).put("date", "2026-12-01")
                .put("text", "raw UI text").put("version", 2).put("duration_ms", 120);
        var report = new NetworkReport(test, network);
        report.lookup = new NetworkExtras.Lookup("consistent", "AS31549");
        String reviewed = report.json("shatel", "ir-23", false);
        assertFalse(reviewed.contains("43211"));
        assertFalse(reviewed.contains("raw UI text"));
        assertFalse(reviewed.contains("operator"));
        JSONObject parsed = new JSONObject(reviewed);
        assertEquals("AS31549", parsed.getString("observed_asn"));
        assertEquals("shatel", parsed.getString("reported_isp"));
        assertEquals("ir-23", parsed.getString("province"));
        assertEquals(parsed.getString("report_id"), new JSONObject(report.json("", "", true)).getString("report_id"));
        assertTrue(report.json("", "", true).contains("43211"));
        try (ZipInputStream zip = new ZipInputStream(new ByteArrayInputStream(NetworkReport.archive(reviewed)))) {
            var entry = zip.getNextEntry();
            assertEquals("report.json", entry.getName());
            assertNull(entry.getExtra());
            assertEquals(reviewed, new String(zip.readAllBytes(), StandardCharsets.UTF_8));
            assertNull(zip.getNextEntry());
        }
    }
}
