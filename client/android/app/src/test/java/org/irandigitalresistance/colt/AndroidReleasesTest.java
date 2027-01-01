package org.irandigitalresistance.colt;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;
import org.junit.Test;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InterruptedIOException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;

import static org.junit.Assert.*;
import static org.irandigitalresistance.colt.AndroidReleases.*;

public class AndroidReleasesTest {
    private static final String ABC = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad";
    private static final Release FIXTURE = new Release(Version.parse("v0.0.25"), 3, ABC);

    private JSONObject row(String version) throws JSONException {
        String tag = "v" + version;
        String apk = "COLT-" + version + "-Android.apk";
        var asset = new JSONObject().put("name", apk).put("state", "uploaded")
                .put("browser_download_url", WEB + "/download/" + tag + "/" + apk)
                .put("size", 3).put("digest", "sha256:" + ABC);
        return new JSONObject().put("draft", false).put("prerelease", false).put("tag_name", tag)
                .put("assets", new JSONArray().put(new JSONObject().put("name", "macOS.zip")).put(asset));
    }

    @Test public void stableMatchWithExactGitHubPaths() throws Exception {
        Release release = latest(row("0.0.25").toString());
        assertEquals(FIXTURE, release);
        assertEquals(WEB + "/tag/v0.0.25", release.notes());
        assertEquals(WEB + "/download/v0.0.25/COLT-0.0.25-Android.apk", release.download());
    }

    @Test public void stableVersionsOnlyInNumericOrder() throws Exception {
        var list = new JSONArray().put(row("0.0.9")).put(row("0.0.10")).put(row("1.0.0"))
                .put(row("0.0.10")).put(row("0.8.0").put("draft", true))
                .put(row("0.9.0").put("prerelease", true)).put(row("0.9.0-rc.2"))
                .put(row("2.0.0").put("assets", new JSONArray())).put(row("0.1.0"));
        Page page = page(list.toString());
        assertFalse(page.more());
        assertEquals(List.of("1.0.0", "0.1.0", "0.0.10", "0.0.9"),
                page.releases().stream().map(r -> r.version().toString()).toList());
        assertThrows(IllegalArgumentException.class, () -> Version.parse("v01.0.0"));
        assertThrows(IllegalArgumentException.class, () -> Version.parse("v0.0.5/../../file"));
    }

    @Test public void fullPageOfIneligibleEntriesStillHasNextPage() throws Exception {
        JSONArray array = new JSONArray();
        for (int i = 0; i < PAGE_SIZE; i++) array.put(row("0.0." + i).put("draft", true));
        Page page = page(array.toString());
        assertTrue(page.more());
        assertTrue(page.releases().isEmpty());
        assertThrows(JSONException.class, () -> page(array.put(row("0.0.99")).toString()));
    }

    @Test public void malformedOrAmbiguousAssetsAreNeverSelected() throws Exception {
        for (Object[] field : new Object[][]{
                {"size", 0}, {"size", -1}, {"size", MAX_APK + 1}, {"size", "3"},
                {"digest", JSONObject.NULL}, {"digest", "sha1:" + ABC}, {"digest", "sha256:zzz"},
                {"state", "new"}, {"name", "COLT-0.0.24-Android.apk"},
                {"browser_download_url", FIXTURE.download() + "?redirect"},
                {"browser_download_url", "https://example.com/" + FIXTURE.filename()}}) {
            var row = row("0.0.25");
            row.getJSONArray("assets").getJSONObject(1).put((String) field[0], field[1]);
            assertNull(latest(row.toString()));
        }
        var duplicate = row("0.0.25");
        var assets = duplicate.getJSONArray("assets");
        assets.put(assets.getJSONObject(1));
        assertNull(latest(duplicate.toString()));
        assertThrows(JSONException.class, () -> latest("<html>wrong response</html>"));
    }

    @Test public void assetRedirectsMustStayOnGitHubHttps() throws Exception {
        String host = "release-assets.githubusercontent.com";
        assertEquals(host, redirect("https://" + host + "/asset?token=a%2Bb").getHost());
        for (String location : new String[]{null, "http://" + host, "/file", "not a url",
                "https://user@" + host, "https://" + host + ":444/file", "https://" + host + ".example.org/file",
                "https://" + host + "@example.org/", "https://example.org/", "https://" + host + "/#bad"}) {
            assertThrows(IOException.class, () -> redirect(location));
        }
    }

    private ByteArrayInputStream input(String data) {
        return new ByteArrayInputStream(data.getBytes(StandardCharsets.UTF_8));
    }

    @Test public void copyVerifiesExactBytesAndReportsProgress() throws Exception {
        var bytes = new ByteArrayOutputStream();
        var progress = new ArrayList<Integer>();
        new GitHubUpdates().verifyBytes(input("abc"), bytes, FIXTURE, progress::add);
        assertEquals("abc", bytes.toString("UTF-8"));
        assertEquals(List.of(100), progress);
        new GitHubUpdates().verifyBytes(input("abc"), null, FIXTURE, ignored -> {});
        assertThrows(GitHubUpdates.Rejected.class,
                () -> new GitHubUpdates().verifyBytes(input("xyz"), null, FIXTURE, ignored -> {}));
    }

    @Test public void rejectShortLongAndCorruptDownloads() {
        for (String data : new String[]{"", "ab", "abcd", "xyz"}) {
            var bytes = new ByteArrayOutputStream();
            assertThrows(GitHubUpdates.Rejected.class,
                    () -> new GitHubUpdates().verifyBytes(input(data), bytes, FIXTURE, ignored -> {}));
            assertTrue(bytes.size() <= FIXTURE.size());
        }
    }

    @Test public void cancelStopsWorkEvenAfterLastProgressEvent() {
        var request = new GitHubUpdates();
        assertThrows(InterruptedIOException.class,
                () -> request.verifyBytes(input("abc"), new ByteArrayOutputStream(), FIXTURE, p -> request.cancel()));
        var empty = new ByteArrayOutputStream();
        assertThrows(InterruptedIOException.class, () -> request.verifyBytes(input("abc"), empty, FIXTURE, ignored -> {}));
        assertEquals(0, empty.size());
    }
}
