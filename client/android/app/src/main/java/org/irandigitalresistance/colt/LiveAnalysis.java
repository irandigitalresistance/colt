package org.irandigitalresistance.colt;

import org.json.JSONArray;
import org.json.JSONObject;

import java.time.Instant;
import java.util.ArrayDeque;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

/** Interpret observations without changing the route, retrying or contacting a service. */
final class LiveAnalysis {
    private final Map<String, Long> lastFlag = new HashMap<>();
    private final ArrayDeque<JSONObject> findings = new ArrayDeque<>();
    private final Map<String, Long> outage = new HashMap<>();
    private final Map<String, Long> good = new HashMap<>();
    private final Map<String, String> methods = new HashMap<>();
    private final Map<String, String> outcomes = new HashMap<>();
    private final Map<String, Integer> streak = new HashMap<>();
    private String service = "unknown", dns = "unknown", link = "unknown", validation = "unknown";
    private long checked, failed, dnsAnswers, dnsErrors, idle, waiting, lastTraffic, lastReply, lastGateway, lastDns;
    private long duration, upload, download, dropped, retries, recoveries, lastMono, lastService;
    private long serviceUtc, stalledSince, resets;
    private boolean active, sawStall;
    private int profile;

    static String time(long stamp) { return stamp > 0 ? Instant.ofEpochMilli(stamp).toString() : "unknown"; }

    private void flag(JSONObject e, String code, String description, boolean suspected, long durationMs) throws Exception {
        long now = e.getLong("mono_ms");
        if (lastFlag.containsKey(code) && now >= lastFlag.get(code) && now - lastFlag.get(code) < 10_000) return;
        lastFlag.put(code, now);
        JSONObject f = new JSONObject().put("utc_ms", e.getLong("utc_ms")).put("code", code)
                .put("certainty", suspected ? "suspected" : "observed").put("detail", description)
                .put("tcp", method("tcp")).put("udp", method("udp"));
        if (durationMs >= 0) f.put("duration_ms", durationMs);
        if (findings.size() >= 80) findings.removeFirst();
        findings.add(f);
    }

    private String method(String protocol) { return methods.getOrDefault(protocol, "unknown"); }
    private boolean recent(long then, long now) { return then > 0 && now >= then && now - then <= 15_000; }
    private boolean reachable(long now) { return recent(good.getOrDefault("tcp", 0L), now) || recent(good.getOrDefault("udp", 0L), now); }

    private void reset() {
        methods.clear();
        outcomes.clear();
        outage.clear();
        good.clear();
        streak.clear();
        lastFlag.clear();
        lastTraffic = waiting = idle = duration = upload = download = stalledSince = 0;
        validation = link = dns = "unknown";
    }

    private void observe(JSONObject e) throws Exception {
        long now = e.getLong("mono_ms"), utc = e.getLong("utc_ms");
        long count = e.optLong("count", 1);
        String protocol = e.optString("protocol"), result = e.optString("result");
        String method = e.optString("method");
        boolean ok = "ok".equals(result);
        dropped += e.optLong("dropped");
        if (now + 1000 < lastMono) { reset(); active = false; service = "unknown"; }
        lastMono = now;
        switch (e.getString("kind")) {
            case "service" -> {
                String state = e.optString("state");
                if ("requested".equals(state) || ("starting".equals(state) && !"starting".equals(service))) reset();
                if (e.has("profile")) profile = e.optInt("profile");
                service = state;
                lastService = now;
                serviceUtc = utc;
                active = state.equals("running") || state.equals("stopping");
                if (state.equals("revoked") || state.equals("denied") || state.equals("failed"))
                    flag(e, state, "VPN service or permission event — " + state, false, -1);
            }
            case "method" -> {
                methods.put(protocol, method);
                String reason = e.optString("reason");
                if (method.equals("offline")) {
                    good.remove(protocol);
                    outage.putIfAbsent(protocol, now);
                    flag(e, protocol + "_offline", "No healthy " + protocol.toUpperCase(java.util.Locale.ROOT) + " method selected.", false, -1);
                } else if (reason.equals("recovered") || reason.equals("active_check_failed")) {
                    Long since = outage.remove(protocol);
                    recoveries++;
                    flag(e, protocol + "_recovery", "Gateway checks selected " + method + " after a failure. Internet recovery remains unverified.",
                            false, since == null ? -1 : Math.max(0, now - since));
                }
            }
            case "health" -> {
                checked += count;
                if (!ok) failed += count;
                String role = e.optString("role");
                boolean current = role.equals("active") || method.equals(method(protocol));
                if (ok) lastGateway = Math.max(lastGateway, utc - e.optLong("age_ms"));
                if (role.equals("retry")) {
                    retries += count;
                    if (!ok && streak.merge(protocol, (int)count, Integer::sum) >= 3)
                        flag(e, "repeated_" + protocol, "Three or more retry checks failed on " + protocol + ".", false, -1);
                }
                if (!current) break;
                // A delayed batch from a retired route must not override its replacement.
                if (methods.containsKey(protocol) && !method.equals(method(protocol))) break;
                outcomes.put(protocol, result);
                if (ok) {
                    good.put(protocol, now - e.optLong("age_ms"));
                    streak.remove(protocol);
                    Long since = outage.remove(protocol);
                    if (since != null) {
                        recoveries++;
                        flag(e, protocol + "_recovery", "Active " + protocol + " gateway check recovered.", false, now - since);
                    }
                } else {
                    good.remove(protocol);
                    outage.putIfAbsent(protocol, now);
                    flag(e, protocol + "_failed", method + " failed the active " + protocol + " gateway check (" + result + ").", false, -1);
                }
                if (recent(good.getOrDefault("tcp", 0L), now) && outage.containsKey("udp"))
                    flag(e, "udp_only", "TCP checks replied while UDP checks failed.", false, -1);
                if (e.optLong("mean_ms") >= 500) flag(e, "slow_gateway", "Gateway checks took at least 500 ms on average.", false, -1);
            }
            case "dns" -> {
                dns = result;
                if (ok) {
                    dnsAnswers += count;
                    lastDns = Math.max(lastDns, utc - e.optLong("age_ms"));
                } else if (!result.equals("no_answer") && !result.equals("truncated")) {
                    dnsErrors += count;
                    flag(e, "dns_" + result, "DNS observation — " + result + ". A single name can fail independently of the network.", false, -1);
                    if (reachable(now) && !result.equals("nxdomain"))
                        flag(e, "dns_gateway", "The gateway answered but a DNS request failed. Resolver trouble is possible.", true, -1);
                }
            }
            case "traffic" -> {
                long window = e.optLong("window_ms");
                duration = e.optLong("duration_ms");
                upload = e.optLong("tx");
                download = e.optLong("rx");
                if (active && lastTraffic > 0 && now - lastTraffic > 15_000)
                    flag(e, "sampling_gap", "Traffic samples paused. Android suspension or a busy recorder may explain the gap.", true, now - lastTraffic);
                lastTraffic = now;
                long resetCount = e.optLong("resets");
                resets += resetCount;
                if (resetCount > 0)
                    flag(e, "tcp_reset", "Observed " + resetCount + " TCP reset(s) in this interval. A reset can originate locally or upstream.", false, -1);
                if (e.optLong("incoming_data",e.optLong("received")) > 0) {
                    lastReply = utc;
                    if (stalledSince != 0) flag(e, "traffic_resumed", "Incoming tunnel data resumed after a possible stall.",
                            false, Math.max(0, now - stalledSince));
                    stalledSince = 0;
                    waiting = 0;
                } else if (e.optLong("outgoing_data",e.optLong("sent")) > 0) waiting = e.optLong("unanswered_ms", waiting + window);
                else waiting = 0;
                if (e.optLong("received") + e.optLong("sent") == 0) {
                    idle = e.optLong("idle_ms", idle + window);
                    if (active && idle >= 30_000 && idle - window < 30_000)
                        flag(e, "idle", "No tunnel bytes for 30 seconds. An idle device can be healthy.", false, idle);
                } else idle = 0;
                if (active && waiting >= 12_000) {
                    sawStall = true;
                    if (stalledSince == 0) stalledSince = Math.max(1, now - waiting);
                    flag(e, "stall", reachable(now) ? "Gateway checks passed but outgoing traffic had no returning data. Downstream trouble is possible."
                            : "Outgoing traffic had no returning data. Internet access may be interrupted.", true, waiting);
                }
            }
            case "tunnel" -> {
                validation = !e.optBoolean("active") ? "no_default_vpn" :
                        !e.has("validated") ? "unknown" : e.optBoolean("validated") ? "validated" : "unvalidated";
                if (active && validation.equals("unvalidated"))
                    flag(e, "unvalidated", "Android did not validate the default VPN. Internet access may be limited.", true, -1);
            }
            case "network" -> {
                if (active && "changed".equals(e.optString("handover")))
                    flag(e, "network_change", "The underlying network changed while the VPN was active.", false, -1);
                link = e.optString("transport");
                if ("offline".equals(link)) flag(e, "outage", "Android reported no available underlying internet network.", false, -1);
            }
            case "system" -> {
                if (e.optBoolean("restricted") || e.optBoolean("doze") || "on".equals(e.optString("data_saver")))
                    flag(e, "background", "Android background restrictions, Doze or Data Saver were present. They may affect delivery.", true, -1);
            }
            case "link" -> {
                if ("blocked".equals(e.optString("state"))) flag(e, "blocked", "Android reported blocked network access for this app.", false, -1);
            }
            case "exit" -> {
                String process = e.optString("process");
                if (active && e.optLong("occurred_ms") >= serviceUtc &&
                        (profile == 2 && "methods".equals(process) || profile == 1 && "vpn".equals(process))) {
                    service = "process_exited";
                    validation = "unknown";
                    active = false;
                }
                if (!"app".equals(process)) flag(e, "process_exit", "Android recorded a " + process +
                        " process exit at " + time(e.optLong("occurred_ms")) + " (reason " + e.optInt("exit_code") + ").", false, -1);
            }
        }
    }

    JSONObject summarize(List<JSONObject> events, long now, long mono, boolean truncated) throws Exception {
        for (JSONObject e : events) observe(e);
        boolean stale = (active || service.equals("starting") || service.equals("requested")) &&
                (mono - Math.max(lastTraffic, lastService) > 45_000 || mono < lastMono);
        String internet = "unverified";
        if (active && !stale && link.equals("offline")) internet = "no_underlying_link";
        else if (active && !stale && stalledSince != 0) internet = "possible_stall";
        else if (active && !stale && "offline".equals(method("tcp")) && "offline".equals(method("udp")))
            internet = "no_healthy_route";
        else if (active && !stale && validation.equals("validated")) internet = "android_validated_only";
        JSONArray list = new JSONArray();
        for (JSONObject f : findings) list.put(f);
        return new JSONObject().put("schema", LiveSchema.VERSION).put("generated_utc_ms", now)
                .put("retained_from_ms", events.isEmpty() ? now : events.get(0).optLong("utc_ms"))
                .put("profile", profile).put("service_last", service).put("service_stale", stale)
                .put("link_last", link).put("vpn_validation", validation).put("internet", internet)
                .put("gateway", active && !stale && reachable(mono) ? "recent_active_reply" : "no_recent_active_reply")
                .put("tcp", method("tcp")).put("udp", method("udp")).put("last_active_checks", new JSONObject(outcomes))
                .put("dns_last", dns).put("dns_answers", dnsAnswers).put("dns_errors", dnsErrors)
                .put("last_gateway_ms", lastGateway).put("last_dns_answer_ms", lastDns).put("last_incoming_ms", lastReply)
                .put("duration_ms", duration).put("tx", upload).put("rx", download).put("idle_ms", idle)
                .put("checks", checked).put("failed_checks", failed).put("retry_checks", retries).put("tcp_resets", resets)
                .put("recoveries", recoveries).put("possible_stall_observed", sawStall)
                .put("truncated", truncated).put("dropped", dropped).put("findings", list);
    }
}
