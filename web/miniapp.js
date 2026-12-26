// SPDX-License-Identifier: Unlicense OR MIT

// Telegram Mini Apps in windows of the page (windows.js): the app is in an
// <iframe>, and its header, its buttons and what it is told of its size are
// here, for its page is another site's and cannot be drawn in. The rest it
// asks is the client's (internal/messenger/miniapps, page_js.go).
//
// The app talks as in Telegram's own web clients: its SDK finds itself in a
// frame and posts JSON to the parent. A message counts by the window it came
// from, which only the app's own page has; what the frame is of is not told.
(() => {
	"use strict";
	const root = document.getElementById("giowindow");

	// Without allow-top-navigation the app cannot replace the client.
	const SANDBOX = "allow-scripts allow-popups allow-popups-to-escape-sandbox allow-forms allow-modals " +
		"allow-pointer-lock allow-storage-access-by-user-activation";
	// The browser asks the user for each of these itself.
	const ALLOW = "camera; microphone; geolocation; accelerometer; gyroscope; magnetometer; clipboard-write";
	const WIDTH = 420, HEIGHT = 680;
	// SILENCE is how long a page that has loaded may say nothing, and LOAD
	// how long it may load. A site that forbids frames looks so: the browser
	// tells its refusal to nobody.
	const SILENCE = 6000, LOAD = 20000;

	const element = (parent, tag, cls) => {
		const el = document.createElement(tag);
		el.className = cls;
		parent.append(el);
		return el;
	};
	const color = (value) => typeof value === "string" && /^#[0-9a-f]{6}$/i.test(value) ? value : "";
	const on = (surface) => {
		const n = parseInt(surface.slice(1), 16);
		return (n >> 16) * .299 + (n >> 8 & 255) * .587 + (n & 255) * .114 > 150 ? "#1b2733" : "#ffffff";
	};
	const telegram = (host) => /(^|\.)(t\.me|telegram\.(me|dog))$/.test(host);

	// open opens address in a window. told is given what the app asks of the
	// client, as its type and its data in JSON; closed is called when the user
	// closed the window. It returns what the client does with the app, and
	// throws when address is no page for a frame.
	const open = ({ address, title, theme, texts, told, closed }) => {
		const url = new URL(address);
		const own = url.origin === location.origin;
		if (url.protocol !== "https:" && !own) throw new Error("a Mini App is a page of https");
		let colors = {};
		try { colors = JSON.parse(theme) || {}; } catch {}

		const view = root.gioCreateWindow();
		const look = {
			title, minWidth: 300, minHeight: 320, mode: "windowed", back: false,
			surface: color(colors.bg_color), ink: color(colors.text_color),
		};
		view.gioConfigure({ ...look, width: WIDTH, height: HEIGHT });
		const restyle = (change) => view.gioConfigure(Object.assign(look, { mode: view.gioMode }, change));

		const box = element(view, "div", "mini-app");
		box.style.setProperty("--accent", color(colors.button_color) || "#2585c2");
		const wait = element(box, "div", "mini-wait");
		const frame = document.createElement("iframe");
		// The client's own origin is where the accounts are: a page of it, the
		// demo's, is in the frame without it.
		frame.setAttribute("sandbox", own ? SANDBOX : SANDBOX + " allow-same-origin");
		frame.allow = ALLOW;
		frame.title = title;
		box.append(frame);

		const silent = element(box, "div", "mini-silent");
		silent.hidden = true;
		element(silent, "span", "").textContent = texts.silent;
		const tab = element(silent, "button", "");
		tab.type = "button";
		tab.textContent = texts.tab;
		tab.onclick = () => {
			window.open(url.href, "_blank", "noopener,noreferrer");
			end();
		};

		// The app is answered at the origin it spoke from last. A page that
		// took its place in the frame since does not get the answer.
		let origin = own ? "null" : url.origin;
		const send = (eventType, eventData) => {
			frame.contentWindow?.postMessage(JSON.stringify({ eventType, eventData }), origin === "null" ? "*" : origin);
		};

		const row = element(box, "div", "mini-buttons");
		row.hidden = true;
		const buttons = {};
		for (const name of ["secondary", "main"]) {
			const b = buttons[name] = element(row, "button", "");
			b.type = "button";
			b.hidden = true;
			b.onclick = () => send(name + "_button_pressed", null);
		}
		const button = (name, p) => {
			const b = buttons[name], text = String(p.text ?? "").trim();
			b.hidden = !p.is_visible || !text;
			b.textContent = p.is_progress_visible ? text + " …" : text;
			b.disabled = p.is_active === false || !!p.is_progress_visible;
			b.style.background = color(p.color);
			b.style.color = color(p.text_color);
			if (name === "secondary") {
				const after = p.position === "right" || p.position === "bottom";
				row.classList.toggle("column", p.position === "top" || p.position === "bottom");
				b.style.order = after ? 1 : 0;
			}
			row.hidden = buttons.main.hidden && buttons.secondary.hidden;
		};

		const size = () => {
			// A folded window has no size, and its app is not to lay out for none.
			if (frame.clientHeight > 0) send("viewport_changed", { width: frame.clientWidth, height: frame.clientHeight, is_state_stable: true, is_expanded: true });
		};
		const sizes = new ResizeObserver(size);
		sizes.observe(frame);

		let full = false;
		const fullscreen = (want) => {
			if (want === full) {
				if (want) send("fullscreen_failed", { error: "ALREADY_FULLSCREEN" });
				return;
			}
			full = want;
			restyle({ mode: want ? "maximized" : "windowed" });
			send("fullscreen_changed", { is_fullscreen: want });
		};
		view.addEventListener("giochange", () => {
			if (full && view.gioMode === "windowed") {
				full = false;
				send("fullscreen_changed", { is_fullscreen: false });
			}
		});

		// link opens a link of a site at the user's click in the app; the rest
		// is asked of the client, as the browser would not let it open either.
		const link = (value) => {
			let to;
			try { to = new URL(value); } catch { return true; }
			if (!/^https?:$/.test(to.protocol) || telegram(to.hostname) || !navigator.userActivation?.isActive) return false;
			window.open(to.href, "_blank", "noopener,noreferrer");
			return true;
		};

		// popup shows a popup of the app's over its page, one at a time: its
		// Escape and the shade close it with no button.
		const shade = element(box, "div", "mini-shade");
		shade.hidden = true;
		let answer = null;
		const popup = (p) => {
			const buttons = Array.isArray(p.buttons) ? p.buttons.slice(0, 3) : [];
			const text = typeof p.message === "string" ? p.message.trim() : "";
			if (answer || !text || !buttons.length) {
				send("popup_closed", {});
				return;
			}
			const before = document.activeElement;
			answer = (button) => {
				answer = null;
				shade.hidden = true;
				shade.replaceChildren();
				before?.focus?.();
				send("popup_closed", button ? { button_id: String(button.id ?? "") } : {});
			};
			const card = element(shade, "div", "mini-popup");
			card.setAttribute("role", "alertdialog");
			card.setAttribute("aria-modal", "true");
			if (p.title) element(card, "b", "").textContent = String(p.title);
			element(card, "p", "").textContent = text;
			const actions = element(card, "div", "mini-actions");
			for (const b of buttons) {
				const el = element(actions, "button", b?.type === "destructive" ? "destructive" : "");
				el.type = "button";
				el.textContent = { ok: texts.ok, close: texts.close, cancel: texts.cancel }[b?.type] ?? String(b?.text ?? "");
				el.onclick = () => answer?.(b);
			}
			shade.hidden = false;
			actions.lastElementChild.focus();
		};
		shade.addEventListener("click", (e) => { if (e.target === shade) answer?.(null); });
		shade.addEventListener("keydown", (e) => {
			if (e.key !== "Escape") return;
			e.stopPropagation();
			answer?.(null);
		});

		// asked does what is the window's to do, and reports whether it was.
		const asked = (type, data) => {
			switch (type) {
			case "iframe_ready":
				// The app was opened, or opened itself again.
				restyle({ back: false });
				button("main", {});
				button("secondary", {});
				return true;
			case "web_app_ready":
				return true;
			case "web_app_request_viewport":
				size();
				return true;
			case "web_app_setup_main_button":
				button("main", data);
				return true;
			case "web_app_setup_secondary_button":
				button("secondary", data);
				return true;
			case "web_app_setup_back_button":
				restyle({ back: !!data.is_visible });
				return true;
			case "web_app_set_header_color": {
				const surface = color(data.color) || color(colors[data.color_key]);
				if (surface) restyle({ surface, ink: on(surface) });
				return true;
			}
			case "web_app_set_background_color":
				box.style.background = color(data.color);
				return true;
			case "web_app_set_bottom_bar_color":
				row.style.background = color(data.color);
				return true;
			case "web_app_open_popup":
				popup(data);
				return true;
			case "web_app_request_fullscreen":
				fullscreen(true);
				return true;
			case "web_app_exit_fullscreen":
				fullscreen(false);
				return true;
			case "web_app_open_link":
				if (link(data.url)) return true;
				view.gioPerform("fold");
				return false;
			case "web_app_open_tg_link":
			case "web_app_send_prepared_message":
				// The client's window has the answer, under this one.
				view.gioPerform("fold");
				return false;
			}
			return false;
		};

		let timer = 0;
		const listen = (time) => {
			clearTimeout(timer);
			timer = setTimeout(() => {
				wait.hidden = true;
				silent.hidden = false;
			}, time);
		};
		let heard = false;
		const hear = (e) => {
			if (e.source !== frame.contentWindow || typeof e.data !== "string") return;
			let m;
			try { m = JSON.parse(e.data); } catch { return; }
			if (typeof m?.eventType !== "string") return;
			heard = true;
			origin = e.origin;
			clearTimeout(timer);
			wait.hidden = silent.hidden = true;
			// Some SDKs write the data as JSON, as native clients are sent it.
			let data = m.eventData;
			if (typeof data === "string" && data) try { data = JSON.parse(data); } catch {}
			if (!asked(m.eventType, data && typeof data === "object" ? data : {})) {
				told(m.eventType, data === undefined || data === "" ? "" : JSON.stringify(data));
			}
		};
		window.addEventListener("message", hear);
		frame.addEventListener("load", () => {
			wait.hidden = true;
			if (!heard) listen(SILENCE);
		});

		// A click in the app raises its window. The page is not told of the
		// click, only that the frame has the focus now.
		const focus = setInterval(() => {
			if (document.activeElement === frame && !view.gioFocused && view.gioMode !== "minimized") view.gioPerform("raise");
		}, 150);

		let ended = false;
		const end = () => {
			if (ended) return;
			ended = true;
			clearInterval(focus);
			clearTimeout(timer);
			sizes.disconnect();
			window.removeEventListener("message", hear);
			view.gioDispose();
			closed();
		};
		view.addEventListener("gioclose", end);
		view.addEventListener("gioback", () => send("back_button_pressed", null));

		listen(LOAD);
		frame.src = url.href;
		return {
			// send tells the app something, with the data in JSON.
			send(type, data) {
				if (ended) return;
				if (type.startsWith("prepared_message_")) view.gioPerform("raise");
				send(type, data ? JSON.parse(data) : null);
			},
			origin: () => origin,
			close: end,
		};
	};

	globalThis.komarugramMiniApps = { open };
})();
