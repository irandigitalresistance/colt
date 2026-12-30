package org.irandigitalresistance.colt;

import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.concurrent.TimeUnit;
import java.util.regex.Pattern;

import javax.net.ssl.HttpsURLConnection;

/** Both operations are explicit, per-session choices. No profile data goes to the lookup service. */
final class NetworkExtras {
    private static final String LOOKUP = "https://ipwho.is/?fields=success,country_code,connection.asn";
    private static final Pattern IPV4 = Pattern.compile("[0-9]{1,3}(?:\\.[0-9]{1,3}){3}");

    record Lookup(String verification, String asn) {}

    static Lookup lookup() throws Exception {
        HttpsURLConnection request = (HttpsURLConnection) new URL(LOOKUP).openConnection();
        request.setConnectTimeout(4000);
        request.setReadTimeout(4000);
        request.setInstanceFollowRedirects(false);
        request.setUseCaches(false);
        request.setRequestProperty("Accept", "application/json");
        request.setRequestProperty("User-Agent", "Android");
        try {
            if (request.getResponseCode() != 200) throw new IOException("Lookup unavailable");
            try (InputStream input = request.getInputStream()) {
                return parseLookup(readSmall(input));
            }
        } finally {
            request.disconnect();
        }
    }

    static Lookup parseLookup(String text) throws Exception {
        JSONObject body = new JSONObject(text);
        String country = body.getString("country_code");
        String number = String.valueOf(body.getJSONObject("connection").get("asn"));
        if (!Boolean.TRUE.equals(body.get("success")) || !country.matches("[A-Z]{2}")
                || !number.matches("[1-9][0-9]{0,9}") || Long.parseLong(number) > 4294967295L) {
            throw new IOException("Invalid lookup");
        }
        return new Lookup(country.equals("IR") ? "consistent" : "different", "AS" + number);
    }

    static GatewaySample ping(String gateway) throws Exception {
        // Only the literal IPv4 gateway in the version 2 profile previously validated by the Go engine.
        if (gateway == null || !IPV4.matcher(gateway).matches()) throw new IOException("No gateway");
        for (String part : gateway.split("\\.")) if (Integer.parseInt(part) > 255) throw new IOException("Invalid gateway");
        ProcessBuilder command = new ProcessBuilder("/system/bin/ping", "-n", "-c", "3", "-W", "1", "-w", "5", gateway);
        command.environment().put("LC_ALL", "C");
        Process process = command.redirectErrorStream(true).start();
        try (InputStream input = process.getInputStream()) {
            if (!process.waitFor(6, TimeUnit.SECONDS)) return new GatewaySample("unavailable", List.of());
            return GatewaySample.parse(readSmall(input));
        } finally {
            process.destroyForcibly();
        }
    }

    private static String readSmall(InputStream input) throws IOException {
        ByteArrayOutputStream bytes = new ByteArrayOutputStream();
        byte[] buffer = new byte[512];
        for (int n; (n = input.read(buffer)) != -1;) {
            if (bytes.size() + n > 4096) throw new IOException("Response too long");
            bytes.write(buffer, 0, n);
        }
        return bytes.toString(StandardCharsets.UTF_8.name());
    }

    private NetworkExtras() {}
}
