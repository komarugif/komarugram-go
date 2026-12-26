// SPDX-License-Identifier: Unlicense OR MIT

package komarugram.intent;

import android.app.Activity;
import android.content.pm.PackageManager;
import android.os.Bundle;
import android.os.SystemClock;

/**
 * PermissionActivity has Android ask the user for a permission, and gives Go
 * the answer: Android tells it to the activity that asked alone, and Gio's
 * passes none on. It draws nothing of its own.
 */
public final class PermissionActivity extends Activity {
	static final String ID = "id";
	static final String PERMISSION = "permission";

	/** AT_ONCE is less than a person takes to answer, in milliseconds. */
	private static final long AT_ONCE = 300;

	private boolean answered;
	/** asked is when, 0 where the activity was made again meanwhile. */
	private long asked;
	private boolean refusedBefore;

	@Override public void onCreate(Bundle state) {
		super.onCreate(state);
		// Made again while Android asks, it only waits for the answer.
		if (state != null) {
			return;
		}
		String permission = getIntent().getStringExtra(PERMISSION);
		refusedBefore = shouldShowRequestPermissionRationale(permission);
		asked = SystemClock.elapsedRealtime();
		requestPermissions(new String[]{permission}, 1);
	}

	@Override public void onRequestPermissionsResult(int request, String[] permissions, int[] results) {
		super.onRequestPermissionsResult(request, permissions, results);
		if (results.length > 0 && results[0] == PackageManager.PERMISSION_GRANTED) {
			answer("allowed");
		} else if (results.length > 0 && asked != 0 && !refusedBefore && !shouldShowRequestPermissionRationale(permissions[0])
			&& SystemClock.elapsedRealtime() - asked < AT_ONCE) {
			// Android does not say that it asks no more, and a dialog closed
			// without an answer looks the same but for the time it took.
			answer("not asked");
		} else {
			answer("refused");
		}
		finish();
		overridePendingTransition(0, 0);
	}

	private void answer(String what) {
		if (answered) {
			return;
		}
		answered = true;
		try {
			Files.chosen(getIntent().getLongExtra(ID, 0), "", what + "\n", "");
		} catch (UnsatisfiedLinkError ignored) {
			// Android ended the client meanwhile, and brought only this back.
		}
	}

	@Override public void onDestroy() {
		if (isFinishing()) {
			answer("refused");
		}
		super.onDestroy();
	}
}
