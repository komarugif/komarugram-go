// SPDX-License-Identifier: Unlicense OR MIT

package komarugram.notify;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.drawable.Icon;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.provider.Settings;
import android.service.notification.StatusBarNotification;
import android.util.Base64;

import java.util.Arrays;

/**
 * Notices is what Go calls (notify_android.go). The methods are as
 * intent.Call wants them; what they throw is told in the text after "!".
 */
final class Notices {
	private static final int ID = 1;
	/** LINES are the texts a notification shows, the newest last. */
	private static final String LINES = "komarugram.lines";
	private static final int MOST_LINES = 7;

	private static Bitmap icon;
	/** waiting is the notification touched before Go was there to be told. */
	private static String waiting;

	private Notices() {}

	private static native void opened(String tag);

	static void open(String tag) {
		try {
			opened(tag);
		} catch (UnsatisfiedLinkError e) {
			// The touch started the process.
			synchronized (Notices.class) {
				waiting = tag;
			}
		}
	}

	static synchronized String waiting(Context ctx, String unused, String unused2, long id) {
		String tag = waiting;
		waiting = null;
		return tag != null ? tag : "";
	}

	/** icon takes the picture of the status bar, a PNG in Base64. */
	static synchronized String icon(Context ctx, String png, String unused, long id) {
		byte[] data = Base64.decode(png, Base64.DEFAULT);
		icon = BitmapFactory.decodeByteArray(data, 0, data.length);
		return "";
	}

	static synchronized Icon icon() {
		return Icon.createWithBitmap(icon);
	}

	/**
	 * keep has KeepService keep the client running; fields are the title and
	 * the text of its notification and the name of its channel.
	 */
	static String keep(Context ctx, String fields, String unused, long id) {
		try {
			String[] f = fields.split("\0", 3);
			KeepService.keep(ctx, f[0], f[1], f[2]);
			return "";
		} catch (RuntimeException e) {
			// From Android 12 on, none may be started once out of sight.
			return "!" + e;
		}
	}

	static String drop(Context ctx, String unused, String unused2, long id) {
		KeepService.drop();
		return "";
	}

	private static NotificationManager manager(Context ctx) {
		return (NotificationManager)ctx.getSystemService(Context.NOTIFICATION_SERVICE);
	}

	/** allowed is "" where Android shows no notifications of the client. */
	static String allowed(Context ctx, String unused, String unused2, long id) {
		return manager(ctx).areNotificationsEnabled() ? "yes" : "";
	}

	/** sdk is Android's version, as a program knows it. */
	static String sdk(Context ctx, String unused, String unused2, long id) {
		return String.valueOf(Build.VERSION.SDK_INT);
	}

	/** settings opens Android's settings of the client's notifications. */
	static String settings(Context ctx, String unused, String unused2, long id) {
		try {
			Intent i;
			if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
				i = new Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS);
				i.putExtra(Settings.EXTRA_APP_PACKAGE, ctx.getPackageName());
			} else {
				i = new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", ctx.getPackageName(), null));
			}
			ctx.startActivity(i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
			return "";
		} catch (RuntimeException e) {
			return "!" + e;
		}
	}

	/**
	 * show shows the notification called tag. fields are its title, the id
	 * and the name of its channel, and its text, with zeros between them;
	 * sound is 0 for one that comes quietly.
	 */
	static synchronized String show(Context ctx, String tag, String fields, long sound) {
		try {
			String[] f = fields.split("\0", 4);
			String title = f[0], channel = f[1], name = f[2], text = f[3];
			NotificationManager m = manager(ctx);
			String[] lines = add(shown(m, tag), title, text);
			Notification.Builder b;
			if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
				// One there already keeps what the user set, and takes the name.
				NotificationChannel c = new NotificationChannel(channel, name, NotificationManager.IMPORTANCE_HIGH);
				c.enableVibration(true);
				m.createNotificationChannel(c);
				b = new Notification.Builder(ctx, channel);
				if (sound == 0) {
					// A member of a group whose summary alone makes a sound,
					// and there is no summary.
					b.setGroup("quiet");
					b.setGroupAlertBehavior(Notification.GROUP_ALERT_SUMMARY);
				}
			} else {
				b = new Notification.Builder(ctx);
				b.setPriority(sound != 0 ? Notification.PRIORITY_HIGH : Notification.PRIORITY_LOW);
				b.setDefaults(sound != 0 ? Notification.DEFAULT_ALL : 0);
			}
			Intent open = new Intent(ctx, OpenActivity.class);
			// Its address tells it from the others'.
			open.setData(Uri.fromParts("notice", tag, null));
			open.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_NO_ANIMATION);
			Bundle extras = new Bundle();
			extras.putStringArray(LINES, lines);
			StringBuilder all = new StringBuilder();
			for (String line : lines) {
				all.append(all.length() > 0 ? "\n" : "").append(line);
			}
			b.setSmallIcon(icon())
				.setContentTitle(title)
				.setContentText(text)
				.setStyle(new Notification.BigTextStyle().bigText(all))
				.setCategory(Notification.CATEGORY_MESSAGE)
				.setWhen(System.currentTimeMillis())
				.setShowWhen(true)
				.setAutoCancel(true)
				.addExtras(extras)
				.setContentIntent(PendingIntent.getActivity(ctx, 0, open, PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE));
			m.notify(tag, ID, b.build());
			return "";
		} catch (RuntimeException e) {
			return "!" + e;
		}
	}

	private static Notification shown(NotificationManager m, String tag) {
		for (StatusBarNotification n : m.getActiveNotifications()) {
			if (n.getId() == ID && tag.equals(n.getTag())) {
				return n.getNotification();
			}
		}
		return null;
	}

	/**
	 * add is what a notification says with text come: the texts before it are
	 * kept, but for those under another title, as of a client locked since,
	 * and one that says the same again.
	 */
	private static String[] add(Notification before, String title, String text) {
		String[] old = before != null ? before.extras.getStringArray(LINES) : null;
		CharSequence called = before != null ? before.extras.getCharSequence(Notification.EXTRA_TITLE) : null;
		if (old == null || old.length == 0 || called == null || !title.equals(called.toString())) {
			return new String[]{text};
		}
		if (old[old.length - 1].equals(text)) {
			return old;
		}
		int from = Math.max(0, old.length + 1 - MOST_LINES);
		String[] lines = Arrays.copyOfRange(old, from, old.length + 1);
		lines[lines.length - 1] = text;
		return lines;
	}

	/** tags are the notifications shown now, a line each. */
	static String tags(Context ctx, String unused, String unused2, long id) {
		try {
			StringBuilder tags = new StringBuilder();
			for (StatusBarNotification n : manager(ctx).getActiveNotifications()) {
				if (n.getId() == ID && n.getTag() != null) {
					tags.append(n.getTag()).append('\n');
				}
			}
			return tags.toString();
		} catch (RuntimeException e) {
			return "!" + e;
		}
	}

	static String cancel(Context ctx, String tag, String unused, long id) {
		manager(ctx).cancel(tag, ID);
		return "";
	}
}
