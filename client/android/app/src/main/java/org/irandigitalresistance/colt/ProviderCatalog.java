package org.irandigitalresistance.colt;

import android.content.Context;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.List;

/** A bundled snapshot keeps the app independent of the simulator at runtime. */
final class ProviderCatalog {
    record Option(String key, String title) {
        @Override public String toString() { return title; }
    }

    private final JSONObject providers;
    final List<Option> operators = new ArrayList<>();
    final List<Option> locations = new ArrayList<>();

    ProviderCatalog(Context context) throws IOException, JSONException {
        this(load(context));
    }

    private static JSONObject load(Context context) throws IOException, JSONException {
        try (var in = context.getAssets().open("networks.json")) {
            return new JSONObject(new String(VpnActivity.readProfile(in), StandardCharsets.UTF_8));
        }
    }

    ProviderCatalog(JSONObject catalog) throws JSONException {
        providers = catalog.getJSONObject("providers");
        operators.add(new Option("", "No provider selected"));
        locations.add(new Option("", "No location selected"));
        append(operators, providers);
        append(locations, catalog.getJSONObject("regions"));
        append(locations, catalog.getJSONObject("provinces"));
    }

    private static void append(List<Option> values, JSONObject entries) throws JSONException {
        List<Option> options = new ArrayList<>();
        for (var it = entries.keys(); it.hasNext();) {
            String key = it.next();
            JSONObject entry = entries.getJSONObject(key);
            options.add(new Option(key, entry.getString("en") + " · " + entry.getString("fa")));
        }
        options.sort(Comparator.comparing(Option::title, String.CASE_INSENSITIVE_ORDER));
        values.addAll(options);
    }

    String name(String key) {
        JSONObject provider = providers.optJSONObject(key);
        return provider == null ? "" : provider.optString("en");
    }

    java.util.Set<String> keys() {
        var result = new java.util.HashSet<String>();
        providers.keys().forEachRemaining(result::add);
        return result;
    }

    // PLMN allocations published in ITU Operational Bulletin 1260. Only use
    // assignments with a corresponding entry in the bundled provider catalog.
    static String operatorForCode(String code) {
        return switch (code == null ? "" : code) {
            case "43208" -> "shatel-mobile";
            case "43211" -> "mci";
            case "43220" -> "rightel";
            case "43232", "43270" -> "tci";
            case "43235" -> "irancell";
            case "43244" -> "mobinnet";
            case "43249" -> "mabna";
            case "43250" -> "shatel";
            case "43251" -> "pishgaman";
            case "43252" -> "asiatech";
            default -> null;
        };
    }

    String operator(String name) throws JSONException {
        if (name == null || name.trim().isEmpty()) return null;
        return match(name.trim(), false);
    }

    String byASN(String asn) {
        try { return match(asn, true); } catch (JSONException unavailable) { return null; }
    }

    private String match(String text, boolean asn) throws JSONException {
        String found = null;
        for (var it = providers.keys(); it.hasNext();) {
            String key = it.next();
            JSONObject entry = providers.getJSONObject(key);
            boolean equal = !asn && (text.equalsIgnoreCase(key) || text.equalsIgnoreCase(entry.getString("en"))
                    || text.equalsIgnoreCase(entry.getString("fa")));
            JSONArray names = entry.getJSONArray(asn ? "asns" : "aliases");
            for (int i = 0; i < names.length(); i++) equal |= text.equalsIgnoreCase(names.getString(i));
            if (equal) {
                if (found != null) return null;
                found = key;
            }
        }
        return found;
    }
}
