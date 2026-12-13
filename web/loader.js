// SPDX-License-Identifier: Unlicense OR MIT

// Starts the client: downloads messenger.wasm with a progress bar, runs it
// with Go's wasm_exec.js over the file system in memory (memfs.js), and
// shows why when it cannot. The page's own errors are drawn outside the
// canvas, which shows nothing until the client draws its first frame.
(() => {
	"use strict";

	const statusBox = document.getElementById("status");
	const statusText = document.getElementById("status-text");
	const progress = document.getElementById("status-progress");
	const detail = document.getElementById("status-detail");

	const show = (text, more) => {
		statusBox.hidden = false;
		statusText.textContent = text;
		progress.hidden = true;
		if (more) {
			detail.hidden = false;
			detail.textContent = more;
		}
	};

	// The flags a link may set: the demo's. Others (a proxy, say) would let
	// a link someone sends change where the client connects.
	const allowed = new Set(["demo", "demo-quiet", "demo-open", "demo-chats", "demo-signin", "demo-panic", "demo-notify"]);
	const args = [];
	for (const [name, value] of new URLSearchParams(location.search)) {
		if (!allowed.has(name)) {
			console.warn("komarugram: ignored the parameter", name);
			continue;
		}
		args.push(value === "" ? "-" + name : "-" + name + "=" + value);
	}

	const missing = [];
	if (typeof WebAssembly !== "object") missing.push("WebAssembly");
	const probe = document.createElement("canvas");
	if (!probe.getContext("webgl2") && !probe.getContext("webgl")) missing.push("WebGL");
	if (missing.length > 0) {
		show("Этот браузер не может запустить KomaruGram: нет " + missing.join(", ") + ".");
		return;
	}

	// The download, counted as it comes, for the progress bar.
	const fetchCounted = async (url) => {
		const response = await fetch(url);
		if (!response.ok) throw new Error(url + ": " + response.status + " " + response.statusText);
		const total = Number(response.headers.get("X-Uncompressed-Length") || response.headers.get("Content-Length")) || 0;
		if (!response.body || total === 0) return response;
		progress.max = total;
		let loaded = 0;
		const counted = response.body.pipeThrough(new TransformStream({
			transform(chunk, controller) {
				loaded += chunk.byteLength;
				progress.value = Math.min(loaded, total);
				controller.enqueue(chunk);
			},
		}));
		return new Response(counted, { headers: { "Content-Type": "application/wasm" } });
	};

	// The server that serves the page may fetch for it what other sites
	// refuse a page of another origin: the badges' lists. It says which
	// addresses at relay/ (cmd/web-build), and the client's fetches of them
	// go there instead. A server without a relay answers with no list, and
	// the client goes without them, as it would offline.
	const relayFetches = async () => {
		let prefixes = [];
		try {
			const response = await fetch("relay/", { cache: "no-store" });
			if (response.ok && (response.headers.get("Content-Type") || "").startsWith("application/json")) {
				prefixes = (await response.json()).prefixes || [];
			}
		} catch (err) {
			console.warn("komarugram: no relay", err);
		}
		prefixes = prefixes.filter((p) => typeof p === "string" && p.startsWith("https://"));
		if (prefixes.length === 0) return;
		const relayBase = new URL("relay/https/", location.href).href;
		const original = window.fetch.bind(window);
		window.fetch = (input, init) => {
			if (typeof input === "string" && prefixes.some((p) => input === p || input.startsWith(p.endsWith("/") ? p : p + "?"))) {
				input = relayBase + input.slice("https://".length);
			}
			return original(input, init);
		};
	};

	const start = async () => {
		await relayFetches();
		const go = new Go();
		go.argv = ["messenger", ...args];
		go.env = {
			HOME: "/home/web",
			LANG: (navigator.language || "en").replace("-", "_") + ".UTF-8",
		};
		go.exit = (code) => {
			show(code === 0 ? "KomaruGram закрыт. Обновите страницу, чтобы открыть его снова." : "KomaruGram завершился с ошибкой (" + code + "). Подробности в консоли браузера.");
		};
		const { instance } = await WebAssembly.instantiateStreaming(fetchCounted("messenger.wasm"), go.importObject);
		statusText.textContent = "Запуск…";
		progress.removeAttribute("value");
		// The canvas is drawn on from here; the status goes once it is there.
		const watch = new MutationObserver(() => {
			if (document.querySelector("#giowindow canvas")) {
				statusBox.hidden = true;
				watch.disconnect();
			}
		});
		watch.observe(document.getElementById("giowindow"), { childList: true, subtree: true });
		// The session, the history and the drafts are in the page's memory
		// alone, and the authorization stays on Telegram's side until logged
		// out: leaving or reloading asks first. A property, not a listener,
		// so that a test driving the page can take it off.
		window.onbeforeunload = (event) => {
			event.preventDefault();
			return "";
		};
		await go.run(instance);
		window.onbeforeunload = null;
	};
	start().catch((err) => {
		console.error(err);
		show("Не удалось запустить KomaruGram.", String(err && err.stack || err));
	});
})();
