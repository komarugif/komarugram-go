// SPDX-License-Identifier: Unlicense OR MIT

package komarugram.intent;

import android.app.DownloadManager;
import android.content.ActivityNotFoundException;
import android.content.ClipData;
import android.content.ClipDescription;
import android.content.ClipboardManager;
import android.content.ContentResolver;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.net.Uri;
import android.os.Build;
import android.os.Environment;
import android.os.ParcelFileDescriptor;
import android.provider.DocumentsContract;
import android.webkit.MimeTypeMap;

import java.io.File;
import java.io.IOException;
import java.util.Locale;
import java.util.Set;
import java.util.TreeSet;

/**
 * Files is what Go calls (files_android.go). Every method takes the
 * application's context, two texts and a number, and returns a text; what it
 * throws is told in the text after "!".
 */
final class Files {
	/** NO_APP is the problem of an intent no app takes, as files_android.go knows it. */
	private static final String NO_APP = "no app";
	private static final String UNKNOWN = "application/octet-stream";

	static final int READ_WRITE = Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_GRANT_WRITE_URI_PERMISSION;

	private Files() {}

	/**
	 * chosen tells Go which files a dialog chose: numbers, names, or why not;
	 * of PermissionActivity, the answer is in place of the names.
	 */
	static native void chosen(long id, String files, String names, String problem);

	static String problem(Throwable e) {
		if (e instanceof ActivityNotFoundException) {
			return NO_APP;
		}
		return String.valueOf(e);
	}

	/**
	 * checkForeign throws unless uri is another app's: a file: address would
	 * be read with the client's own rights, and so would one of SharedFiles,
	 * and what the app that answered named would be sent as chosen.
	 */
	static void checkForeign(Context ctx, Uri uri) throws IOException {
		if (!ContentResolver.SCHEME_CONTENT.equals(uri.getScheme()) || SharedFiles.authority(ctx).equals(uri.getAuthority())) {
			throw new IOException("not a file of another app: " + uri.getScheme());
		}
	}

	/**
	 * choose opens the dialog for files with one of extensions, a line each,
	 * dots included, "" for all; several is "" for one file.
	 */
	static String choose(Context ctx, String extensions, String several, long id) {
		try {
			Intent i = new Intent(Intent.ACTION_GET_CONTENT);
			i.addCategory(Intent.CATEGORY_OPENABLE);
			String[] all = types(extensions);
			i.setType(all.length == 1 ? all[0] : "*/*");
			if (all.length > 1) {
				i.putExtra(Intent.EXTRA_MIME_TYPES, all);
			}
			i.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, !several.isEmpty());
			start(ctx, i, id);
			return "";
		} catch (RuntimeException e) {
			return "!" + problem(e);
		}
	}

	/** create opens the dialog of where to save a file called name. */
	static String create(Context ctx, String name, String unused, long id) {
		try {
			Intent i = new Intent(Intent.ACTION_CREATE_DOCUMENT);
			i.addCategory(Intent.CATEGORY_OPENABLE);
			i.setType(type(name));
			i.putExtra(Intent.EXTRA_TITLE, name);
			start(ctx, i, id);
			return "";
		} catch (RuntimeException e) {
			return "!" + problem(e);
		}
	}

	private static void start(Context ctx, Intent dialog, long id) {
		Intent i = new Intent(ctx, ChooserActivity.class);
		i.putExtra(ChooserActivity.DIALOG, dialog);
		i.putExtra(ChooserActivity.ID, id);
		i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_MULTIPLE_TASK | Intent.FLAG_ACTIVITY_NO_ANIMATION);
		ctx.startActivity(i);
	}

	/** granted is "yes" where the client has the permission called name. */
	static String granted(Context ctx, String name, String unused, long id) {
		return ctx.checkSelfPermission(name) == PackageManager.PERMISSION_GRANTED ? "yes" : "";
	}

	/** permission has Android ask the user for the permission called name. */
	static String permission(Context ctx, String name, String unused, long id) {
		try {
			Intent i = new Intent(ctx, PermissionActivity.class);
			i.putExtra(PermissionActivity.PERMISSION, name);
			i.putExtra(PermissionActivity.ID, id);
			i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_MULTIPLE_TASK | Intent.FLAG_ACTIVITY_NO_ANIMATION);
			ctx.startActivity(i);
			return "";
		} catch (RuntimeException e) {
			return "!" + problem(e);
		}
	}

	/**
	 * done ends the writing of a file create chose, at address, and removes
	 * it where failed is not "": it is empty, or not whole.
	 */
	static String done(Context ctx, String address, String failed, long id) {
		try {
			Uri uri = Uri.parse(address);
			if (!failed.isEmpty()) {
				DocumentsContract.deleteDocument(ctx.getContentResolver(), uri);
			}
			ctx.getContentResolver().releasePersistableUriPermission(uri, READ_WRITE);
			return "";
		} catch (Exception e) {
			return "!" + problem(e);
		}
	}

	/** type is the MIME type of a file by its name. */
	static String type(String name) {
		int dot = name.lastIndexOf('.');
		String type = dot < 0 ? null : MimeTypeMap.getSingleton().getMimeTypeFromExtension(name.substring(dot + 1).toLowerCase(Locale.ROOT));
		return type != null ? type : UNKNOWN;
	}

	/**
	 * types are the MIME types of extensions. Pictures, videos and audio are
	 * asked for as a whole, since apps differ in how they name the formats;
	 * where Android knows no type for another extension, all files are.
	 */
	private static String[] types(String extensions) {
		String[] every = {"*/*"};
		Set<String> types = new TreeSet<String>();
		boolean media = false, unknown = false;
		for (String extension : extensions.split("\n")) {
			String type = type(extension);
			if (type.startsWith("image/") || type.startsWith("video/") || type.startsWith("audio/")) {
				type = type.substring(0, type.indexOf('/')) + "/*";
				media = true;
			}
			if (type.equals(UNKNOWN)) {
				unknown = true;
			} else {
				types.add(type);
			}
		}
		return types.isEmpty() || unknown && !media ? every : types.toArray(new String[0]);
	}

	/**
	 * folder is the directory of kind ("Download", "Pictures") that the user
	 * sees and an app writes files of its own to with no permission: from
	 * Android 11 on the one all apps share, before it the app's own there.
	 */
	static String folder(Context ctx, String kind, String unused, long id) {
		File dir = Build.VERSION.SDK_INT >= Build.VERSION_CODES.R
			? Environment.getExternalStoragePublicDirectory(kind)
			: ctx.getExternalFilesDir(kind);
		return dir != null ? dir.getAbsolutePath() : "";
	}

	/**
	 * own is the app's own directory of the shared storage, which Android
	 * makes as it is asked for here: the app may not make it itself.
	 */
	static String own(Context ctx, String unused, String unused2, long id) {
		File dir = ctx.getExternalFilesDir(null);
		return dir != null ? dir.getAbsolutePath() : "";
	}

	/** address is the content: address of the file at path, for other apps. */
	static String address(Context ctx, String path, String unused, long id) {
		return SharedFiles.address(ctx, new File(path)).toString();
	}

	/** show opens the directory at path in the app of files. */
	static String show(Context ctx, String path, String unused, long id) {
		try {
			String root = Environment.getExternalStorageDirectory().getPath() + File.separator;
			if (path.startsWith(root)) {
				Intent i = new Intent(Intent.ACTION_VIEW);
				i.setDataAndType(DocumentsContract.buildDocumentUri("com.android.externalstorage.documents", "primary:" + path.substring(root.length())),
					DocumentsContract.Document.MIME_TYPE_DIR);
				i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
				try {
					ctx.startActivity(i);
					return "";
				} catch (ActivityNotFoundException | SecurityException ignored) {
					// Not every such app opens a directory given to it.
				}
			}
			ctx.startActivity(new Intent(DownloadManager.ACTION_VIEW_DOWNLOADS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
			return "";
		} catch (RuntimeException e) {
			return "!" + problem(e);
		}
	}

	/** copy puts the picture at path on the clipboard. */
	static String copy(Context ctx, String path, String unused, long id) {
		try {
			ClipboardManager m = (ClipboardManager)ctx.getSystemService(Context.CLIPBOARD_SERVICE);
			Uri uri = SharedFiles.address(ctx, new File(path));
			ClipData clip = ClipData.newUri(ctx.getContentResolver(), "KomaruGram", uri);
			try {
				m.setPrimaryClip(clip);
			} catch (NullPointerException e) {
				// Waydroid's clipboard hands its text to the desktop's, and
				// fails on one of no text.
				m.setPrimaryClip(new ClipData(clip.getDescription(), new ClipData.Item("", null, uri)));
			}
			return "";
		} catch (RuntimeException e) {
			return "!" + problem(e);
		}
	}

	/** paste opens the picture on the clipboard: its number, "" for none. */
	static String paste(Context ctx, String unused, String unused2, long id) {
		try {
			ClipboardManager m = (ClipboardManager)ctx.getSystemService(Context.CLIPBOARD_SERVICE);
			ClipDescription about = m.getPrimaryClipDescription();
			ClipData clip = about != null && about.hasMimeType("image/*") ? m.getPrimaryClip() : null;
			if (clip == null || clip.getItemCount() == 0 || clip.getItemAt(0).getUri() == null) {
				return "";
			}
			Uri uri = clip.getItemAt(0).getUri();
			if (!ContentResolver.SCHEME_CONTENT.equals(uri.getScheme())) {
				return "";
			}
			ParcelFileDescriptor file = ctx.getContentResolver().openFileDescriptor(uri, "r");
			return file != null ? String.valueOf(file.detachFd()) : "";
		} catch (Exception e) {
			return "!" + problem(e);
		}
	}
}
