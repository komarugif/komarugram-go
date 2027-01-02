// SPDX-License-Identifier: Unlicense OR MIT

// Starts the client: downloads messenger.wasm with a progress bar, runs it
// with Go's wasm_exec.js over the page's file system (memfs.js), with what
// the client keeps on the browser's disk (store.js), and shows why when it
// cannot. offline.js keeps the page's own files, and changes them to a newer
// build's before the client starts. The page's own errors are drawn outside the
// canvas, which shows nothing until the client draws its first frame.
(() => {
	"use strict";

	const statusBox = document.getElementById("status");
	const statusText = document.getElementById("status-text");
	const progress = document.getElementById("status-progress");
	const detail = document.getElementById("status-detail");
	const action = document.getElementById("status-action");
	const note = document.getElementById("status-note");

	// These words are needed before the WebAssembly catalog is available.
	const ru = {
		missing: "Этот браузер не может запустить KomaruGram: нет ",
		noDisk: "Браузер не даёт KomaruGram хранить данные на диске.",
		memory: "Так бывает в приватном окне, в старом браузере и на странице, открытой не по HTTPS. Клиент будет работать, но вход, история и черновики пропадут, когда вкладка закроется или обновится.",
		continue: "Продолжить",
		loading: "Загрузка KomaruGram…",
		busy: "KomaruGram уже открыт в другой вкладке.",
		otherTab: "Данные одного клиента не могут меняться из двух вкладок сразу. Закройте ту вкладку и попробуйте снова.",
		retry: "Попробовать снова",
		newer: "Данные клиента сохранены более новой версией KomaruGram. Обновите страницу или вернитесь к той версии.",
		full: "На диске нет места для данных KomaruGram.",
		readFailed: "Не удалось прочитать данные KomaruGram в этом браузере.",
		protect: "Клиент не запущен, чтобы не начать с пустого места поверх ваших данных.",
		corrupt: "Попробуйте обновить страницу. Если не помогает, данные можно стереть: аккаунты придётся добавить заново, а прежние сеансы завершить с другого устройства.",
		erase: "Стереть данные",
		confirm: "Стереть вход, настройки и историю KomaruGram в этом браузере?",
		demo: "Экспериментальная версия для браузера: ",
		diskNotice: "вход, история и настройки хранятся в этом браузере и пропадут, если очистить данные сайта.",
		memoryNotice: "вход, история и черновики живут только в памяти этой вкладки и пропадут при её закрытии или перезагрузке.",
		logOut: " Чтобы завершить сеанс на стороне Telegram, выйдите из аккаунта в настройках.",
		starting: "Запуск…",
		closed: "KomaruGram закрыт. Обновите страницу, чтобы открыть его снова.",
		wasmError: "Ошибка при выполнении WebAssembly.",
		failed: "KomaruGram завершился с ошибкой (",
		startError: "Не удалось запустить KomaruGram.",
		updating: "Загрузка новой версии KomaruGram…",
		updateNote: "Она откроется сама. Если не ждать, она загрузится в фоне и откроется в следующий раз.",
		oldVersion: "Открыть прежнюю версию",
		experimental: "Экспериментальная версия для браузера.",
		download: "Скачать crash.log",
		report: "Отчёт хранится только в этой вкладке. В нём могут быть личные данные. Проверьте файл перед отправкой.",
	};
	const uk = {
		missing: "Цей браузер не може запустити KomaruGram. Не підтримується ",
		noDisk: "Браузер не дозволяє KomaruGram зберігати дані на диску.",
		memory: "Таке трапляється в приватному вікні, у старому браузері або на сторінці без HTTPS. Клієнт працюватиме, але дані входу, історія й чернетки зникнуть після закриття або оновлення вкладки.",
		continue: "Продовжити",
		loading: "Завантаження KomaruGram…",
		busy: "KomaruGram уже відкрито в іншій вкладці.",
		otherTab: "Не можна змінювати дані одного клієнта одночасно з двох вкладок. Закрийте іншу вкладку та спробуйте ще раз.",
		retry: "Спробувати ще раз",
		newer: "Дані клієнта збережено новішою версією KomaruGram. Оновіть сторінку або поверніться до тієї версії.",
		full: "На диску немає місця для даних KomaruGram.",
		readFailed: "Не вдалося прочитати дані KomaruGram у цьому браузері.",
		protect: "Запуск зупинено, щоб не перезаписати ваші дані порожніми.",
		corrupt: "Спробуйте оновити сторінку. Якщо це не допоможе, дані можна стерти. Акаунти доведеться додати знову, а попередні сеанси завершити з іншого пристрою.",
		erase: "Стерти дані",
		confirm: "Стерти дані входу, налаштування й історію KomaruGram у цьому браузері?",
		demo: "Експериментальна версія для браузера: ",
		diskNotice: "дані входу, історія й налаштування зберігаються в цьому браузері та зникнуть, якщо очистити дані сайту.",
		memoryNotice: "дані входу, історія й чернетки зберігаються лише в пам’яті цієї вкладки та зникнуть після її закриття або оновлення.",
		logOut: " Щоб завершити сеанс на сервері Telegram, вийдіть з акаунта в налаштуваннях.",
		starting: "Запуск…",
		closed: "KomaruGram закрито. Оновіть сторінку, щоб відкрити його знову.",
		wasmError: "Помилка під час виконання WebAssembly.",
		failed: "KomaruGram завершив роботу з помилкою (",
		startError: "Не вдалося запустити KomaruGram.",
		updating: "Завантаження нової версії KomaruGram…",
		updateNote: "Нова версія відкриється автоматично. Якщо не чекати, вона завантажиться у фоновому режимі й відкриється наступного разу.",
		oldVersion: "Відкрити попередню версію",
		experimental: "Експериментальна версія для браузера.",
		download: "Завантажити crash.log",
		report: "Звіт зберігається лише в цій вкладці й може містити особисті дані. Перевірте файл перед надсиланням.",
	};
	const root = document.getElementById("giowindow");
	let words = /^uk\b/i.test(navigator.language) ? uk : ru;
	if (words === uk) document.documentElement.lang = "uk";
	statusText.textContent = words.loading;
	note.textContent = words.experimental;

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
	const offline = komarugramOffline;
	const query = new URLSearchParams(location.search);
	for (const [name, value] of query) {
		// The page past its service worker (offline.js), not the client's.
		if (name === "no-worker") continue;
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
		show(words.missing + missing.join(", ") + ".");
		return;
	}

	const showProgress = (done, total) => {
		progress.max = total;
		progress.value = Math.min(done, total);
	};

	// The download, counted as it comes, for the progress bar.
	const fetchCounted = async (url) => {
		const response = await fetch(url);
		if (!response.ok) throw new Error(url + ": " + response.status + " " + response.statusText);
		const total = Number(response.headers.get("X-Uncompressed-Length") || response.headers.get("Content-Length")) || 0;
		if (!response.body || total === 0) return response;
		let loaded = 0;
		const counted = response.body.pipeThrough(new TransformStream({
			transform(chunk, controller) {
				loaded += chunk.byteLength;
				showProgress(loaded, total);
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

	// compile downloads and compiles the client. offline.js has it from the
	// browser's disk, or keeps it there; without that it is only downloaded.
	const compile = async (go) => {
		const kept = await offline.client(showProgress);
		if (kept) try {
			return await WebAssembly.instantiateStreaming(kept, go.importObject);
		} catch (err) {
			// The server has got a new build since the page was loaded: the
			// page is loaded again, once, for all of its files to be of one.
			if (!offline.isMismatched()) throw err;
			console.warn("komarugram: " + err);
			if (offline.reload()) return new Promise(() => {});
		}
		return WebAssembly.instantiateStreaming(fetchCounted("messenger.wasm"), go.importObject);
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
				show(words.noDisk);
				note.textContent = words.memory;
				await new Promise((go) => offer(words.continue, false, go));
				action.hidden = true;
				show(words.loading);
				return "memory";
			case "EBUSY":
				show(words.busy);
				note.textContent = words.otherTab;
				offer(words.retry, false, () => location.reload());
				return "";
			case "EVERSION":
				show(words.newer);
				return "";
			case "ENOSPC":
				show(words.full);
				offer(words.retry, false, () => location.reload());
				return "";
			}
			show(words.readFailed, err.message);
			if (err.code !== "ECORRUPT") {
				note.textContent = words.protect;
				offer(words.retry, false, () => location.reload());
				return "";
			}
			note.textContent = words.corrupt;
			offer(words.erase, true, () => {
				if (!confirm(words.confirm)) return;
				action.hidden = detail.hidden = true;
				show(words.loading);
				run(true);
			});
			return "";
		}
	};

	const start = async (erase) => {
		const store = await openStore(erase);
		if (!store) return;
		const storageNotice = () => {
			note.textContent = words.demo + (store === "disk" ? words.diskNotice : words.memoryNotice) + words.logOut;
		};
		storageNotice();
		// The page appears again on exit, possibly in a different language.
		root.addEventListener("giotexts", () => {
			words = root.gioText("lang") === "uk" ? uk : ru;
			storageNotice();
		});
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
		const { instance } = await compile(go);
		statusText.textContent = words.starting;
		progress.removeAttribute("value");
		// The canvas is drawn on from here; the status goes once it is there.
		const watch = new MutationObserver(() => {
			if (document.querySelector("#giowindow canvas")) {
				statusBox.hidden = true;
				watch.disconnect();
				offline.start();
			}
		});
		watch.observe(root, { childList: true, subtree: true });
		// In memory alone the session, the history and the drafts go with the
		// page, and the authorization stays on Telegram's side until logged
		// out: leaving or reloading asks first. A property, not a listener,
		// so that a test driving the page can take it off.
		if (store === "memory") window.onbeforeunload = (event) => {
			event.preventDefault();
			return "";
		};
		komarugramBackground.keepTimers(go);
		await runClient(go, instance, (code, report) => {
			watch.disconnect();
			komarugramBackground.unread(0);
			window.onbeforeunload = null;
			root.hidden = true;
			if (code === 0) {
				show(words.closed);
				return;
			}
			show(code === null ? words.wasmError : words.failed + code + ").");
			document.getElementById("download").textContent = words.download;
			document.querySelector("#crash p").textContent = words.report;
			document.getElementById("download").href = URL.createObjectURL(report);
			document.getElementById("crash").hidden = false;
		});
	};
	const run = (erase) => start(erase).catch((err) => {
		console.error(err);
		show(words.startError, String(err && err.stack || err));
	});

	// A newer build is taken before the client starts, never under a client
	// in use. The user need not wait for its download.
	const updating = (done, total, skip) => {
		show(words.updating);
		progress.hidden = false;
		showProgress(done, total);
		note.textContent = words.updateNote;
		offer(words.oldVersion, false, skip);
	};
	(async () => {
		if (query.has("no-worker")) await offline.remove();
		else if (await offline.update(updating)) return;
		if (!action.hidden) {
			action.hidden = true;
			show(words.loading);
			note.textContent = words.experimental;
		}
		progress.hidden = false;
		progress.removeAttribute("value");
		run(false);
	})();
})();
