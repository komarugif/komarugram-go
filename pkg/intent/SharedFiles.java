// SPDX-License-Identifier: Unlicense OR MIT

package komarugram.intent;

import android.content.ContentProvider;
import android.content.ContentValues;
import android.content.Context;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.net.Uri;
import android.os.Environment;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;

import java.io.File;
import java.io.FileNotFoundException;
import java.io.IOException;

/**
 * SharedFiles gives other apps the files the client hands them: one it opens
 * in them, and a picture on the clipboard. Android lets an app read only the
 * address it was handed, and only what the user sees anyway and the
 * directories of temporary files are read here, never the client's own data,
 * whatever address it is made to hand.
 */
public final class SharedFiles extends ContentProvider {
	static String authority(Context ctx) {
		return ctx.getPackageName() + ".files";
	}

	static Uri address(Context ctx, File file) {
		return new Uri.Builder().scheme("content").authority(authority(ctx)).path(file.getAbsolutePath()).build();
	}

	private File file(Uri uri) throws FileNotFoundException {
		String path = uri.getPath();
		if (path == null) {
			throw new FileNotFoundException("no path");
		}
		try {
			File file = new File(path).getCanonicalFile();
			// Those of os.UserCacheDir: SharedDir's, files_android.go, and
			// the temporary files', cmd/messenger/tempdir_android.go.
			File[] roots = {
				new File(getContext().getFilesDir(), "cache/shared"),
				new File(getContext().getFilesDir(), "cache/tmp"),
				Environment.getExternalStorageDirectory(),
			};
			for (File root : roots) {
				if (file.getPath().startsWith(root.getCanonicalPath() + File.separator)) {
					return file;
				}
			}
		} catch (IOException e) {
			throw new FileNotFoundException(e.toString());
		}
		throw new FileNotFoundException("not shared");
	}

	@Override public boolean onCreate() {
		return true;
	}

	@Override public ParcelFileDescriptor openFile(Uri uri, String mode) throws FileNotFoundException {
		if (!"r".equals(mode)) {
			throw new FileNotFoundException("read only");
		}
		return ParcelFileDescriptor.open(file(uri), ParcelFileDescriptor.MODE_READ_ONLY);
	}

	@Override public String getType(Uri uri) {
		String name = uri.getLastPathSegment();
		return Files.type(name != null ? name : "");
	}

	@Override public Cursor query(Uri uri, String[] columns, String where, String[] args, String order) {
		File file;
		try {
			file = file(uri);
		} catch (FileNotFoundException e) {
			return null;
		}
		if (columns == null) {
			columns = new String[]{OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE};
		}
		MatrixCursor c = new MatrixCursor(columns, 1);
		MatrixCursor.RowBuilder row = c.newRow();
		for (String column : columns) {
			if (OpenableColumns.DISPLAY_NAME.equals(column)) {
				row.add(file.getName());
			} else if (OpenableColumns.SIZE.equals(column)) {
				row.add(file.length());
			} else {
				row.add(null);
			}
		}
		return c;
	}

	@Override public Uri insert(Uri uri, ContentValues values) {
		throw new UnsupportedOperationException("read only");
	}

	@Override public int update(Uri uri, ContentValues values, String where, String[] args) {
		throw new UnsupportedOperationException("read only");
	}

	@Override public int delete(Uri uri, String where, String[] args) {
		throw new UnsupportedOperationException("read only");
	}
}
