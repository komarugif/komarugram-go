// SPDX-License-Identifier: Unlicense OR MIT

package komarugram.appicon;

import android.app.AlarmManager;
import android.app.PendingIntent;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;

import java.util.Calendar;

/**
 * LauncherIcon has the launcher show one of the icons of the APK: each is an
 * alias of the activity, of which one is enabled. The days are counted here
 * and not in Go, which does not run when only the date changed.
 */
final class LauncherIcon {
	private static final String FILE = "komarugram.appicon";
	private static final String CHOICE = "choice";

	private LauncherIcon() {}

	/** choose takes the user's choice, one of appicon.Choices; see intent.Call. */
	static String choose(Context ctx, String choice, String unused, long id) {
		ctx.getSharedPreferences(FILE, Context.MODE_PRIVATE).edit().putString(CHOICE, choice).apply();
		show(ctx, choice);
		return "";
	}

	/** follow shows what the choice made before asks for today. */
	static void follow(Context ctx) {
		SharedPreferences kept = ctx.getSharedPreferences(FILE, Context.MODE_PRIVATE);
		show(ctx, kept.getString(CHOICE, ""));
	}

	private static synchronized void show(Context ctx, String choice) {
		boolean fixed = choice.equals("default") || choice.equals("newyear");
		Calendar now = Calendar.getInstance();
		boolean newYear = fixed ? choice.equals("newyear") : isNewYear(now);
		// The one shown first, for the application never to be without.
		enable(ctx, newYear ? "NewYearIcon" : "DefaultIcon", true);
		enable(ctx, newYear ? "DefaultIcon" : "NewYearIcon", false);

		AlarmManager alarms = (AlarmManager) ctx.getSystemService(Context.ALARM_SERVICE);
		PendingIntent day = PendingIntent.getBroadcast(ctx, 0, new Intent(ctx, DayReceiver.class),
			PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
		if (fixed) {
			alarms.cancel(day);
		} else {
			// Once the device is awake after it: nobody looks before.
			alarms.set(AlarmManager.RTC, nextChange(now).getTimeInMillis(), day);
		}
	}

	private static void enable(Context ctx, String name, boolean on) {
		PackageManager pm = ctx.getPackageManager();
		ComponentName alias = new ComponentName(ctx.getPackageName(), "komarugram.appicon." + name);
		int state = on ? PackageManager.COMPONENT_ENABLED_STATE_ENABLED : PackageManager.COMPONENT_ENABLED_STATE_DISABLED;
		int is = pm.getComponentEnabledSetting(alias);
		if (is == PackageManager.COMPONENT_ENABLED_STATE_DEFAULT) {
			// As the manifest has it.
			is = name.equals("DefaultIcon") ? PackageManager.COMPONENT_ENABLED_STATE_ENABLED : PackageManager.COMPONENT_ENABLED_STATE_DISABLED;
		}
		if (is != state) {
			// Launchers build their lists anew at each.
			pm.setComponentEnabledSetting(alias, state, PackageManager.DONT_KILL_APP);
		}
	}

	/** isNewYear is appicon.Resolve's rule: from December 1 to January 1. */
	static boolean isNewYear(Calendar day) {
		int month = day.get(Calendar.MONTH);
		return month == Calendar.DECEMBER || month == Calendar.JANUARY && day.get(Calendar.DAY_OF_MONTH) == 1;
	}

	/** nextChange is the midnight after which the answer is another. */
	static Calendar nextChange(Calendar now) {
		Calendar day = (Calendar) now.clone();
		day.set(Calendar.HOUR_OF_DAY, 0);
		day.set(Calendar.MINUTE, 0);
		day.set(Calendar.SECOND, 0);
		day.set(Calendar.MILLISECOND, 0);
		boolean is = isNewYear(now);
		do {
			day.add(Calendar.DAY_OF_MONTH, 1);
		} while (isNewYear(day) == is);
		return day;
	}
}
