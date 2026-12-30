package org.irandigitalresistance.colt;

import java.util.ArrayList;
import java.util.List;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/** Only numeric reply statistics survive parsing. No router names, IPs or raw ping output. */
final class GatewaySample {
    private static final Pattern REPLY = Pattern.compile(
            "\\bicmp_seq[= ]([0-9]+)\\s+ttl[= ]([0-9]{1,3})\\s+time[=<]([0-9]+(?:\\.[0-9]+)?)\\s*ms",
            Pattern.CASE_INSENSITIVE);
    private static final Pattern SENT = Pattern.compile("\\b3 packets transmitted\\b");
    record Reply(int ttl, int millis) {}
    final String status;
    final List<Reply> replies;

    GatewaySample(String status, List<Reply> replies) {
        this.status = status;
        this.replies = replies;
    }

    static GatewaySample parse(String output) {
        if (!SENT.matcher(output).find()) return new GatewaySample("unavailable", List.of());
        Matcher matcher = REPLY.matcher(output);
        List<Reply> replies = new ArrayList<>();
        boolean[] seen = new boolean[4];
        while (matcher.find()) {
            int seq = Integer.parseInt(matcher.group(1));
            int ttl = Integer.parseInt(matcher.group(2));
            double time = Double.parseDouble(matcher.group(3));
            if (seq < 1 || seq > 3 || seen[seq] || ttl < 1 || ttl > 255 || time > 6000) continue;
            seen[seq] = true;
            replies.add(new Reply(ttl, (int) Math.round(time)));
        }
        if (replies.isEmpty() && !output.matches("(?s).*\\b0 (?:packets )?received\\b.*"))
            return new GatewaySample("unavailable", List.of());
        return new GatewaySample(replies.isEmpty() ? "no-reply" : "measured", replies);
    }

    // Echo replies do not tell us the sender's initial TTL. Be explicit about this assumption.
    int assumedTTL() {
        if (replies.isEmpty()) return 0;
        int ttl = replies.get(0).ttl;
        for (Reply reply : replies) if (reply.ttl != ttl) return 0;
        int initial = ttl <= 64 ? 64 : ttl <= 128 ? 128 : 255;
        return initial - ttl <= 48 ? initial : 0;
    }

    String description() {
        if (status.equals("unavailable")) return "Gateway check unavailable on this device.";
        if (status.equals("no-reply")) return "No replies to 3 pings. Hop count unknown. Gateways can ignore ping.";
        int sum = 0, low = Integer.MAX_VALUE, high = 0;
        for (Reply reply : replies) {
            sum += reply.millis;
            low = Math.min(low, reply.millis);
            high = Math.max(high, reply.millis);
        }
        int initial = assumedTTL();
        String hops = initial == 0 ? "Return hop count unknown." :
                "Estimated return hops " + (initial - replies.get(0).ttl) + " (assuming initial TTL " + initial + ").";
        return replies.size() + "/3 replies · average " + Math.round((float) sum / replies.size())
                + " ms · range " + low + "–" + high + " ms\n" + hops;
    }
}
