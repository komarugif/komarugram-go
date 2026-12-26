// SPDX-License-Identifier: Unlicense OR MIT

package komarugram.notify;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.os.Build;
import android.os.IBinder;

/**
 * KeepService does nothing but be there: Android neither freezes nor ends a
 * process with a foreground service once its window is out of sight, or
 * swept away. The price is a notification that stays. Gio has a service of
 * the kind, whose notification has the app's colored icon, a blot in the
 * status bar, and a channel named for the app.
 */
public final class KeepService extends Service {
	private static final int ID = 2;
	private static final String CHANNEL = "background";

	private static KeepService running;
	/** wanted is false once it is to stop, be it before it has started. */
	private static boolean wanted;
	private static String title, text, name;

	/** keep starts it, or has it say something else. */
	static synchronized void keep(Context ctx, String title, String text, String name) {
		KeepService.title = title;
		KeepService.text = text;
		KeepService.name = name;
		Intent i = new Intent(ctx, KeepService.class);
		if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
			ctx.startForegroundService(i);
		} else {
			ctx.startService(i);
		}
		wanted = true;
	}

	static synchronized void drop() {
		wanted = false;
		// One on its way must show its notification first, or Android ends
		// the process: onStartCommand stops it then.
		if (running != null) {
			running.stopSelf();
		}
	}

	@Override public int onStartCommand(Intent intent, int flags, int startId) {
		synchronized (KeepService.class) {
			running = this;
			show();
			if (!wanted) {
				stopSelf();
			}
		}
		// Started again by Android alone, no Go program would run in it.
		return START_NOT_STICKY;
	}

	private void show() {
		Notification.Builder b;
		if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
			NotificationChannel c = new NotificationChannel(CHANNEL, name, NotificationManager.IMPORTANCE_LOW);
			c.setShowBadge(false);
			((NotificationManager)getSystemService(NOTIFICATION_SERVICE)).createNotificationChannel(c);
			b = new Notification.Builder(this, CHANNEL);
		} else {
			b = new Notification.Builder(this);
			b.setPriority(Notification.PRIORITY_MIN);
		}
		Intent client = getPackageManager().getLaunchIntentForPackage(getPackageName());
		if (client != null) {
			b.setContentIntent(PendingIntent.getActivity(this, 0, client, PendingIntent.FLAG_IMMUTABLE));
		}
		Notification n = b.setSmallIcon(Notices.icon())
			.setContentTitle(title)
			.setContentText(text)
			.setCategory(Notification.CATEGORY_SERVICE)
			.setGroup(CHANNEL)
			.setShowWhen(false)
			.setOngoing(true)
			.build();
		if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
			startForeground(ID, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE);
		} else {
			startForeground(ID, n);
		}
	}

	@Override public void onDestroy() {
		synchronized (KeepService.class) {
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
