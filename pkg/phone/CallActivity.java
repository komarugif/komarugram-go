// SPDX-License-Identifier: Unlicense OR MIT

package komarugram.phone;

import android.app.Activity;
import android.app.KeyguardManager;
import android.content.Intent;
import android.graphics.Color;
import android.os.Build;
import android.os.Bundle;
import android.view.Gravity;
import android.view.View;
import android.view.WindowManager;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.Space;
import android.widget.TextView;

/**
 * CallActivity is what shows of a call that comes in while the screen is off
 * or locked, where Gio's window does not: who calls, and two buttons. Started
 * to answer, from the notification, it does that and shows nothing.
 */
public final class CallActivity extends Activity {
	static final String ANSWER = "komarugram.answer";

	private static CallActivity shown;

	@Override public void onCreate(Bundle state) {
		super.onCreate(state);
		if (getIntent().getBooleanExtra(ANSWER, false)) {
			answer();
			return;
		}
		Phone.Texts t = Phone.texts();
		if (t == null || !t.incoming) {
			finish();
			return;
		}
		if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O_MR1) {
			setShowWhenLocked(true);
			setTurnScreenOn(true);
		} else {
			getWindow().addFlags(WindowManager.LayoutParams.FLAG_SHOW_WHEN_LOCKED | WindowManager.LayoutParams.FLAG_TURN_SCREEN_ON);
		}
		getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
		shown = this;

		int pad = dp(32);
		LinearLayout all = new LinearLayout(this);
		all.setOrientation(LinearLayout.VERTICAL);
		all.setBackgroundColor(Color.rgb(0x15, 0x1b, 0x22));
		all.setPadding(pad, 3 * pad, pad, 2 * pad);
		all.addView(text(t.name, 32), wide());
		all.addView(text(t.status, 18), wide());
		all.addView(new Space(this), new LinearLayout.LayoutParams(0, 0, 1));
		LinearLayout row = new LinearLayout(this);
		row.addView(button(t.decline, 0xffc62828, new View.OnClickListener() {
			@Override public void onClick(View v) {
				Phone.act(Phone.HANG_UP);
				finish();
			}
		}), new LinearLayout.LayoutParams(0, dp(64), 1));
		row.addView(new Space(this), new LinearLayout.LayoutParams(dp(24), 1));
		row.addView(button(t.answer, 0xff2e9e4f, new View.OnClickListener() {
			@Override public void onClick(View v) {
				answer();
			}
		}), new LinearLayout.LayoutParams(0, dp(64), 1));
		all.addView(row, wide());
		setContentView(all);
	}

	@Override protected void onNewIntent(Intent intent) {
		super.onNewIntent(intent);
		if (intent.getBooleanExtra(ANSWER, false)) {
			answer();
		}
	}

	/** answer takes the call and brings the client's window, unlocking first. */
	private void answer() {
		Phone.act(Phone.ANSWER);
		if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
			((KeyguardManager)getSystemService(KEYGUARD_SERVICE)).requestDismissKeyguard(this, null);
		}
		Intent client = getPackageManager().getLaunchIntentForPackage(getPackageName());
		if (client != null) {
			startActivity(client.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
		}
		finish();
	}

	/** over closes it once the call is no longer to be answered. */
	static void over() {
		final CallActivity a = shown;
		if (a != null) {
			a.runOnUiThread(new Runnable() {
				@Override public void run() {
					a.finish();
				}
			});
		}
	}

	@Override protected void onDestroy() {
		if (shown == this) {
			shown = null;
		}
		super.onDestroy();
	}

	private int dp(int v) {
		return Math.round(v * getResources().getDisplayMetrics().density);
	}

	private static LinearLayout.LayoutParams wide() {
		return new LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
	}

	private TextView text(String s, int size) {
		TextView v = new TextView(this);
		v.setText(s);
		v.setTextSize(size);
		v.setTextColor(Color.WHITE);
		v.setGravity(Gravity.CENTER);
		v.setPadding(0, dp(8), 0, 0);
		return v;
	}

	private Button button(String s, int color, View.OnClickListener click) {
		Button b = new Button(this);
		b.setText(s);
		b.setAllCaps(false);
		b.setTextSize(18);
		b.setTextColor(Color.WHITE);
		android.graphics.drawable.GradientDrawable plate = new android.graphics.drawable.GradientDrawable();
		plate.setColor(color);
		plate.setCornerRadius(dp(32));
		b.setBackground(plate);
		b.setOnClickListener(click);
		return b;
	}
}
