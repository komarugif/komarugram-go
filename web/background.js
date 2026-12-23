// SPDX-License-Identifier: Unlicense OR MIT

// What the page does while nobody looks at it: the count of unread chats in
// its title and on its icon, and Go's timers.
globalThis.komarugramBackground = (() => {
	"use strict";
	let count = 0;
	// The title without the count, as the client set it, and with it, as it
	// was set here.
	let title = document.title, shown = title;
	const show = () => {
		document.title = count > 0 ? "(" + count + ") " + title : title;
		shown = document.title;
	};
	new MutationObserver(() => {
		if (document.title === shown) return;
		title = document.title;
		show();
	}).observe(document.querySelector("title"), { childList: true, characterData: true, subtree: true });

	return {
		// unread is called by the client (cmd/messenger) when the count changes.
		unread(n) {
			if (n === count) return;
			count = n;
			show();
			// Only an installed page has an icon to put it on.
			const told = n > 0 ? navigator.setAppBadge?.(n) : navigator.clearAppBadge?.();
			told?.catch(() => {});
		},

		// keepTimers wakes Go once a second while the page is hidden. The
		// browser lets a hidden page's timers go once a minute, later than
		// Telegram waits for a ping (60 s), and the connection that brings
		// the messages would be lost again and again. A worker's timers are
		// not held back. Go takes the call for its own timer's.
		keepTimers(go) {
			let worker = null;
			const look = () => {
				if (!document.hidden) {
					worker?.terminate();
					worker = null;
				} else if (!worker) {
					worker = new Worker("ticker.js");
					worker.onmessage = () => {
						// None after the client has ended (crash.js).
						if (go._scheduledTimeouts.size > 0) go._resume();
					};
				}
			};
			document.addEventListener("visibilitychange", look);
			look();
		},
	};
})();
