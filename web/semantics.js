// SPDX-License-Identifier: Unlicense OR MIT

// Screen readers find nothing in a canvas, so the client's controls and
// texts are shown to them as elements of the page: one for each, transparent,
// over its picture on the canvas. The driver of Gio (app/semantics_js.go in
// the fork) sends what changed with a frame and does what is asked back. It
// is built once a button, the first thing in the page, is pressed
// (docs/BUILD_WEB.md, "Screen readers").
(() => {
	"use strict";
	const root = document.getElementById("giowindow");
	const KEY = "komarugram-reader";
	const layers = new Set();
	const element = (parent, tag, cls) => {
		const el = document.createElement(tag);
		el.className = cls;
		parent.append(el);
		return el;
	};

	// "1" is on, "0" is off, or seen and passed by.
	let kept = null;
	try { kept = localStorage.getItem(KEY); } catch {}
	let on = kept === "1";
	const keep = (value) => {
		kept = value;
		try { localStorage.setItem(KEY, value); } catch {}
	};

	const live = document.createElement("div");
	live.className = "gio-unseen";
	live.setAttribute("aria-live", "polite");
	document.body.prepend(live);
	const toggle = document.createElement("button");
	toggle.type = "button";
	toggle.className = "gio-reader gio-unseen";
	document.body.prepend(toggle);
	const label = () => {
		toggle.textContent = root.gioText(on ? "reader_off" : "reader_on");
		toggle.lang = root.gioText("lang");
	};
	toggle.addEventListener("click", () => {
		on = !on;
		keep(on ? "1" : "0");
		label();
		live.replaceChildren();
		for (const l of layers) on ? l.start() : l.stop();
	});
	toggle.addEventListener("blur", () => { if (kept === null) keep("0"); });
	toggle.addEventListener("keydown", (e) => {
		if (e.key !== "Tab") return;
		// From here the client moves the focus itself.
		e.preventDefault();
		e.stopPropagation();
		toggle.blur();
	});
	// The client takes Tab, so nobody would come to the button by it. The
	// first one, once in a browser, offers it.
	window.addEventListener("keydown", (e) => {
		if (kept !== null || !e.isTrusted || e.key !== "Tab" || e.target !== document.body) return;
		e.preventDefault();
		e.stopImmediatePropagation();
		toggle.focus();
	}, true);

	// A reader that explores by touch asks the page what is under the finger,
	// so the elements are there for the pointer until a real one is seen. From
	// then on it goes through them to the canvas. What a reader does in place
	// of a click has no type of pointer.
	const pointed = (e) => {
		if (e.type.startsWith("pointer") && !e.pointerType) return;
		root.classList.add("gio-pointed");
		for (const type of types) window.removeEventListener(type, pointed, true);
	};
	const types = ["pointermove", "pointerdown", "wheel", "dragenter"];
	for (const type of types) window.addEventListener(type, pointed, { capture: true, passive: true });

	const attribute = (el, name, value) => {
		if (value) el.setAttribute(name, value);
		else el.removeAttribute(name);
	};

	class Layer {
		constructor(view, canvas, textarea, act) {
			Object.assign(this, { view, canvas, textarea, act });
			if (on) this.build();
			layers.add(this);
		}

		get on() { return on; }

		build() {
			this.items = new Map();
			this.order = [];
			this.focus = 0;
			this.from = this.opened = 0;
			this.box = document.createElement("div");
			this.box.className = "gio-semantics";
			// The texts are not to be translated on their own: nobody sees them.
			this.box.translate = false;
			this.main = element(this.box, "div", "");
			this.dialog = element(this.box, "div", "");
			this.dialog.setAttribute("role", "dialog");
			this.dialog.tabIndex = -1;
			this.dialog.hidden = true;
			this.canvas.after(this.box);
			this.canvas.setAttribute("aria-hidden", "true");
			this.textarea.tabIndex = -1;
			this.textarea.setAttribute("aria-hidden", "true");

			const key = (e) => Number(e.target.closest("[data-key]")?.dataset.key) || 0;
			this.box.addEventListener("click", (e) => {
				if (key(e)) this.act("click", key(e), null);
			});
			this.box.addEventListener("contextmenu", (e) => {
				e.preventDefault();
				if (key(e)) this.act("menu", key(e), null);
			});
			this.box.addEventListener("focusin", (e) => {
				const k = key(e);
				if (k && k !== this.focus && !this.moving) this.act("focus", k, null);
			});
			this.box.addEventListener("keydown", (e) => {
				const k = key(e);
				// Gio presses what has its focus. What only a reader stands on
				// is clicked.
				if (k && k !== this.focus && (e.key === "Enter" || e.key === " ") && !e.ctrlKey && !e.altKey && !e.metaKey) {
					e.preventDefault();
					if (!e.repeat) this.act("click", k, null);
					return;
				}
				this.act("press", 0, e);
			});
			this.box.addEventListener("keyup", (e) => this.act("release", 0, e));
		}

		drop() {
			this.box?.remove();
			this.box = null;
			this.canvas.removeAttribute("aria-hidden");
			this.textarea.removeAttribute("aria-hidden");
			this.textarea.removeAttribute("aria-label");
			this.textarea.removeAttribute("aria-description");
			this.textarea.removeAttribute("tabindex");
		}

		start() {
			this.build();
			this.act("on", 0, null);
		}

		stop() {
			this.act("off", 0, null);
			this.drop();
		}

		close() {
			layers.delete(this);
			if (this.box) this.drop();
		}

		update(json) {
			if (!this.box) return;
			const p = JSON.parse(json);
			const had = document.activeElement;
			const inside = this.box.contains(had);
			for (const k of p.remove ?? []) {
				this.items.get(k)?.remove();
				this.items.delete(k);
			}
			if (p.remove && !p.order) this.order = this.order.filter((k) => this.items.has(k));
			for (const c of p.set ?? []) this.set(c);
			if (p.order || p.dialog !== this.from) {
				this.order = p.order ?? this.order;
				this.place(p.dialog);
			}
			attribute(this.textarea, "aria-hidden", p.editing ? "" : "true");
			attribute(this.textarea, "aria-label", p.editor);
			// The textarea holds only what is being typed (os_js.go).
			if (p.text !== undefined) attribute(this.textarea, "aria-description", p.text);
			this.follow(p, had, inside);
			if (p.say !== undefined) root.gioAnnounce(root.gioText({ "": "end", " ": "space", "\n": "line" }[p.say]) || p.say);
		}

		set(c) {
			let el = this.items.get(c.k);
			if (!el) {
				el = document.createElement("div");
				el.dataset.key = c.k;
				el.gioRole = c.r;
				const scrolls = c.r === "back" || c.r === "forward";
				if (c.r) el.setAttribute("role", scrolls ? "button" : c.r);
				if (scrolls) el.textContent = root.gioText(c.r === "back" ? "earlier" : "later");
				if (["checkbox", "radio", "switch"].includes(c.r)) el.setAttribute("aria-checked", "false");
				if (c.r) el.tabIndex = -1;
				this.items.set(c.k, el);
			}
			if (c.n !== undefined) {
				// An editor's name is not what is written in it.
				if (el.gioRole === "textbox") attribute(el, "aria-label", c.n);
				else el.textContent = c.n;
			}
			if (c.d !== undefined) {
				if (el.gioRole === "textbox") el.textContent = c.d;
				else attribute(el, "aria-description", c.d);
			}
			if (c.o !== undefined) {
				if (el.hasAttribute("aria-checked")) el.setAttribute("aria-checked", c.o);
				else attribute(el, "aria-current", c.o ? "true" : "");
			}
			if (c.x !== undefined) attribute(el, "aria-disabled", c.x ? "true" : "");
			if (c.c && !el.gioRole) el.tabIndex = -1;
			if (c.b) {
				const [left, top, width, height] = c.b;
				Object.assign(el.style, { left: left + "px", top: top + "px", width: width + "px", height: height + "px" });
			}
		}

		// place puts the elements in order, those from the key start on in the
		// dialog. An element moved loses the focus, and a reader its place, so
		// as few as can be are.
		place(start) {
			this.from = start;
			const at = start ? this.order.indexOf(start) : this.order.length;
			const fill = (parent, keys) => {
				let next = parent.firstChild;
				for (const k of keys) {
					const el = this.items.get(k);
					if (next && el === next.nextSibling) {
						// One left before it: it goes further down, or away.
						const stray = next;
						next = el;
						parent.append(stray);
					}
					if (el === next) next = next.nextSibling;
					else parent.insertBefore(el, next);
				}
			};
			this.moving = true;
			this.dialog.hidden = !start;
			fill(this.main, this.order.slice(0, at));
			fill(this.dialog, this.order.slice(at));
			this.moving = false;
			attribute(this.dialog, "aria-label", start ? this.items.get(start).textContent.slice(0, 100) : "");
		}

		// follow brings the focus of the page to where Gio's has gone.
		follow(p, had, inside) {
			const left = this.items.get(this.focus);
			const moved = p.focus !== this.focus, opened = this.from !== this.opened;
			this.focus = p.focus;
			this.opened = this.from;
			if (!this.view.gioFocused) return;
			let to = null;
			if (moved && p.focus) to = this.items.get(p.focus);
			else if (inside && this.box.contains(had) && !(moved && had === left)) to = had;
			const now = document.activeElement;
			if (!to && this.from && opened && !p.editing && (now === document.body || this.box.contains(now))) to = this.dialog;
			this.moving = true;
			if (to && !to.hidden) {
				if (to !== now) to.focus({ preventScroll: true });
			} else if (this.box.contains(now)) now.blur();
			this.moving = false;
		}
	}

	root.gioSemantics = (view, canvas, textarea, act) => new Layer(view, canvas, textarea, act);
	// gioAnnounce says text without moving a reader from where it is.
	root.gioAnnounce = (text) => {
		if (!on || document.hidden) return;
		element(live, "p", "").textContent = text;
		while (live.childElementCount > 5) live.firstChild.remove();
	};
	root.addEventListener("giotexts", label);
	label();
})();
