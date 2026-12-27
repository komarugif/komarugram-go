// SPDX-License-Identifier: Unlicense OR MIT

package komarugram.phone;

import android.Manifest;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.pm.ServiceInfo;
import android.os.Build;
import android.os.IBinder;

/**
 * CallService lets a call go on out of sight: Android gives the microphone and
 * the camera to a process that is not seen only while it has such a service,
 * started while it was.
 */
public final class CallService extends Service {
	private static CallService running;
	private static boolean wanted;

	static synchronized void keep(Context ctx) {
		if (running != null) {
			running.show();
			return;
		}
		wanted = true;
		Intent i = new Intent(ctx, CallService.class);
		if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
			ctx.startForegroundService(i);
		} else {
			ctx.startService(i);
		}
	}

	static synchronized void drop() {
		wanted = false;
		// One on its way must show its notification first, or Android ends
		// the process: onStartCommand stops it then.
		if (running != null) {
			running.stopSelf();
			running = null;
		}
	}

	@Override public int onStartCommand(Intent intent, int flags, int startId) {
		synchronized (CallService.class) {
			running = this;
			show();
			if (!wanted) {
				running = null;
				stopSelf();
			}
		}
		return START_NOT_STICKY;
	}

	private void show() {
		android.app.Notification n = Phone.notification(this);
		if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) {
			startForeground(Phone.ID, n);
			return;
		}
		// A type whose permission the user has not given is refused.
		int types = 0;
		if (checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED) {
			types |= ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE;
		}
		if (checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED) {
			types |= ServiceInfo.FOREGROUND_SERVICE_TYPE_CAMERA;
		}
		if (types == 0) {
			// Phone starts it only with the microphone; it was taken back.
			stopSelf();
			return;
		}
		startForeground(Phone.ID, n, types);
	}

	@Override public void onDestroy() {
		synchronized (CallService.class) {
			if (running == this) {
				running = null;
			}
		}
		super.onDestroy();
	}

	@Override public IBinder onBind(Intent intent) {
		return null;
	}
}
