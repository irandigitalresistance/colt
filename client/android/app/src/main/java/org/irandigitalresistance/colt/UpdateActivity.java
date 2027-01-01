package org.irandigitalresistance.colt;

import android.app.Activity;
import android.content.Intent;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.provider.DocumentsContract;
import android.provider.Settings;
import android.text.format.Formatter;
import android.view.Gravity;
import android.view.WindowInsets;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import androidx.core.content.FileProvider;

import org.irandigitalresistance.colt.AndroidReleases.Release;
import org.irandigitalresistance.colt.AndroidReleases.Version;
import org.json.JSONException;

import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.net.SocketException;
import java.net.SocketTimeoutException;
import java.net.UnknownHostException;
import java.nio.file.Files;
import java.nio.file.StandardCopyOption;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.List;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.ThreadPoolExecutor;
import java.util.concurrent.TimeUnit;
import javax.net.ssl.SSLException;

public final class UpdateActivity extends Activity {
    public static final class ApkProvider extends FileProvider {}
    private static final String APK = "application/vnd.android.package-archive";
    private static final int SAVE = 41, ALLOW = 42;
    private static final int NAVY = 0xff112338, TEAL = 0xff136968, MUTED = 0xff455d70;
    // Two activity instances (e.g. Close followed by a quick reopen) share the same staging file.
    private static final ExecutorService WORKER = new ThreadPoolExecutor(0, 1, 30,
            TimeUnit.SECONDS, new LinkedBlockingQueue<>());
    private final Version installed = Version.parse("v" + BuildConfig.VERSION_NAME);
    private final List<Release> choices = new ArrayList<>();
    private GitHubUpdates job;
    private ProgressBar progress;
    private TextView status;
    private LinearLayout body;
    private ScrollView scroll;
    private Release latest, selected;
    private boolean upgrade;
    private int nextPage = 1;

    @Override public void onCreate(Bundle state) {
        super.onCreate(state);
        LinearLayout outer = new LinearLayout(this);
        outer.setOrientation(LinearLayout.VERTICAL);
        outer.setBackgroundColor(NAVY);
        setContentView(outer);
        if (Build.VERSION.SDK_INT >= 30) {
            outer.setOnApplyWindowInsetsListener((view, insets) -> {
                var bars = insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
                view.setPadding(bars.left, bars.top, bars.right, bars.bottom);
                return insets;
            });
            outer.requestApplyInsets();
        }
        LinearLayout header = new LinearLayout(this);
        header.setGravity(Gravity.CENTER_VERTICAL);
        header.setPadding(dp(20), dp(12), dp(14), dp(12));
        outer.addView(header);
        var title = text(header, "COLT updates", 24, Color.WHITE, true);
        title.setLayoutParams(new LinearLayout.LayoutParams(0, -2, 1));
        action(header, "Close", false, this::finish);
        scroll = new ScrollView(this);
        scroll.setBackgroundColor(0xfff1f4f7);
        outer.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        body = new LinearLayout(this);
        body.setPadding(dp(16), dp(8), dp(16), dp(20));
        body.setOrientation(LinearLayout.VERTICAL);
        scroll.addView(body);

        if (state != null && state.containsKey("version")) {
            Release prior = new Release(Version.parse(state.getString("version")), state.getLong("size"),
                    state.getString("digest"));
            restore(prior);
        } else {
            checkLatest();
        }
    }

    private void checkLatest() {
        run("Checking GitHub…", request -> {
            Release current = request.latest();
            return () -> {
                latest = current;
                if (current == null) loadPage();
                else showChoices();
            };
        }, this::checkLatest);
    }

    private void loadPage() {
        int page = nextPage;
        run("Loading Android releases…", request -> {
            var result = request.page(page);
            return () -> {
                for (Release item : result.releases()) {
                    if (latest != null && latest.version().equals(item.version())) continue;
                    if (choices.stream().noneMatch(r -> r.version().equals(item.version()))) choices.add(item);
                }
                choices.sort(Comparator.comparing(Release::version).reversed());
                if (latest == null && !choices.isEmpty()) latest = choices.remove(0);
                nextPage = result.more() ? page + 1 : 0;
                showChoices();
            };
        }, this::loadPage);
    }

    private void showChoices() {
        selected = null;
        reset();
        if (latest != null) {
            int order = latest.version().compareTo(installed);
            var card = card();
            text(card, order > 0 ? "Update available" : order == 0 ? "You’re up to date" :
                    "You have a newer build", 21, NAVY, true);
            text(card, "Latest on GitHub  ·  " + latest.version() + "  ·  " + size(latest), 15, MUTED, false);
            if (order < 0) text(card, "Earlier versions can be saved as files.", 15, MUTED, false);
            releaseActions(card, latest, order > 0);
        } else if (choices.isEmpty()) {
            text(card(), "No compatible Android releases found on this page.", 16, NAVY, true);
        }
        if (!choices.isEmpty()) {
            text(body, "Other versions", 18, NAVY, true);
            for (var item : choices) {
                var row = card();
                text(row, "COLT " + item.version() + "  ·  " + size(item), 17, NAVY, true);
                releaseActions(row, item, false);
            }
        }
        if (nextPage != 0) action(body, nextPage == 1 ? "All versions" : "Load more versions", false, this::loadPage);
        text(body, "Only stable Android releases are shown. Downloads come from GitHub. "
                + "Your profile and diagnostic reports stay on this device.", 14, MUTED, false);
    }

    private void releaseActions(LinearLayout parent, Release item, boolean primary) {
        action(parent, "Download " + item.version(), primary, () -> download(item));
        Button notes = action(parent, "Release notes on GitHub ↗", false,
                () -> open(new Intent(Intent.ACTION_VIEW, Uri.parse(item.notes()))));
        notes.setBackgroundColor(Color.TRANSPARENT);
        notes.setTextColor(TEAL);
    }

    private interface Task { Runnable execute(GitHubUpdates request) throws Exception; }

    /** A screen owns one operation. A cancelled operation must never update its successor's views. */
    private void run(String message, Task task, Runnable retry) {
        stopJob();
        var request = new GitHubUpdates();
        job = request;
        reset();
        var panel = card();
        status = text(panel, message, 18, NAVY, true);
        progress = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal);
        progress.setIndeterminate(true);
        panel.addView(progress);
        action(panel, "Cancel", false, () -> {
            stopJob();
            if (selected != null) ready();
            else if (latest != null || !choices.isEmpty()) showChoices();
            else finish();
        });
        WORKER.execute(() -> {
            try {
                request.checkActive();
                Runnable success = task.execute(request);
                post(request, success);
            } catch (Exception e) {
                String reason = failureMessage(e);
                post(request, () -> {
                    reset();
                    var failure = card();
                    text(failure, "Couldn’t finish", 20, NAVY, true);
                    text(failure, reason, 16, MUTED, false);
                    action(failure, "Retry", true, retry);
                    if (selected != null) action(failure, "Back to download", false, this::ready);
                    else if (latest != null || !choices.isEmpty()) action(failure, "Back to versions", false, this::showChoices);
                    else action(failure, "View releases on GitHub ↗", false,
                                () -> open(new Intent(Intent.ACTION_VIEW, Uri.parse(AndroidReleases.WEB))));
                });
            }
        });
    }

    private static String failureMessage(Exception e) {
        if (e instanceof GitHubUpdates.Rejected) return e.getMessage();
        if (e instanceof SSLException) return "Couldn’t verify a secure connection to GitHub. Check the device clock and network.";
        if (e instanceof UnknownHostException || e instanceof SocketException || e instanceof SocketTimeoutException)
            return "Couldn’t reach GitHub. Check your internet connection and try again.";
        if (e instanceof JSONException) return "GitHub returned an unreadable release list. Please try again later.";
        return "Check your internet connection and available storage, then try again.";
    }

    private void post(GitHubUpdates request, Runnable update) {
        runOnUiThread(() -> {
            if (job != request || isFinishing() || isDestroyed()) return;
            job = null;
            update.run();
        });
    }

    private void stopJob() {
        if (job != null) job.cancel();
        job = null;
    }

    @Override protected void onDestroy() {
        stopJob();
        super.onDestroy();
    }

    private File cached(Release item) {
        return new File(new File(getCacheDir(), "updates"), item.filename());
    }

    private void download(Release item) {
        run("Downloading " + item.version() + "  ·  " + size(item), request -> {
            File destination = cached(item);
            File directory = destination.getParentFile();
            Files.createDirectories(directory.toPath());
            // Only completed APKs are in the provider's directory. Keep at most one.
            File[] old = directory.listFiles();
            if (old != null) for (File file : old) Files.deleteIfExists(file.toPath());
            File stage = new File(getCacheDir(), "colt-download.apk");
            try {
                request.download(item, stage, value -> runOnUiThread(() -> {
                    if (job != request) return;
                    progress.setIndeterminate(false);
                    progress.setProgress(value);
                    status.setText(value == 100 ? "Verifying APK…" : "Downloading " + item.version()
                            + "  ·  " + value + "% of " + size(item));
                }));
                boolean allowed = ApkVerifier.check(this, stage, item);
                request.checkActive();
                Files.move(stage.toPath(), destination.toPath(), StandardCopyOption.ATOMIC_MOVE);
                return () -> verified(item, allowed);
            } finally {
                Files.deleteIfExists(stage.toPath());
            }
        }, () -> download(item));
    }

    private void restore(Release item) {
        run("Checking saved download…", request -> {
            try (var input = new FileInputStream(cached(item))) {
                request.verifyBytes(input, null, item, ignored -> {});
            }
            boolean allowed = ApkVerifier.check(this, cached(item), item);
            return () -> verified(item, allowed);
        }, () -> download(item));
    }

    private void verified(Release item, boolean allowed) {
        selected = item;
        upgrade = allowed;
        ready();
    }

    private void ready() {
        reset();
        var panel = card();
        text(panel, "Verified download", 20, TEAL, true);
        text(panel, selected.filename() + "  ·  " + size(selected), 16, NAVY, true);
        text(panel, "The checksum matches GitHub and the signing certificate matches this app.", 15, MUTED, false);
        if (upgrade) {
            text(panel, "If Android asks, allow installs from COLT and return here to confirm. Updating may disconnect an active VPN.", 15, MUTED, false);
            action(panel, "Install update", true, this::install);
        } else {
            text(panel, "You can save this APK. Only newer versions can be installed here.", 15, MUTED, false);
        }
        action(panel, "Save APK", !upgrade, this::chooseFile);
        action(body, "Back to versions", false, () -> {
            selected = null;
            if (latest == null && choices.isEmpty()) checkLatest();
            else showChoices();
        });
    }

    @Override protected void onSaveInstanceState(Bundle state) {
        super.onSaveInstanceState(state);
        if (selected == null) return;
        state.putString("version", "v" + selected.version());
        state.putLong("size", selected.size());
        state.putString("digest", selected.digest());
    }

    private void chooseFile() {
        try {
            startActivityForResult(new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                    .setType(APK).putExtra(Intent.EXTRA_TITLE, selected.filename()), SAVE);
        } catch (RuntimeException unavailable) {
            toast("No file picker is available.");
        }
    }

    private void save(Uri destination) {
        Release item = selected;
        run("Saving " + item.filename(), request -> {
            var resolver = getContentResolver();
            try (var input = new FileInputStream(cached(item));
                 var output = resolver.openOutputStream(destination, "wt")) {
                if (output == null) throw new IOException("Unable to create file");
                request.verifyBytes(input, output, item, ignored -> {});
            } catch (IOException e) {
                // ACTION_CREATE_DOCUMENT just created this file. Avoid leaving a partial APK.
                try {
                    if (DocumentsContract.isDocumentUri(this, destination))
                        DocumentsContract.deleteDocument(resolver, destination);
                } catch (IOException | RuntimeException ignored) { }
                throw new GitHubUpdates.Rejected("Couldn’t save the APK. Check available storage and choose a folder again.");
            }
            return () -> {
                ready();
                toast("Saved " + item.filename());
            };
        }, this::chooseFile);
    }

    private void install() {
        if (selected == null || !upgrade) return;
        if (!cached(selected).isFile()) {
            toast("Download the APK again before installing.");
            selected = null;
            checkLatest();
            return;
        }
        if (!getPackageManager().canRequestPackageInstalls()) {
            try {
                startActivityForResult(new Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                        Uri.parse("package:" + getPackageName())), ALLOW);
            } catch (RuntimeException unavailable) {
                toast("Your device cannot install updates from COLT. You can still save the APK.");
            }
            return;
        }
        Uri location = FileProvider.getUriForFile(this, getPackageName() + ".updates", cached(selected));
        open(new Intent(Intent.ACTION_VIEW).setDataAndType(location, APK)
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION));
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (request == ALLOW) {
            if (getPackageManager().canRequestPackageInstalls()) install();
            else toast("Installation was not allowed. The verified APK is still available to save.");
        } else if (request == SAVE && result == RESULT_OK && data != null && data.getData() != null
                && selected != null) {
            save(data.getData());
        }
    }

    private void open(Intent intent) {
        try {
            startActivity(intent);
        } catch (RuntimeException unavailable) {
            toast("Android could not open this link or file.");
        }
    }

    private void toast(String message) { Toast.makeText(this, message, Toast.LENGTH_LONG).show(); }
    private int dp(int value) { return Math.round(value * getResources().getDisplayMetrics().density); }
    private String size(Release item) { return Formatter.formatShortFileSize(this, item.size()); }

    private void reset() {
        body.removeAllViews();
        scroll.scrollTo(0, 0);
        text(body, "Installed  ·  COLT " + installed, 15, MUTED, true);
    }

    private LinearLayout card() {
        var panel = new LinearLayout(this);
        panel.setOrientation(LinearLayout.VERTICAL);
        panel.setPadding(dp(16), dp(10), dp(16), dp(12));
        var background = new GradientDrawable();
        background.setColor(Color.WHITE);
        background.setCornerRadius(dp(16));
        background.setStroke(dp(1), 0xffd7e1e9);
        panel.setBackground(background);
        var params = new LinearLayout.LayoutParams(-1, -2);
        params.setMargins(0, dp(8), 0, dp(8));
        body.addView(panel, params);
        return panel;
    }

    private TextView text(LinearLayout parent, String message, int sp, int color, boolean bold) {
        var label = new TextView(this);
        label.setText(message);
        label.setTextSize(sp);
        label.setTextColor(color);
        label.setPadding(0, dp(6), 0, dp(6));
        if (bold) label.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        parent.addView(label);
        return label;
    }

    private Button action(LinearLayout parent, String title, boolean primary, Runnable click) {
        var button = new Button(this);
        button.setText(title);
        button.setTextSize(15);
        button.setAllCaps(false);
        button.setMinHeight(dp(48));
        button.setTextColor(primary ? Color.WHITE : NAVY);
        var shape = new GradientDrawable();
        shape.setColor(primary ? TEAL : 0xffe9f1f6);
        shape.setCornerRadius(dp(10));
        button.setBackground(new android.graphics.drawable.RippleDrawable(
                android.content.res.ColorStateList.valueOf(0x30112338), shape, null));
        button.setOnClickListener(v -> click.run());
        var params = new LinearLayout.LayoutParams(parent.getOrientation() == LinearLayout.VERTICAL ? -1 : -2, -2);
        if (parent.getOrientation() == LinearLayout.VERTICAL) params.topMargin = dp(8);
        parent.addView(button, params);
        return button;
    }
}
