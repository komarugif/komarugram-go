// SPDX-License-Identifier: Unlicense OR MIT

package komarugram.intent;

import android.app.Activity;
import android.content.ClipData;
import android.content.Intent;
import android.database.Cursor;
import android.net.Uri;
import android.os.Bundle;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;

import java.io.IOException;
import java.util.ArrayList;
import java.util.List;

/**
 * ChooserActivity shows a dialog of the system's that chooses files, and
 * gives Go the files open: Android lets them be read only while the activity
 * the dialog answered is there. It draws nothing of its own.
 */
public final class ChooserActivity extends Activity {
	static final String ID = "id";
	static final String DIALOG = "dialog";

	private boolean answered;

	@Override public void onCreate(Bundle state) {
		super.onCreate(state);
		// Made again while the dialog is open, it only waits for its answer.
		if (state != null) {
			return;
		}
		try {
			Intent dialog = getIntent().getParcelableExtra(DIALOG);
			startActivityForResult(dialog, 1);
		} catch (RuntimeException e) {
			answer("", "", Files.problem(e));
			end();
		}
	}

	@Override protected void onActivityResult(int request, int result, Intent data) {
		super.onActivityResult(request, result, data);
		final List<Uri> chosen = new ArrayList<Uri>();
		if (result == RESULT_OK && data != null) {
			ClipData clip = data.getClipData();
			if (clip != null) {
				for (int i = 0; i < clip.getItemCount(); i++) {
					if (clip.getItemAt(i).getUri() != null) {
						chosen.add(clip.getItemAt(i).getUri());
					}
				}
			} else if (data.getData() != null) {
				chosen.add(data.getData());
			}
		}
		if (chosen.isEmpty()) {
			answer("", "", "");
			end();
			return;
		}
		Intent dialog = getIntent().getParcelableExtra(DIALOG);
		final boolean write = dialog != null && Intent.ACTION_CREATE_DOCUMENT.equals(dialog.getAction());
		// What keeps the files may be a disk on the network.
		new Thread(new Runnable() {
			@Override public void run() {
				open(chosen, write);
				runOnUiThread(new Runnable() {
					@Override public void run() {
						end();
					}
				});
			}
		}).start();
	}

	private void open(List<Uri> chosen, boolean write) {
		List<ParcelFileDescriptor> files = new ArrayList<ParcelFileDescriptor>();
		StringBuilder names = new StringBuilder();
		try {
			for (Uri uri : chosen) {
				Files.checkForeign(this, uri);
				ParcelFileDescriptor file = write ? openToWrite(uri) : getContentResolver().openFileDescriptor(uri, "r");
				if (file == null) {
					throw new IOException("nothing at " + uri.getAuthority());
				}
				files.add(file);
				names.append(name(uri).replace('\n', ' ')).append('\n');
				if (write) {
					// Files.done needs it after this activity is gone.
					names.append(keep(uri) ? uri.toString() : "").append('\n');
				}
			}
		} catch (Exception e) {
			for (ParcelFileDescriptor file : files) {
				try {
					file.close();
				} catch (IOException ignored) {
				}
			}
			answer("", "", Files.problem(e));
			return;
		}
		StringBuilder numbers = new StringBuilder();
		for (ParcelFileDescriptor file : files) {
			numbers.append(file.detachFd()).append('\n');
		}
		answer(numbers.toString(), names.toString(), "");
	}

	private ParcelFileDescriptor openToWrite(Uri uri) throws IOException {
		try {
			return getContentResolver().openFileDescriptor(uri, "wt");
		} catch (IllegalArgumentException e) {
			// Not every app that keeps files knows how to empty one.
			return getContentResolver().openFileDescriptor(uri, "w");
		}
	}

	private boolean keep(Uri uri) {
		try {
			getContentResolver().takePersistableUriPermission(uri, Files.READ_WRITE);
			return true;
		} catch (SecurityException e) {
			return false;
		}
	}

	private String name(Uri uri) {
		try {
			Cursor c = getContentResolver().query(uri, new String[]{OpenableColumns.DISPLAY_NAME}, null, null, null);
			if (c != null) {
				try {
					if (c.moveToFirst() && !c.isNull(0)) {
						return c.getString(0);
					}
				} finally {
					c.close();
				}
			}
		} catch (RuntimeException ignored) {
		}
		String last = uri.getLastPathSegment();
		return last != null ? last : "";
	}

	private synchronized void answer(String files, String names, String problem) {
		if (answered) {
			return;
		}
		answered = true;
		try {
			Files.chosen(getIntent().getLongExtra(ID, 0), files, names, problem);
		} catch (UnsatisfiedLinkError ignored) {
			// Android ended the client meanwhile, and brought only this back.
		}
	}

	private void end() {
		finish();
		overridePendingTransition(0, 0);
	}

	@Override public void onDestroy() {
		if (isFinishing()) {
			answer("", "", "");
		}
		super.onDestroy();
	}
}
