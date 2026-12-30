package org.irandigitalresistance.colt;

import org.json.JSONObject;

import java.io.File;
import java.io.IOException;
import java.io.RandomAccessFile;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.Comparator;
import java.util.List;
import java.util.Locale;

/** One writer at a time across Android processes. Hold the lock only for file
 * operations. Corrupt or incomplete lines never go into the snapshot. */
final class LiveJournal {
    static final long DEFAULT = 50_000_000L;
    static final long WINDOW = 30 * 60_000L;
    static final int EXPORT_BYTES = 2_000_000;
    private static final int SEGMENT = 64 * 1024;
    private static final Object LOCK = new Object();
    final File root;
    final LiveSchema schema;

    LiveJournal(File root, LiveSchema schema) {
        this.root = root;
        this.schema = schema;
    }

    interface Operation<T> { T run() throws IOException; }

    private <T> T locked(Operation<T> op) throws IOException {
        synchronized (LOCK) {
            if (!root.isDirectory() && !root.mkdirs() && !root.isDirectory()) throw new IOException();
            try (var file = new RandomAccessFile(new File(root, "lock"), "rw");
                 var lock = file.getChannel().lock()) {
                return op.run();
            }
        }
    }

    private File[] segments() throws IOException {
        File[] files = root.listFiles((dir, name) -> name.endsWith(".jsonl"));
        if (files == null) throw new IOException();
        Arrays.sort(files, Comparator.comparing(File::getName));
        return files;
    }

    // The remaining quarter bounds the private file shared via FileProvider.
    private File prune(File[] files, long now, long limit, int incoming) throws IOException {
        long left = limit - limit / 4 - incoming;
        File latest = null;
        for (int i = files.length - 1; i >= 0; i--) {
            File f = files[i];
            long age = now - f.lastModified();
            if (age > WINDOW || age < -1000 || (left -= f.length()) < 0) {
                Files.deleteIfExists(f.toPath());
            } else if (latest == null) latest = f;
        }
        return latest;
    }

    void append(JSONObject row, long now, long mono, long limit) throws Exception {
        row.put("v", 1).put("utc_ms", now).put("mono_ms", mono);
        if (!schema.accepts(row)) return;
        byte[] line = (row.toString() + "\n").getBytes(StandardCharsets.UTF_8);
        if (line.length > 2048 || line.length > limit - limit / 4) return;
        locked(() -> {
            File last = prune(segments(), now, limit, line.length);
            long bucket = now / 60_000;
            String prefix = String.format(Locale.ROOT, "%013d-", bucket);
            File tail = last;
            if (tail == null || !tail.getName().startsWith(prefix) || tail.length() + line.length > SEGMENT) {
                tail = new File(root, prefix + String.format(Locale.ROOT, "%016d", mono) + ".jsonl");
            }
            // A torn final record cannot consume the next valid line.
            try (var file = new RandomAccessFile(tail, "rw")) {
                long n = file.length();
                while (n > 0) {
                    file.seek(n - 1);
                    if (file.read() == '\n') break;
                    n--;
                }
                file.seek(n);
                file.write(line);
                file.setLength(n + line.length);
            }
            return null;
        });
    }

    record Snapshot(List<JSONObject> rows, boolean truncated) {}

    void trim(long now, long limit) throws IOException {
        locked(() -> { prune(segments(), now, limit, 0); return null; });
    }

    Snapshot snapshot(long now, long mono, long limit) throws IOException {
        List<byte[]> chunks = locked(() -> {
            File[] files = segments();
            prune(files, now, limit, 0);
            List<byte[]> result = new ArrayList<>();
            int remaining = EXPORT_BYTES;
            for (int i = files.length - 1; i >= 0; i--) {
                File f = files[i];
                if (!f.isFile() || f.length() > SEGMENT) continue;
                if (f.length() > remaining) { result.add(null); break; }
                byte[] chunk = Files.readAllBytes(f.toPath());
                result.add(chunk);
                remaining -= chunk.length;
            }
            return result;
        });
        boolean truncated = false;
        List<JSONObject> rows = new ArrayList<>();
        outer: for (byte[] chunk : chunks) {
            if (chunk == null) { truncated = true; break; }
            String[] lines = new String(chunk, StandardCharsets.UTF_8).split("\n", -1);
            for (int i = lines.length - 2; i >= 0; i--) {
                if (rows.size() >= 8000) { truncated = true; break outer; }
                try {
                    JSONObject e = new JSONObject(lines[i]);
                    long age = now - e.getLong("utc_ms");
                    long elapsed = mono - e.getLong("mono_ms");
                    if (age >= -1000 && age <= WINDOW && (elapsed < 0 || elapsed <= WINDOW)
                            && schema.accepts(e)) rows.add(e);
                } catch (Exception ignored) { truncated = true; }
            }
        }
        Collections.reverse(rows);
        rows.sort(Comparator.comparingLong(e -> e.optLong("utc_ms")));
        return new Snapshot(rows, truncated);
    }
}
