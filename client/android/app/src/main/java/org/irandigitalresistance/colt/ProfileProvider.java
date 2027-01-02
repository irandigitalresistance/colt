package org.irandigitalresistance.colt;

import android.content.ContentProvider;
import android.content.ContentValues;
import android.content.Context;
import android.database.Cursor;
import android.net.Uri;
import android.os.Binder;
import android.os.Bundle;
import android.os.Process;

import org.irandigitalresistance.colt.coltbridge.Coltbridge;
import org.irandigitalresistance.colt.coltbridge.Session;

import java.io.File;
import java.io.IOException;

// The :vpn process owns WireGuard's Go runtime. Load the COLT bridge only in
// the main process. Two independent Go runtimes cannot share signal handlers.
public final class ProfileProvider extends ContentProvider {
    static Bundle request(Context context, String op, byte[] profile, byte[] grant) throws IOException {
        Bundle input = new Bundle();
        input.putByteArray("profile", profile);
        input.putByteArray("grant", grant);
        Uri uri = Uri.parse("content://" + context.getPackageName() + ".profiles");
        Bundle result = context.getContentResolver().call(uri, op, null, input);
        if (result == null || !result.getBoolean("ok")) throw new IOException("Invalid VPN profile or grant");
        return result;
    }

    @Override public boolean onCreate() { return true; }

    @Override public synchronized Bundle call(String op, String arg, Bundle input) {
        if (Binder.getCallingUid() != Process.myUid()) throw new SecurityException();
        Bundle result = new Bundle();
        if (input == null || getContext() == null) return result;
        byte[] profile = input.getByteArray("profile");
        byte[] grant = input.getByteArray("grant");
        try {
            Session session = Coltbridge.newSession(new File(getContext().getFilesDir(), "colt").getAbsolutePath());
            switch (op) {
                case "inspect":
                    if (profile == null) return result;
                    result.putInt("paths", Math.toIntExact(Coltbridge.pathCount(profile)));
                    result.putLong("paired", session.pairedMethods(profile));
                    break;
                case "pair":
                    if (profile == null || grant == null) return result;
                    session.pairBale(profile, grant);
                    result.putLong("paired", session.pairedMethods(profile));
                    break;
                case "forget":
                    session.forgetBale();
                    break;
                default:
                    return result;
            }
            result.putBoolean("ok", true);
        } catch (Exception invalid) {
            // Never send native errors or enrollment data back through Binder.
        }
        return result;
    }

    @Override public String getType(Uri uri) { return null; }
    @Override public Cursor query(Uri uri, String[] columns, String selection, String[] args, String order) { return null; }
    @Override public Uri insert(Uri uri, ContentValues values) { throw new UnsupportedOperationException(); }
    @Override public int update(Uri uri, ContentValues values, String selection, String[] args) { throw new UnsupportedOperationException(); }
    @Override public int delete(Uri uri, String selection, String[] args) { throw new UnsupportedOperationException(); }
}
