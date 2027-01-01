package org.irandigitalresistance.colt;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.IOException;
import java.net.URI;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.HashSet;
import java.util.List;
import java.util.Set;
import java.util.regex.Pattern;

/** Only public, stable, exactly named Android assets from the COLT repository. */
final class AndroidReleases {
    static final String WEB = "https://github.com/irandigitalresistance/colt/releases";
    static final String API = "https://api.github.com/repos/irandigitalresistance/colt/releases";
    static final int PAGE_SIZE = 30;
    static final long MAX_APK = 256L * 1024 * 1024;
    private static final String PART = "(0|[1-9][0-9]{0,8})";
    private static final Pattern TAG = Pattern.compile("v" + PART + "\\." + PART + "\\." + PART);
    private static final Pattern DIGEST = Pattern.compile("sha256:[0-9a-f]{64}");
    private static final Set<String> CDN = Set.of("release-assets.githubusercontent.com",
            "objects.githubusercontent.com", "github-releases.githubusercontent.com");

    record Version(int major, int minor, int patch) implements Comparable<Version> {
        static Version parse(String tag) {
            var match = TAG.matcher(tag);
            if (!match.matches()) throw new IllegalArgumentException("Invalid release tag");
            return new Version(Integer.parseInt(match.group(1)), Integer.parseInt(match.group(2)),
                    Integer.parseInt(match.group(3)));
        }

        @Override public int compareTo(Version other) {
            int order = Integer.compare(major, other.major);
            if (order == 0) order = Integer.compare(minor, other.minor);
            return order == 0 ? Integer.compare(patch, other.patch) : order;
        }

        @Override public String toString() { return major + "." + minor + "." + patch; }
    }

    record Release(Version version, long size, String digest) {
        String filename() { return "COLT-" + version + "-Android.apk"; }
        String notes() { return WEB + "/tag/v" + version; }
        String download() { return WEB + "/download/v" + version + "/" + filename(); }
    }

    record Page(List<Release> releases, boolean more) {}

    static Release latest(String json) throws JSONException {
        return parse(new JSONObject(json));
    }

    static Page page(String json) throws JSONException {
        JSONArray array = new JSONArray(json);
        if (array.length() > PAGE_SIZE) throw new JSONException("Unexpected release count");
        List<Release> list = new ArrayList<>();
        Set<Version> seen = new HashSet<>();
        for (int i = 0; i < array.length(); i++) {
            var release = parse(array.optJSONObject(i));
            if (release != null && seen.add(release.version())) list.add(release);
        }
        list.sort(Comparator.comparing(Release::version).reversed());
        return new Page(List.copyOf(list), array.length() == PAGE_SIZE);
    }

    private static Release parse(JSONObject row) {
        if (row == null || !Boolean.FALSE.equals(row.opt("draft")) || !Boolean.FALSE.equals(row.opt("prerelease"))) return null;
        String tag = row.optString("tag_name");
        if (!TAG.matcher(tag).matches()) return null;
        Version version = Version.parse(tag);
        var assets = row.optJSONArray("assets");
        if (assets == null) return null;
        Release selected = null;
        for (int i = 0; i < assets.length(); i++) {
            JSONObject asset = assets.optJSONObject(i);
            if (asset == null || !("COLT-" + version + "-Android.apk").equals(asset.opt("name"))) continue;
            if (selected != null || !"uploaded".equals(asset.opt("state"))) return null;
            Object number = asset.opt("size");
            if (!(number instanceof Long || number instanceof Integer)) return null;
            long size = ((Number) number).longValue();
            String digest = asset.optString("digest");
            if (size <= 0 || size > MAX_APK || !DIGEST.matcher(digest).matches()) return null;
            selected = new Release(version, size, digest.substring(7));
            if (!selected.download().equals(asset.opt("browser_download_url"))) return null;
        }
        return selected;
    }

    static URI redirect(String location) throws IOException {
        try {
            URI uri = URI.create(location == null ? "" : location);
            if ("https".equals(uri.getScheme()) && uri.getHost() != null && CDN.contains(uri.getHost())
                    && uri.getRawUserInfo() == null && uri.getPort() == -1 && uri.getRawFragment() == null) return uri;
        } catch (IllegalArgumentException ignored) { }
        throw new IOException("Unexpected asset redirect");
    }

    private AndroidReleases() {}
}
