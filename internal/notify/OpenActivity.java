// SPDX-License-Identifier: Unlicense OR MIT

package komarugram.notify;

import android.app.Activity;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;

/**
 * OpenActivity is what a touch of a notification starts: it tells Go which
 * one, and brings the client's window. It shows nothing.
 */
public final class OpenActivity extends Activity {
	@Override public void onCreate(Bundle state) {
		super.onCreate(state);
		Uri address = getIntent().getData();
		if (address != null) {
			Notices.open(address.getSchemeSpecificPart());
		}
		Intent client = getPackageManager().getLaunchIntentForPackage(getPackageName());
		if (client != null) {
			startActivity(client.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
		}
		finish();
	}
}
