package org.irandigitalresistance.colt;

import android.content.Context;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.content.pm.Signature;
import android.os.Build;

import java.io.File;
import java.io.IOException;
import java.util.Arrays;
import java.util.zip.ZipFile;

final class ApkVerifier {
    /** Reject untrusted archives even for Save APK. Only an actual upgrade can reach the installer. */
    @SuppressWarnings("deprecation")
    static boolean check(Context context, File apk, AndroidReleases.Release release) throws IOException {
        var pm = context.getPackageManager();
        int flags = Build.VERSION.SDK_INT >= 28 ? PackageManager.GET_SIGNING_CERTIFICATES : PackageManager.GET_SIGNATURES;
        PackageInfo installed;
        try {
            installed = pm.getPackageInfo(context.getPackageName(), flags);
        } catch (PackageManager.NameNotFoundException e) {
            throw new GitHubUpdates.Rejected("Android could not check the installed copy of COLT.");
        }
        PackageInfo candidate = pm.getPackageArchiveInfo(apk.getAbsolutePath(), flags);
        if (candidate == null || !installed.packageName.equals(candidate.packageName)
                || !release.version().toString().equals(candidate.versionName)) {
            throw new GitHubUpdates.Rejected("The APK does not match the selected COLT release.");
        }
        Signature[] expected = signers(installed);
        if (expected == null || expected.length == 0 || !Arrays.equals(expected, signers(candidate))) {
            throw new GitHubUpdates.Rejected("The signing certificate differs from this copy of COLT.");
        }
        if (candidate.applicationInfo == null || candidate.applicationInfo.minSdkVersion > Build.VERSION.SDK_INT
                || !supportsDevice(apk)) {
            throw new GitHubUpdates.Rejected("This APK does not support your Android version or processor.");
        }
        boolean newer = release.version().compareTo(AndroidReleases.Version.parse("v" + installed.versionName)) > 0;
        if (newer && code(candidate) <= code(installed)) {
            throw new GitHubUpdates.Rejected("Android cannot upgrade to this build. Check the release notes.");
        }
        return newer;
    }

    private static boolean supportsDevice(File apk) throws IOException {
        try (ZipFile zip = new ZipFile(apk)) {
            var entries = zip.entries();
            boolean nativeCode = false;
            while (entries.hasMoreElements()) {
                String name = entries.nextElement().getName();
                if (!name.startsWith("lib/") || !name.endsWith(".so")) continue;
                nativeCode = true;
                for (String abi : Build.SUPPORTED_ABIS) if (name.startsWith("lib/" + abi + "/")) return true;
            }
            return !nativeCode;
        }
    }

    @SuppressWarnings("deprecation")
    private static long code(PackageInfo info) {
        return Build.VERSION.SDK_INT >= 28 ? info.getLongVersionCode() : info.versionCode;
    }

    @SuppressWarnings("deprecation")
    private static Signature[] signers(PackageInfo info) {
        if (Build.VERSION.SDK_INT < 28) return info.signatures;
        return info.signingInfo == null ? null : info.signingInfo.getApkContentsSigners();
    }

    private ApkVerifier() {}
}
