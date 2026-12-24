// SPDX-License-Identifier: Unlicense OR MIT

package komarugram.appicon;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;

/**
 * DayReceiver is woken on the day the icon changes, and when the clock, a
 * restart or an update of the client may have made another of it.
 */
public final class DayReceiver extends BroadcastReceiver {
	@Override public void onReceive(Context ctx, Intent intent) {
		LauncherIcon.follow(ctx);
	}
}
