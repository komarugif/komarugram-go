// SPDX-License-Identifier: Unlicense OR MIT

package komarugram.miniapp;

import android.content.Context;
import android.content.pm.PackageInfo;
import android.os.Handler;
import android.os.Looper;
import android.view.View;

import androidx.webkit.ProfileStore;
import androidx.webkit.WebViewCompat;

import java.lang.ref.WeakReference;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

/**
 * Pages is what Go calls (webview_android.go) and what calls it. Every method
 * but host takes the application's context, two texts and a number, the
 * page's, and returns a text, a problem after "!". A WebView lives on the
 * main thread alone: the methods leave their work to it and do not wait.
 */
final class Pages {
	/** PROFILE begins the names of the profiles that are kept, and ONCE of those that are not. */
	static final String PROFILE = "komarugram/";
	static final String ONCE = "once/";

	static final Handler main = new Handler(Looper.getMainLooper());

	/** Of the main thread. */
	private static final Map<Long, Page> pages = new HashMap<Long, Page>();
	private static WeakReference<View> window = new WeakReference<View>(null);

	private Pages() {}

	/** told tells Go what became of page id; kind names it (webview_android.go). */
	static native void told(long id, String kind, String text, String more, long number);

	/** version is that of the system's WebView, "" where there is none. */
	static String version(Context ctx, String a, String b, long id) {
		try {
			PackageInfo info = WebViewCompat.getCurrentWebViewPackage(ctx);
			return info == null ? "" : String.valueOf(info.versionName);
		} catch (RuntimeException e) {
			return "";
		}
	}

	/**
	 * host tells the view the client draws in, null when it is gone: the
	 * pages lie over it, in the same parent, and move to the next one.
	 */
	static void host(final View view) {
		main.post(new Runnable() {
			@Override public void run() {
				window = new WeakReference<View>(view);
				for (Page page : new ArrayList<Page>(pages.values())) {
					page.attach();
				}
			}
		});
	}

	/** window is the view the client draws in, or null. */
	static View window() {
		return window.get();
	}

	/**
	 * open opens url. options are lines: the profile's name; "once" where
	 * nothing is to be kept; the directory of the demo's files, or nothing;
	 * and from the fourth on the script that runs before the page's own.
	 */
	static String open(final Context ctx, final String url, String options, final long id) {
		final String[] o = options.split("\n", 4);
		main.post(new Runnable() {
			@Override public void run() {
				Page page = new Page(ctx, id);
				pages.put(id, page);
				try {
					page.open(url, o[0], "once".equals(o[1]), o[2], o[3]);
				} catch (Throwable e) {
					// A WebView being updated, or one with no features,
					// throws errors of many kinds.
					told(id, "failed", String.valueOf(e), "", 0);
					page.close();
				}
			}
		});
		return "";
	}

	/** Work is something to do with a page that is there. */
	private abstract static class Work implements Runnable {
		private final long id;

		Work(long id) {
			this.id = id;
		}

		@Override public final void run() {
			Page page = pages.get(id);
			if (page != null) {
				with(page);
			}
		}

		abstract void with(Page page);
	}

	/** place puts the page at "x y width height" of the window, in pixels. */
	static String place(Context ctx, String where, String unused, long id) {
		final String[] n = where.split(" ");
		main.post(new Work(id) {
			@Override void with(Page page) {
				page.place(Integer.parseInt(n[0]), Integer.parseInt(n[1]), Integer.parseInt(n[2]), Integer.parseInt(n[3]));
			}
		});
		return "";
	}

	/** corner rounds the page's bottom corners by radius, in pixels. */
	static String corner(Context ctx, final String radius, String unused, long id) {
		main.post(new Work(id) {
			@Override void with(Page page) {
				page.corner(Integer.parseInt(radius));
			}
		});
		return "";
	}

	/** background is the color, as Android has it, of a page that has none. */
	static String background(Context ctx, final String color, String unused, long id) {
		main.post(new Work(id) {
			@Override void with(Page page) {
				page.background(Integer.parseInt(color));
			}
		});
		return "";
	}

	/** show shows the page, or hides it where on is "". */
	static String show(Context ctx, final String on, String unused, long id) {
		main.post(new Work(id) {
			@Override void with(Page page) {
				page.show(!on.isEmpty());
			}
		});
		return "";
	}

	/** go loads a URL, or goes "back", "forward" or "reload"s. */
	static String go(Context ctx, final String how, final String url, long id) {
		main.post(new Work(id) {
			@Override void with(Page page) {
				page.go(how, url);
			}
		});
		return "";
	}

	/** eval runs script in the page's main frame, and tells what it gave with the number request. */
	static String eval(Context ctx, final String script, final String request, long id) {
		main.post(new Work(id) {
			@Override void with(Page page) {
				page.eval(script, Long.parseLong(request));
			}
		});
		return "";
	}

	/** send sends text to the frame that sent the message with the number frame. */
	static String send(Context ctx, final String text, final String frame, long id) {
		main.post(new Work(id) {
			@Override void with(Page page) {
				page.send(text, Long.parseLong(frame));
			}
		});
		return "";
	}

	static String close(Context ctx, String a, String b, long id) {
		main.post(new Work(id) {
			@Override void with(Page page) {
				page.close();
			}
		});
		return "";
	}

	/** uploading tells whether the dialog for a page's files is open. */
	static String uploading(Context ctx, String a, String b, long id) {
		return UploadActivity.open ? "1" : "";
	}

	/** forget drops a page that is closed. */
	static void forget(long id) {
		pages.remove(id);
	}

	/**
	 * keep deletes the profiles of the client that are not among names, a
	 * line each. One a page was open on since the client started is only
	 * emptied: Android deletes it in the next run.
	 */
	static String keep(Context ctx, String names, String unused, long id) {
		final Set<String> kept = new HashSet<String>(Arrays.asList(names.split("\n")));
		main.post(new Runnable() {
			@Override public void run() {
				try {
					if (!Page.supported()) {
						return;
					}
					ProfileStore store = ProfileStore.getInstance();
					List<String> all = new ArrayList<String>(store.getAllProfileNames());
					for (String name : all) {
						if (kept.contains(name) || !name.startsWith(PROFILE) && !name.startsWith(ONCE)) {
							continue;
						}
						if (Page.open(pages.values(), name)) {
							continue;
						}
						try {
							store.deleteProfile(name);
						} catch (IllegalStateException e) {
							Page.empty(store.getProfile(name));
						}
					}
				} catch (Throwable e) {
					told(0, "log", "clear the profiles of pages: " + e, "", 0);
				}
			}
		});
		return "";
	}
}
