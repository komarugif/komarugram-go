// SPDX-License-Identifier: Unlicense OR MIT

// Gio owns each canvas and its input element. The page owns the frames,
// stacking and geometry in CSS pixels. Never reparent a live canvas.
(() => {
	"use strict";
	const root = document.getElementById("giowindow");
	const windows = [];
	let active;
	let animate = false;
	const blurs = ["", "-webkit-"].some(p => CSS.supports(p + "backdrop-filter", "blur(1px)"));

	// The messenger resolves automatic theme, power saving and the
	// individual dialog switch. Apply changes to folded windows too.
	root.gioPreferences = (dark, motion) => {
		root.dataset.theme = dark ? "dark" : "light";
		animate = motion;
		if (!animate) {
			for (const w of windows) {
				w.enter = false;
				w.frame.style.opacity = "";
				w.opening?.cancel();
			}
			for (const el of root.querySelectorAll(".gio-leaving")) el.remove();
		}
	};
	// The words of the page: the browser's language until the client tells
	// its own (page_windows_js.go).
	let texts = /^ru\b/i.test(navigator.language) ? {
		lang: "ru", back: "Назад", fold: "Свернуть в заголовок", restore: "Восстановить", maximize: "Развернуть", close: "Закрыть",
		reader_on: "Включить поддержку программ чтения с экрана", reader_off: "Выключить поддержку программ чтения с экрана",
		earlier: "Прокрутить назад", later: "Прокрутить дальше", space: "пробел", line: "новая строка", end: "конец текста",
	} : /^uk\b/i.test(navigator.language) ? {
		lang: "uk", back: "Назад", fold: "Згорнути в заголовок", restore: "Відновити", maximize: "Розгорнути", close: "Закрити",
		reader_on: "Увімкнути підтримку програм читання з екрана", reader_off: "Вимкнути підтримку програм читання з екрана",
		earlier: "Прокрутити назад", later: "Прокрутити далі", space: "пробіл", line: "новий рядок", end: "кінець тексту",
	} : {
		lang: "en", back: "Back", fold: "Fold into the title bar", restore: "Restore", maximize: "Maximize", close: "Close",
		reader_on: "Turn on screen reader support", reader_off: "Turn off screen reader support",
		earlier: "Scroll back", later: "Scroll further", space: "space", line: "new line", end: "end of text",
	};
	root.gioText = name => texts[name] ?? "";
	root.gioTexts = next => {
		texts = { ...texts, ...next };
		document.documentElement.lang = texts.lang;
		for (const w of windows) w.relabel();
		root.dispatchEvent(new Event("giotexts"));
	};
	const clamp = (n, low, high) => Math.min(high, Math.max(low, n));
	const element = (parent, tag, cls) => {
		const el = document.createElement(tag);
		el.className = cls;
		parent.append(el);
		return el;
	};

	function restack() {
		for (const [i, w] of windows.entries()) {
			w.frame.style.zIndex = w.primary ? 0 : i + (w.topMost ? windows.length : 0);
		}
	}

	function activate(win) {
		if (win === active) return;
		active = win;
		// The keys go to a page in another window until it loses the focus.
		const focused = document.activeElement;
		if (focused?.tagName === "IFRAME" && !win?.frame.contains(focused)) focused.blur();
		if (win && !win.primary) {
			windows.splice(windows.indexOf(win), 1);
			windows.push(win);
		}
		restack();
		for (const w of windows) {
			w.frame.classList.toggle("active", w === active);
			w.update();
		}
	}

	class Frame {
		constructor() {
			this.primary = !windows.length;
			this.frame = element(root, "div", this.primary ? "gio-main" : "gio-frame");
			// Gio can create the window during a frame and spend a long time
			// drawing its first canvas before the next animation callback.
			this.enter = !this.primary && animate;
			if (this.enter) this.frame.style.opacity = "0";
			if (!this.primary) this.decorate();
			const view = this.view = element(this.frame, "div", "gio-view");
			view.gioPrimary = this.primary;
			view.gioMode = "windowed";
			view.gioFocused = false;
			view.gioBlurs = blurs;
			view.gioConfigure = opts => this.configure(opts);
			view.gioPerform = action => this.perform(action);
			view.gioDispose = () => this.dispose();
			this.frame.addEventListener("pointerdown", e => {
				activate(this);
				if (!this.frame.contains(document.activeElement)) document.activeElement?.blur();
				if (e.target.tagName === "CANVAS") {
					this.press = e;
					if (e.pointerType === "mouse") e.target.setPointerCapture(e.pointerId);
				}
			}, true);

			this.frame.addEventListener("focusin", () => activate(this));
			this.frame.addEventListener("pointermove", e => this.drag(e));
			for (const type of ["pointerup", "pointercancel", "lostpointercapture"]) {
				this.frame.addEventListener(type, e => {
					if (this.press?.pointerId === e.pointerId) this.press = null;
					if (this.gesture?.id === e.pointerId) {
						this.gesture = null;
						root.classList.remove("gio-gesture");
					}
				});
			}
			windows.push(this);
			activate(this);
		}

		decorate() {
			this.frame.setAttribute("role", "dialog");
			const bar = this.bar = element(this.frame, "div", "gio-bar");
			// Only what a window holds of others' pages asks for it (miniapp.js).
			const back = this.back = element(bar, "button", "gio-back");
			back.type = "button";
			back.hidden = true;
			back.addEventListener("click", () => this.view.dispatchEvent(new Event("gioback")));
			const caption = this.caption = element(bar, "span", "gio-caption");
			const button = (name, action) => {
				const b = element(bar, "button", "gio-" + name);
				b.type = "button";
				b.addEventListener("click", action);
				return b;
			};
			this.fold = button("fold", () => {
				this.setMode(this.folded ? this.beforeFold : "minimized");
			});
			const toggle = () => this.setMode(this.expanded ? "windowed" : "maximized");
			this.zoom = button("zoom", toggle);
			this.quit = button("close", () => this.view.dispatchEvent(new Event("gioclose")));
			bar.addEventListener("dblclick", e => {
				if (!e.target.closest("button")) this.folded ? this.setMode(this.beforeFold) : toggle();
			});
			bar.addEventListener("pointerdown", e => {
				if (e.target === bar || e.target === caption) this.begin(e, "move");
			});
			for (const edge of ["n", "s", "e", "w", "ne", "se", "sw", "nw"]) {
				const handle = element(this.frame, "div", "gio-edge " + edge);
				handle.addEventListener("pointerdown", e => this.begin(e, edge));
			}
		}

		relabel() {
			if (this.primary) return;
			const names = [[this.back, "back"], [this.fold, this.folded ? "restore" : "fold"],
				[this.zoom, this.expanded ? "restore" : "maximize"], [this.quit, "close"]];
			for (const [b, name] of names) {
				b.title = texts[name];
				b.setAttribute("aria-label", b.title);
			}
		}

		get folded() { return this.view.gioMode === "minimized"; }
		get expanded() { return ["maximized", "fullscreen"].includes(this.view.gioMode); }

		configure(opts) {
			if (this.primary) return;
			this.options = opts;
			this.caption.textContent = opts.title;
			this.frame.setAttribute("aria-label", opts.title);
			this.topMost = opts.topMost;
			this.back.hidden = !opts.back;
			for (const name of ["surface", "ink"]) {
				if (opts[name]) this.frame.style.setProperty("--" + name, opts[name]);
				else this.frame.style.removeProperty("--" + name);
			}
			// What lies behind shows where the canvas is clear, blurred or not.
			this.frame.classList.toggle("clear", !!opts.transparent);
			this.frame.classList.toggle("blurred", !!(opts.transparent && opts.blur));
			if (opts.width) {
				this.width = opts.width;
				this.height = opts.height;
			}
			if (this.x === undefined) this.center();
			this.setMode(opts.mode);
			restack();
		}

		center() {
			this.x = Math.round((root.clientWidth - this.width) / 2);
			this.y = Math.round((root.clientHeight - this.height - this.bar.offsetHeight) / 2);
		}

		setMode(mode) {
			if (mode === "minimized" && !this.folded) this.beforeFold = this.view.gioMode;
			this.view.gioMode = mode;
			this.frame.classList.toggle("folded", this.folded);
			this.frame.classList.toggle("expanded", this.expanded);
			this.relabel();
			this.layout();
		}

		perform(action) {
			if (action === "raise") {
				if (this.folded) this.setMode(this.beforeFold);
				activate(this);
			} else if (!this.primary && action === "fold") {
				// Out of the way of what is asked in another window.
				if (!this.folded) this.setMode("minimized");
				if (this.frame.contains(document.activeElement)) document.activeElement.blur();
				if (active === this) this.next();
			} else if (!this.primary && action === "center") {
				this.center();
				this.layout();
			} else if (!this.primary && action === "move" && this.press) {
				this.begin(this.press, "move");
			}
		}

		begin(e, edge) {
			if (e.button !== 0 || this.expanded || this.gesture) return;
			if (!e.buttons || (e === this.press && !e.target.hasPointerCapture(e.pointerId))) return;
			e.preventDefault();
			e.target.setPointerCapture(e.pointerId);
			root.classList.add("gio-gesture");
			this.gesture = { edge, id: e.pointerId, x: e.clientX, y: e.clientY,
				left: this.x, top: this.y, width: this.frame.offsetWidth, height: this.view.offsetHeight };
		}

		drag(e) {
			const g = this.gesture;
			if (!g || g.id !== e.pointerId) return;
			const dx = e.clientX - g.x, dy = e.clientY - g.y;
			if (g.edge === "move") {
				this.x = g.left + dx;
				this.y = g.top + dy;
			} else {
				const west = g.edge.includes("w"), north = g.edge.includes("n");
				const { minW, minH, maxW, maxH } = this.limits();
				if (west || g.edge.includes("e")) {
					this.width = clamp(g.width + (west ? -dx : dx), minW,
						Math.min(maxW, west ? g.left + g.width : root.clientWidth - g.left));
					if (west) this.x = g.left + g.width - this.width;
				}
				if (north || g.edge.includes("s")) {
					this.height = clamp(g.height + (north ? -dy : dy), minH,
						Math.min(maxH, north ? g.top + g.height : root.clientHeight - this.bar.offsetHeight - g.top));
					if (north) this.y = g.top + g.height - this.height;
				}
			}
			this.layout();
		}

		limits() {
			const o = this.options;
			return {
				minW: Math.max(220, o.minWidth), minH: Math.max(96, o.minHeight),
				maxW: Math.min(root.clientWidth, o.maxWidth || Infinity),
				maxH: Math.max(1, Math.min(root.clientHeight - this.bar.offsetHeight, o.maxHeight || Infinity)),
			};
		}

		layout() {
			if (!this.primary) {
				const { minW, minH, maxW, maxH } = this.limits();
				const w = this.expanded ? root.clientWidth : clamp(this.width, minW, maxW);
				const h = this.folded ? 0 : this.expanded ? root.clientHeight - this.bar.offsetHeight : clamp(this.height, minH, maxH);
				if (!this.expanded) {
					this.x = clamp(this.x, 0, root.clientWidth - w);
					this.y = clamp(this.y, 0, Math.max(0, root.clientHeight - this.bar.offsetHeight - h));
				}
				Object.assign(this.frame.style, {
					left: (this.expanded ? 0 : this.x) + "px", top: (this.expanded ? 0 : this.y) + "px",
					width: w + "px", height: (h + this.bar.offsetHeight) + "px",
				});
			}
			this.update();
		}

		update() {
			this.view.gioFocused = this === active && !this.folded && document.hasFocus();
			// Do not re-enter Go while Configure or Perform is on the stack.
			if (this.pending) return;
			const tell = () => {
				this.pending = null;
				// A page in a window is given the focus by a click before the
				// window is active: miniapp.js sees it, and raises the window.
				const focused = document.activeElement;
				if (this === active && root.contains(focused) && focused.tagName !== "IFRAME" &&
					!this.frame.contains(focused)) focused.blur();
				this.view.dispatchEvent(new Event("giochange"));
				if (this.enter) {
					this.enter = false;
					this.frame.style.opacity = "";
					if (!this.folded && this.frame.isConnected) {
						this.opening = this.frame.animate([
							{ opacity: 0, transform: "scale(.9)" },
							{ opacity: 1, transform: "none" },
						], { duration: 250, fill: "backwards", easing: "cubic-bezier(0,0,0,1)" });
					}
				}
			};
			// A hidden page gets no animation frames.
			if (document.hidden) {
				const timer = setTimeout(tell);
				this.pending = () => clearTimeout(timer);
			} else {
				const frame = requestAnimationFrame(tell);
				this.pending = () => cancelAnimationFrame(frame);
			}
		}

		// Gio removes its canvas as soon as dispose returns. Animate an
		// inert copy of the last frame so the Go window can close at once.
		leave() {
			const copy = this.frame.cloneNode(false);
			copy.classList.add("gio-leaving");
			copy.inert = true;
			copy.append(this.bar.cloneNode(true));
			const canvas = this.view.querySelector("canvas");
			if (!this.folded && canvas?.width && canvas.height) {
				const image = element(element(copy, "div", "gio-view"), "canvas", "");
				image.width = canvas.width;
				image.height = canvas.height;
				// A lost WebGL context must never prevent window teardown.
				try {
					const context = image.getContext("2d");
					context?.drawImage(canvas, 0, 0);
					this.fillHoles(context, canvas);
				} catch {
					return;
				}
			}
			const style = getComputedStyle(this.frame);
			const start = { opacity: style.opacity, transform: style.transform };
			root.append(copy);
			const exit = copy.animate([start, { opacity: 0, transform: "scale(.9)" }],
				{ duration: 150, easing: "cubic-bezier(.4,0,1,1)", fill: "forwards" });
			exit.onfinish = exit.oncancel = () => copy.remove();
		}

		// fillHoles draws the videos under the canvas where it is clear for
		// them: what is behind the window would show there.
		fillHoles(context, canvas) {
			const at = canvas.getBoundingClientRect(), scale = canvas.width / at.width;
			context.globalCompositeOperation = "destination-over";
			for (const video of this.view.querySelectorAll(".gio-under > video")) {
				const r = video.getBoundingClientRect();
				if (video.readyState < 2 || getComputedStyle(video).visibility === "hidden") continue;
				context.drawImage(video, (r.left - at.left) * scale, (r.top - at.top) * scale, r.width * scale, r.height * scale);
			}
		}

		dispose() {
			this.pending?.();
			if (!this.primary && animate && !this.enter) this.leave();
			this.opening?.cancel();
			windows.splice(windows.indexOf(this), 1);
			this.frame.remove();
			if (this.gesture) root.classList.remove("gio-gesture");
			if (active === this) this.next();
		}

		next() {
			activate(windows.slice().reverse().find(w => !w.folded));
		}
	}

	root.gioCreateWindow = () => new Frame().view;
	// The windows take the files dropped on them (Gio's drop_js.go). Dropped
	// anywhere else, a file, a link or a text would open in place of the client.
	for (const type of ["dragenter", "dragover", "drop"]) {
		window.addEventListener(type, e => {
			if (e.defaultPrevented) return;
			e.preventDefault();
			if (e.dataTransfer) e.dataTransfer.dropEffect = "none";
		});
	}
	window.addEventListener("resize", () => windows.forEach(w => w.layout()));
	for (const type of ["focus", "blur"]) window.addEventListener(type, () => active?.update());
	// A tab left loses the focus and is hidden before the next frame: the
	// client would take itself for the window in use until the tab is shown
	// again, and tell of no message in the chat it shows.
	document.addEventListener("visibilitychange", () => {
		for (const w of windows) {
			if (!w.pending) continue;
			w.pending();
			w.pending = null;
			w.update();
		}
		active?.update();
	});
})();
