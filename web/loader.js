// SPDX-License-Identifier: Unlicense OR MIT

// Starts the client: downloads messenger.wasm with a progress bar, runs it
// with Go's wasm_exec.js over the page's file system (memfs.js), with what
// the client keeps on the browser's disk (store.js), and shows why when it
// cannot. The page's own errors are drawn outside the
// canvas, which shows nothing until the client draws its first frame.
(() => {
	"use strict";

	const statusBox = document.getElementById("status");
	const statusText = document.getElementById("status-text");
	const progress = document.getElementById("status-progress");
	const detail = document.getElementById("status-detail");
	const action = document.getElementById("status-action");
	const note = document.getElementById("status-note");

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

	const offer = (text, danger, act) => {
		action.textContent = text;
		action.className = danger ? "danger" : "";
		action.hidden = false;
		action.onclick = act;
	};

	// openStore mounts the disk where the client keeps its files, and tells
	// what became of it: "disk"; "memory" where the browser gives none, and
	// the user goes on without, as the demo always does; or "" when the client
	// must not start: over a store it cannot read or that is another tab's, it
	// would look as if the accounts were gone.
	const openStore = async (erase) => {
		if (args.some((arg) => arg.startsWith("-demo"))) return "memory";
		try {
			fs.mount("/home/web", await komarugramStore.open({ erase }));
			return "disk";
		} catch (err) {
			console.warn("komarugram: no storage: " + err);
			switch (err.code) {
			case "ENOSYS":
				show("Браузер не даёт KomaruGram хранить данные на диске.");
				note.textContent = "Так бывает в приватном окне, в старом браузере и на странице, открытой не по HTTPS. Клиент будет работать, но вход, история и черновики пропадут, когда вкладка закроется или обновится.";
				await new Promise((go) => offer("Продолжить", false, go));
				action.hidden = true;
				show("Загрузка KomaruGram…");
				return "memory";
			case "EBUSY":
				show("KomaruGram уже открыт в другой вкладке.");
				note.textContent = "Данные одного клиента не могут меняться из двух вкладок сразу. Закройте ту вкладку и попробуйте снова.";
				offer("Попробовать снова", false, () => location.reload());
				return "";
			case "EVERSION":
				show("Данные клиента сохранены более новой версией KomaruGram. Обновите страницу или вернитесь к той версии.");
				return "";
			case "ENOSPC":
				show("На диске нет места для данных KomaruGram.");
				offer("Попробовать снова", false, () => location.reload());
				return "";
			}
			show("Не удалось прочитать данные KomaruGram в этом браузере.", err.message);
			if (err.code !== "ECORRUPT") {
				note.textContent = "Клиент не запущен, чтобы не начать с пустого места поверх ваших данных.";
				offer("Попробовать снова", false, () => location.reload());
				return "";
			}
			note.textContent = "Попробуйте обновить страницу. Если не помогает, данные можно стереть: аккаунты придётся добавить заново, а прежние сеансы завершить с другого устройства.";
			offer("Стереть данные", true, () => {
				if (!confirm("Стереть вход, настройки и историю KomaruGram в этом браузере?")) return;
				action.hidden = detail.hidden = true;
				show("Загрузка KomaruGram…");
				run(true);
			});
			return "";
		}
	};

	const start = async (erase) => {
		const store = await openStore(erase);
		if (!store) return;
		note.textContent = "Экспериментальная версия для браузера: " + (store === "disk"
			? "вход, история и настройки хранятся в этом браузере и пропадут, если очистить данные сайта."
			: "вход, история и черновики живут только в памяти этой вкладки и пропадут при её закрытии или перезагрузке.")
			+ " Чтобы завершить сеанс на стороне Telegram, выйдите из аккаунта в настройках.";
		progress.hidden = false;
		const go = new Go();
		go.argv = ["messenger", ...args];
		go.env = {
			HOME: "/home/web",
			TMPDIR: "/tmp",
			KOMARUGRAM_STORE: store,
			LANG: (navigator.language || "en").replace("-", "_") + ".UTF-8",
		};
		await new Promise((done) => fs.mkdir("/tmp", 0o777, done));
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
		// In memory alone the session, the history and the drafts go with the
		// page, and the authorization stays on Telegram's side until logged
		// out: leaving or reloading asks first. A property, not a listener,
		// so that a test driving the page can take it off.
		if (store === "memory") window.onbeforeunload = (event) => {
			event.preventDefault();
			return "";
		};
		await runClient(go, instance, (code, report) => {
			watch.disconnect();
			window.onbeforeunload = null;
			document.getElementById("giowindow").hidden = true;
			if (code === 0) {
				show("KomaruGram закрыт. Обновите страницу, чтобы открыть его снова.");
				return;
			}
			show(code === null ? "Ошибка при выполнении WebAssembly." : "KomaruGram завершился с ошибкой (" + code + ").");
			document.getElementById("download").href = URL.createObjectURL(report);
			document.getElementById("crash").hidden = false;
		});
	};
	const run = (erase) => start(erase).catch((err) => {
		console.error(err);
		show("Не удалось запустить KomaruGram.", String(err && err.stack || err));
	});
	run(false);
})();
