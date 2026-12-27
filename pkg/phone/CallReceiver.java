// SPDX-License-Identifier: Unlicense OR MIT

package komarugram.phone;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;

/** CallReceiver takes the button of a call's notification that ends the call. */
public final class CallReceiver extends BroadcastReceiver {
	@Override public void onReceive(Context ctx, Intent intent) {
		Phone.act(Phone.HANG_UP);
	}
}
