// SPDX-License-Identifier: Unlicense OR MIT

package komarugram.roundvideo;

import android.content.Context;
import android.hardware.display.DisplayManager;
import android.view.Display;

/** Screen tells Go how the device is held. */
final class Screen {
	private Screen() {}

	/** turned is by how many degrees the screen's picture is turned from the device's own. */
	static String turned(Context ctx, String unused, String unused2, long id) {
		DisplayManager displays = (DisplayManager)ctx.getSystemService(Context.DISPLAY_SERVICE);
		Display d = displays.getDisplay(Display.DEFAULT_DISPLAY);
		return Integer.toString(d != null ? d.getRotation() * 90 : 0);
	}
}
