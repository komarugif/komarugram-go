// SPDX-License-Identifier: Unlicense OR MIT

package komarugram.miniapp;

import android.app.Activity;
import android.content.ClipData;
import android.content.ContentResolver;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.webkit.ValueCallback;

import java.util.ArrayList;
import java.util.List;

/**
 * UploadActivity opens the system's dialog for the files a page asks for: its
 * answer comes to an activity, and Gio's passes none on. It draws nothing of
 * its own.
 */
public final class UploadActivity extends Activity {
	static final String DIALOG = "dialog";

	/** waiting is the page's, until it is answered; of the main thread. */
	private static ValueCallback<Uri[]> waiting;

	/** open is whether a page waits for an answer, for any thread. */
	static volatile boolean open;

	static void expect(ValueCallback<Uri[]> chosen) {
		answer(null);
		waiting = chosen;
		open = chosen != null;
	}

	/** answer gives the page the files, null for none: it asks for no others before. */
	static void answer(Uri[] files) {
		ValueCallback<Uri[]> to = waiting;
		waiting = null;
		open = false;
		if (to != null) {
			to.onReceiveValue(files);
		}
	}

	@Override public void onCreate(Bundle state) {
		super.onCreate(state);
		// Made again while the dialog is open, it only waits for its answer.
		if (state != null) {
			return;
		}
		try {
			startActivityForResult((Intent) getIntent().getParcelableExtra(DIALOG), 1);
		} catch (RuntimeException e) {
			finish();
		}
	}

	@Override protected void onActivityResult(int request, int result, Intent data) {
		super.onActivityResult(request, result, data);
		List<Uri> chosen = new ArrayList<Uri>();
		if (result == RESULT_OK && data != null) {
			ClipData clip = data.getClipData();
			if (clip != null) {
				for (int i = 0; i < clip.getItemCount(); i++) {
					take(clip.getItemAt(i).getUri(), chosen);
				}
			} else {
				take(data.getData(), chosen);
			}
		}
		answer(chosen.isEmpty() ? null : chosen.toArray(new Uri[0]));
		finish();
	}

	/** take adds uri to chosen, if it is another app's: the client's own files are not the page's. */
	private void take(Uri uri, List<Uri> chosen) {
		if (uri == null || !ContentResolver.SCHEME_CONTENT.equals(uri.getScheme())
			|| uri.getAuthority() == null || uri.getAuthority().startsWith(getPackageName())) {
			return;
		}
		try {
			// The right to read it ends with this activity, and the page
			// reads it when it sends it.
			grantUriPermission(getPackageName(), uri, Intent.FLAG_GRANT_READ_URI_PERMISSION);
		} catch (SecurityException e) {
			// The page may still read it at once.
		}
		chosen.add(uri);
	}

	@Override public void onDestroy() {
		if (isFinishing()) {
			answer(null);
		}
		super.onDestroy();
	}

	@Override public void finish() {
		super.finish();
		overridePendingTransition(0, 0);
	}
}
