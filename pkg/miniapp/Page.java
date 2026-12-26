// SPDX-License-Identifier: Unlicense OR MIT

package komarugram.miniapp;

import android.content.ActivityNotFoundException;
import android.content.Context;
import android.content.Intent;
import android.content.MutableContextWrapper;
import android.graphics.Outline;
import android.net.Uri;
import android.os.Message;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.ViewOutlineProvider;
import android.view.inputmethod.InputMethodManager;
import android.webkit.ConsoleMessage;
import android.webkit.DownloadListener;
import android.webkit.RenderProcessGoneDetail;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;

import androidx.webkit.JavaScriptReplyProxy;
import androidx.webkit.Profile;
import androidx.webkit.WebMessageCompat;
import androidx.webkit.WebViewCompat;
import androidx.webkit.WebViewFeature;

import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.util.Collection;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.Set;

/** Page is one page, in a WebView over the client's own view. It is of the main thread. */
final class Page {
	/** BRIDGE is the object the script of Go's sends through. */
	private static final String BRIDGE = "komarugramBridge";
	/** DEMO is the host of the demo's Mini App, which no network has. */
	private static final String DEMO = "demo.miniapp.invalid";
	/** SHOW_FIELD scrolls the field with the focus into sight. */
	private static final String SHOW_FIELD = "(function () { var e = document.activeElement;"
		+ " if (e && (e.isContentEditable || /^(INPUT|TEXTAREA)$/.test(e.tagName))) e.scrollIntoView({block: 'nearest'}); })()";
	/** FRAMES is how many messages can still be answered. */
	private static final int FRAMES = 128;
	private static final Set<String> EVERY_ORIGIN = Collections.singleton("*");

	private final Context app;
	private final long id;
	/** context is the activity the page is in, which changes under it. */
	private final MutableContextWrapper context;
	private WebView view;
	private Profile profile;
	private String profileName = "";
	private boolean once;
	private boolean closed;
	private boolean shown;
	/** drawn is whether there is something of the page to show. */
	private boolean drawn;
	private int x, y, width, height;

	private long lastFrame;
	private final Map<Long, JavaScriptReplyProxy> frames = new LinkedHashMap<Long, JavaScriptReplyProxy>() {
		@Override protected boolean removeEldestEntry(Map.Entry<Long, JavaScriptReplyProxy> eldest) {
			return size() > FRAMES;
		}
	};

	Page(Context app, long id) {
		this.app = app;
		this.id = id;
		context = new MutableContextWrapper(app);
	}

	/**
	 * supported tells whether the WebView has what the pages stand on: a
	 * message that names the frame it is of, a script before the page's own,
	 * and profiles.
	 */
	static boolean supported() {
		return WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER)
			&& WebViewFeature.isFeatureSupported(WebViewFeature.DOCUMENT_START_SCRIPT)
			&& WebViewFeature.isFeatureSupported(WebViewFeature.MULTI_PROFILE);
	}

	/** open tells whether one of pages is on the profile called name. */
	static boolean open(Collection<Page> pages, String name) {
		for (Page page : pages) {
			if (page.profileName.equals(name)) {
				return true;
			}
		}
		return false;
	}

	/** empty removes what sites keep in profile. */
	static void empty(Profile profile) {
		if (profile != null) {
			profile.getCookieManager().removeAllCookies(null);
			profile.getCookieManager().flush();
			profile.getWebStorage().deleteAllData();
		}
	}

	void open(String url, String name, boolean once, String demo, String script) {
		if (!supported()) {
			Pages.told(id, "failed", "old WebView", "", 0);
			close();
			return;
		}
		View window = Pages.window();
		if (window != null) {
			context.setBaseContext(window.getContext());
		}
		this.once = once;
		profileName = name;
		view = new WebView(context);
		WebViewCompat.setProfile(view, name);
		profile = WebViewCompat.getProfile(view);

		WebSettings s = view.getSettings();
		s.setJavaScriptEnabled(true);
		s.setDomStorageEnabled(true);
		s.setSupportMultipleWindows(true);
		s.setAllowFileAccess(false);
		s.setAllowContentAccess(false);
		s.setGeolocationEnabled(false);
		view.setWebViewClient(new Client(demo));
		view.setWebChromeClient(new Chrome());
		view.setDownloadListener(new DownloadListener() {
			@Override public void onDownloadStart(String url, String agent, String disposition, String type, long length) {
				ask(url);
			}
		});
		if (!script.isEmpty()) {
			WebViewCompat.addWebMessageListener(view, BRIDGE, EVERY_ORIGIN, new WebViewCompat.WebMessageListener() {
				@Override public void onPostMessage(WebView from, WebMessageCompat message, Uri origin, boolean isMainFrame, JavaScriptReplyProxy reply) {
					if (closed || message.getType() != WebMessageCompat.TYPE_STRING || message.getData() == null) {
						return;
					}
					frames.put(++lastFrame, reply);
					Pages.told(id, "message", message.getData(), String.valueOf(origin), lastFrame);
				}
			});
			WebViewCompat.addDocumentStartJavaScript(view, script, EVERY_ORIGIN);
		}
		view.setVisibility(View.INVISIBLE);
		attach();
		Pages.told(id, "started", "", "", 0);
		view.loadUrl(url);
	}

	/** attach puts the page over the client's view, wherever that is now. */
	void attach() {
		if (view == null) {
			return;
		}
		View window = Pages.window();
		ViewGroup to = window == null ? null : (ViewGroup) window.getParent();
		ViewGroup from = (ViewGroup) view.getParent();
		if (from != null) {
			if (from == to) {
				return;
			}
			from.removeView(view);
		}
		if (to == null) {
			// The activity that is gone is not to be held.
			context.setBaseContext(app);
			return;
		}
		context.setBaseContext(window.getContext());
		to.addView(view, params());
	}

	private FrameLayout.LayoutParams params() {
		FrameLayout.LayoutParams p = new FrameLayout.LayoutParams(width, height, Gravity.TOP | Gravity.LEFT);
		p.leftMargin = x;
		p.topMargin = y;
		return p;
	}

	void place(int x, int y, int width, int height) {
		boolean lower = height < this.height;
		this.x = x;
		this.y = y;
		this.width = width;
		this.height = height;
		if (view != null && view.getParent() != null) {
			view.setLayoutParams(params());
			if (lower && view.hasFocus()) {
				// The keyboard took the room: what is typed in stays seen.
				view.postDelayed(new Runnable() {
					@Override public void run() {
						if (!closed) {
							view.evaluateJavascript(SHOW_FIELD, null);
						}
					}
				}, 100);
			}
		}
	}

	void corner(final int radius) {
		if (view == null) {
			return;
		}
		view.setOutlineProvider(new ViewOutlineProvider() {
			@Override public void getOutline(View v, Outline outline) {
				// The top corners are above the page, which begins under a title.
				outline.setRoundRect(0, -radius, v.getWidth(), v.getHeight(), radius);
			}
		});
		view.setClipToOutline(radius > 0);
	}

	void background(int color) {
		if (view != null) {
			view.setBackgroundColor(color);
		}
	}

	void show(boolean on) {
		shown = on;
		update();
	}

	private void update() {
		if (view == null) {
			return;
		}
		boolean on = shown && drawn;
		if (on == (view.getVisibility() == View.VISIBLE)) {
			return;
		}
		if (on) {
			view.onResume();
			view.setVisibility(View.VISIBLE);
			return;
		}
		giveFocusBack();
		view.setVisibility(View.INVISIBLE);
		view.onPause();
	}

	/** giveFocusBack gives the keys back to the client's view, and puts the page's keyboard away. */
	private void giveFocusBack() {
		if (!view.hasFocus()) {
			return;
		}
		InputMethodManager keyboard = (InputMethodManager) app.getSystemService(Context.INPUT_METHOD_SERVICE);
		if (keyboard != null) {
			keyboard.hideSoftInputFromWindow(view.getWindowToken(), 0);
		}
		View window = Pages.window();
		if (window != null) {
			window.requestFocus();
		}
	}

	void go(String how, String url) {
		if (view == null) {
			return;
		}
		if ("back".equals(how)) {
			view.goBack();
		} else if ("forward".equals(how)) {
			view.goForward();
		} else if ("reload".equals(how)) {
			view.reload();
		} else {
			view.loadUrl(url);
		}
	}

	void eval(String script, final long request) {
		if (view == null) {
			return;
		}
		view.evaluateJavascript(script, new ValueCallback<String>() {
			@Override public void onReceiveValue(String value) {
				if (!closed) {
					Pages.told(id, "reply", String.valueOf(value), "", request);
				}
			}
		});
	}

	void send(String text, long frame) {
		JavaScriptReplyProxy reply = frames.get(frame);
		if (reply != null) {
			// To a frame that navigated since, it goes nowhere.
			reply.postMessage(text);
		}
	}

	/** ask has the client decide on a link the page does not open itself. */
	private void ask(String url) {
		if (!closed && url != null) {
			Pages.told(id, "ask", url, "", 0);
		}
	}

	void close() {
		if (closed) {
			return;
		}
		closed = true;
		if (view != null) {
			giveFocusBack();
			ViewGroup parent = (ViewGroup) view.getParent();
			if (parent != null) {
				parent.removeView(view);
			}
			view.stopLoading();
			view.destroy();
			view = null;
		}
		frames.clear();
		if (once) {
			// Its files go in the next run, with Pages.keep.
			empty(profile);
		}
		context.setBaseContext(app);
		Pages.forget(id);
		Pages.told(id, "stopped", "", "", 0);
	}

	private final class Client extends WebViewClient {
		private final String demo;

		Client(String demo) {
			this.demo = demo;
		}

		@Override public boolean shouldOverrideUrlLoading(WebView v, WebResourceRequest request) {
			String scheme = String.valueOf(request.getUrl().getScheme()).toLowerCase(java.util.Locale.ROOT);
			if (scheme.equals("http") || scheme.equals("https") || scheme.equals("about") || scheme.equals("blob") || scheme.equals("data")) {
				return false;
			}
			// A link of another app, or of the client: tg:, ton:, tel:.
			if (request.isForMainFrame()) {
				ask(request.getUrl().toString());
			}
			return true;
		}

		@Override public WebResourceResponse shouldInterceptRequest(WebView v, WebResourceRequest request) {
			if (demo.isEmpty() || !DEMO.equals(request.getUrl().getHost())) {
				return null;
			}
			String name = String.valueOf(request.getUrl().getLastPathSegment());
			String type = name.endsWith(".js") ? "text/javascript" : name.endsWith(".css") ? "text/css" : "text/html";
			try {
				return new WebResourceResponse(type, "utf-8", new FileInputStream(new File(demo, new File(name).getName())));
			} catch (IOException e) {
				return new WebResourceResponse("text/plain", "utf-8", 404, "Not Found", null, null);
			}
		}

		// The page is another document's, or another place in it.
		@Override public void doUpdateVisitedHistory(WebView v, String url, boolean isReload) {
			if (!closed) {
				Pages.told(id, "page", String.valueOf(url), "", (v.canGoBack() ? 1 : 0) | (v.canGoForward() ? 2 : 0));
			}
		}

		@Override public void onPageCommitVisible(WebView v, String url) {
			if (!closed && !drawn) {
				drawn = true;
				update();
				Pages.told(id, "drawn", "", "", 0);
			}
		}

		@Override public boolean onRenderProcessGone(WebView v, RenderProcessGoneDetail detail) {
			// Unanswered, it would end the client too.
			Pages.told(id, "failed", "the page's process ended", "", 0);
			close();
			return true;
		}
	}

	private final class Chrome extends WebChromeClient {
		@Override public boolean onCreateWindow(WebView v, boolean isDialog, boolean isUserGesture, Message result) {
			// Where the new window goes is known only once a WebView is
			// given to it: one that nobody sees, which goes nowhere.
			final WebView next = new WebView(context);
			WebViewCompat.setProfile(next, profileName);
			next.setWebViewClient(new WebViewClient() {
				@Override public boolean shouldOverrideUrlLoading(WebView v, WebResourceRequest request) {
					ask(request.getUrl().toString());
					Pages.main.post(new Runnable() {
						@Override public void run() {
							next.destroy();
						}
					});
					return true;
				}

				@Override public boolean onRenderProcessGone(WebView v, RenderProcessGoneDetail detail) {
					next.destroy();
					return true;
				}
			});
			((WebView.WebViewTransport) result.obj).setWebView(next);
			result.sendToTarget();
			return true;
		}

		@Override public boolean onConsoleMessage(ConsoleMessage message) {
			// Not to the system's log, which would keep what an app says of
			// its user.
			return true;
		}

		@Override public void onCloseWindow(WebView v) {
			close();
		}

		@Override public boolean onShowFileChooser(WebView v, ValueCallback<Uri[]> chosen, FileChooserParams params) {
			View window = Pages.window();
			if (window == null) {
				return false;
			}
			Intent dialog = params.createIntent();
			if (params.getMode() == FileChooserParams.MODE_OPEN_MULTIPLE) {
				dialog.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true);
			}
			UploadActivity.expect(chosen);
			try {
				Intent i = new Intent(window.getContext(), UploadActivity.class);
				i.putExtra(UploadActivity.DIALOG, dialog);
				i.addFlags(Intent.FLAG_ACTIVITY_NO_ANIMATION);
				window.getContext().startActivity(i);
			} catch (ActivityNotFoundException e) {
				UploadActivity.answer(null);
			}
			return true;
		}
	}
}
