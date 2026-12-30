package org.irandigitalresistance.colt;

import android.app.Activity;
import android.app.Application;
import android.os.Bundle;

public final class ColtApplication extends Application implements Application.ActivityLifecycleCallbacks {
    @Override public void onCreate() {
        super.onCreate();
        Live.initialize(this);
        registerActivityLifecycleCallbacks(this);
    }

    @Override public void onTrimMemory(int level) {
        super.onTrimMemory(level);
        Live.record("memory", "level", level);
    }

    @Override public void onActivityResumed(Activity a) {
        Live.record("app", "state", a instanceof VpnActivity ? "vpn_open" : "foreground");
        AndroidSignals.power(this);
    }
    @Override public void onActivityPaused(Activity a) {
        Live.record("app", "state", a instanceof VpnActivity ? "vpn_close" : "background");
    }
    @Override public void onActivityCreated(Activity a, Bundle b) {}
    @Override public void onActivityStarted(Activity a) {}
    @Override public void onActivityStopped(Activity a) {}
    @Override public void onActivityDestroyed(Activity a) {}
    @Override public void onActivitySaveInstanceState(Activity a, Bundle b) {}
}
