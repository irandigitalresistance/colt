package org.irandigitalresistance.colt;

import org.json.JSONException;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.InterruptedIOException;
import java.io.OutputStream;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.function.IntConsumer;
import javax.net.ssl.HttpsURLConnection;

/** One cancellable user request. No profile, token or device identifier is needed. */
final class GitHubUpdates {
    private static final int MAX_JSON = 4 * 1024 * 1024;
    private static final int CHUNK = 64 * 1024;
    private volatile HttpsURLConnection active;
    private volatile boolean cancelled;

    static final class Rejected extends IOException {
        Rejected(String reason) { super(reason); }
    }

    void cancel() {
        cancelled = true;
        var connection = active;
        if (connection != null) new Thread(connection::disconnect, "release-cancel").start();
    }

    void checkActive() throws InterruptedIOException {
        if (cancelled || Thread.currentThread().isInterrupted()) throw new InterruptedIOException();
    }

    AndroidReleases.Release latest() throws IOException, JSONException {
        return AndroidReleases.latest(json(AndroidReleases.API + "/latest"));
    }

    AndroidReleases.Page page(int page) throws IOException, JSONException {
        return AndroidReleases.page(json(AndroidReleases.API + "?per_page="
                + AndroidReleases.PAGE_SIZE + "&page=" + page));
    }

    private String json(String address) throws IOException {
        try (InputStream input = open(URI.create(address), false)) {
            var bytes = new ByteArrayOutputStream();
            byte[] buf = new byte[8192];
            int len;
            while ((len = input.read(buf)) != -1) {
                checkActive();
                if (bytes.size() + len > MAX_JSON) throw new Rejected("GitHub returned too much release data.");
                bytes.write(buf, 0, len);
            }
            return bytes.toString(StandardCharsets.UTF_8.name());
        } finally {
            close();
        }
    }

    private InputStream open(URI uri, boolean asset) throws IOException {
        for (int redirects = 0; redirects <= 3; redirects++) {
            HttpsURLConnection connection = (HttpsURLConnection) uri.toURL().openConnection();
            active = connection;
            checkActive();
            connection.setInstanceFollowRedirects(false);
            connection.setUseCaches(false);
            connection.setConnectTimeout(12_000);
            connection.setReadTimeout(20_000);
            connection.setRequestProperty("User-Agent", "COLT-Android");
            connection.setRequestProperty("Accept-Encoding", "identity");
            connection.setRequestProperty("Accept", asset ? "application/octet-stream" : "application/vnd.github+json");
            int status = connection.getResponseCode();
            if (status == 200) return connection.getInputStream();
            if (asset && (status == 301 || status == 302 || status == 303 || status == 307 || status == 308)) {
                try {
                    uri = AndroidReleases.redirect(connection.getHeaderField("Location"));
                } catch (IOException rejected) {
                    throw new Rejected("Download stopped. The redirect was outside GitHub’s release service.");
                }
                close();
                continue;
            }
            if (status == 403 || status == 429) throw new Rejected("GitHub limited this request. Try again later.");
            throw new Rejected("GitHub could not serve this release (HTTP " + status + ").");
        }
        throw new Rejected("GitHub redirected the download too many times.");
    }

    private void close() {
        var connection = active;
        if (connection != null) connection.disconnect();
        active = null;
    }

    void download(AndroidReleases.Release release, File temporary, IntConsumer percent) throws IOException {
        try (InputStream input = open(URI.create(release.download()), true);
             OutputStream output = new FileOutputStream(temporary)) {
            verifyBytes(input, output, release, percent);
        } finally {
            close();
        }
    }

    void verifyBytes(InputStream input, OutputStream output, AndroidReleases.Release release,
                     IntConsumer percent) throws IOException {
        MessageDigest sha;
        try {
            sha = MessageDigest.getInstance("SHA-256");
        } catch (NoSuchAlgorithmException impossible) {
            throw new AssertionError(impossible);
        }
        long count = 0;
        int last = -1;
        byte[] buffer = new byte[CHUNK];
        checkActive();
        for (int n; (n = input.read(buffer)) != -1; ) {
            checkActive();
            count += n;
            if (count > release.size()) throw new Rejected("The APK is larger than advertised. Download stopped.");
            sha.update(buffer, 0, n);
            if (output != null) output.write(buffer, 0, n);
            int progress = (int) (count * 100 / release.size());
            if (progress != last) percent.accept(progress);
            last = progress;
        }
        checkActive();
        if (count != release.size()) throw new Rejected("The download ended early. Try downloading again.");
        StringBuilder hex = new StringBuilder(64);
        for (byte b : sha.digest()) {
            hex.append(Character.forDigit((b & 0xff) >>> 4, 16));
            hex.append(Character.forDigit(b & 0xf, 16));
        }
        if (!release.digest().equals(hex.toString())) throw new Rejected("The APK failed its SHA-256 check.");
    }
}
