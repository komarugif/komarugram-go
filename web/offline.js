// SPDX-License-Identifier: Unlicense OR MIT

// Keeps the page's own files in the browser, so that it opens with no
// network. The page (loader.js) and the service worker (stream.js) share it.
//
// What is kept is a cache for each build, named by the build's id. files.js,
// which cmd/web-build writes last, has the id and the digest of every file;
// nothing is kept that does not match, so a cache never mixes two builds.
// files.js itself goes into the cache last: a cache without it is not whole,
// and is not used. The client's WebAssembly is kept compressed, as
// messenger.wasm.gz, and once (docs/BUILD_WEB.md, "Without a network").
globalThis.komarugramOffline = (() => {
	"use strict";

	const build = globalThis.komarugramBuild;
	const LIST = "files.js", CLIENT = "messenger.wasm.gz";
	const PART = 1 << 20;
	// How long the page waits before it starts the client it has: for the
	// server to say whether there is a newer build, for a download that
	// brings nothing, and for the new worker to take over.
	const ASK = 3000, STALL = 20000, TAKE = 5000;

	// The address the page is at: a site may have more than one client.
	const root = new URL("./", location.href);
	const family = "komarugram " + root.pathname + " ";
	const name = family + build?.id;

	const supported = () => !!build && !globalThis.komarugramNoWorker && globalThis.isSecureContext === true && typeof caches === "object" &&
		typeof DecompressionStream === "function" && !!globalThis.crypto?.subtle;

	const sha256 = async (bytes) => new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));

	// mismatched is set once a file was not the one of this build: the server
	// has another build, or serves the file in a way of its own.
	let mismatched = false;
	const mismatch = (text) => {
		mismatched = true;
		return Object.assign(new Error(text), { code: "EBUILD" });
	};

	// checked passes a file on as it comes, and fails at its end if it is not
	// the one listed. A digest is the SHA-256 of the SHA-256s of the file's
	// MiBs, as cmd/web-build counts it: the browser hashes only what is whole
	// in memory. told is called with the bytes that came.
	const checked = (file, told) => {
		const [digest, size] = build.files[file];
		const part = new Uint8Array(Math.max(1, Math.min(PART, size)));
		const sums = [];
		let filled = 0;
		return new TransformStream({
			async transform(chunk, controller) {
				for (let at = 0; at < chunk.length;) {
					const n = Math.min(part.length - filled, chunk.length - at);
					part.set(chunk.subarray(at, at + n), filled);
					filled += n;
					at += n;
					if (filled === part.length) {
						sums.push(await sha256(part));
						filled = 0;
					}
				}
				told?.(chunk.length);
				controller.enqueue(chunk);
			},
			async flush() {
				if (filled > 0) sums.push(await sha256(part.subarray(0, filled)));
				const all = new Uint8Array(sums.length * 32);
				sums.forEach((sum, i) => all.set(sum, i * 32));
				const got = Array.from(await sha256(all), (b) => b.toString(16).padStart(2, "0")).join("");
				if (got !== digest) throw mismatch(file + " is not of build " + build.id);
			},
		});
	};

	// request asks the server for a file. The client's is not left in the
	// browser's HTTP cache, which would be a second copy.
	const request = (file) => fetch(file === "index.html" ? "./" : file, { cache: file === CLIENT ? "no-store" : "no-cache" });

	const download = async (file, told) => {
		const response = await request(file);
		if (response.status >= 400 && response.status < 500) throw mismatch(file + ": " + response.status);
		if (!response.ok || !response.body) throw new Error(file + ": " + response.status);
		// The server's headers stay, its Content-Security-Policy above all,
		// but for those of the transfer. A response made anew is not one
		// "redirected", which cannot answer a navigation.
		const headers = new Headers(response.headers);
		for (const gone of ["Content-Encoding", "Content-Length", "Vary"]) headers.delete(gone);
		return new Response(response.body.pipeThrough(checked(file, told)), { headers });
	};

	// kept is the cache of this build, or null while it is not whole.
	const kept = async () => {
		if (!supported()) return null;
		try {
			if (!await caches.has(name)) return null;
			const cache = await caches.open(name);
			return await cache.match(LIST) ? cache : null;
		} catch {
			return null;
		}
	};

	// fill downloads what the cache of this build lacks. Cut off, it goes on
	// from there the next time. progress is told the bytes there and all.
	const fill = async (progress = () => {}) => {
		if (!supported() || await kept()) return;
		const cache = await caches.open(name);
		const files = Object.entries(build.files);
		const total = files.reduce((sum, [, [, size]]) => sum + size, 0);
		let done = 0;
		const told = (n) => progress(done += n, total);
		const came = await Promise.allSettled(files.map(async ([file, [, size]]) => {
			if (await cache.match(file)) told(size);
			else await cache.put(file, await download(file, told));
		}));
		const failed = came.find(({ status }) => status === "rejected");
		if (failed) throw failed.reason;
		await cache.put(LIST, new Response("globalThis.komarugramBuild = " + JSON.stringify({ ...build, kept: true }) + ";\n",
			{ headers: { "Content-Type": "text/javascript; charset=utf-8" } }));
	};

	// full tells whether the browser has no room left for another build.
	const full = async () => {
		const { quota, usage } = await navigator.storage.estimate();
		return quota - usage < Object.values(build.files).reduce((sum, [, size]) => sum + size, 0);
	};

	// forget deletes what other builds kept, or with all everything.
	const forget = async (all = false) => {
		for (const other of await caches.keys()) {
			if (other.startsWith(family) && (all || other !== name)) await caches.delete(other);
		}
	};

	// The rest is the page's.

	const wasm = (stream) => new Response(stream.pipeThrough(new DecompressionStream("gzip")), { headers: { "Content-Type": "application/wasm" } });

	// stored is whether the client's WebAssembly is in the cache, once known.
	let stored = Promise.resolve(false);

	// client is the client's WebAssembly, to compile as it comes: from the
	// cache, or from the network and into the cache at once. null leaves it
	// to the loader.
	const client = async (progress) => {
		if (!supported() || !build.files[CLIENT]) return null;
		try {
			const size = build.files[CLIENT][1];
			let done = 0;
			const told = (n) => progress(done += n, size);
			const cache = await caches.open(name);
			const have = await cache.match(CLIENT);
			if (have) {
				stored = Promise.resolve(true);
				return wasm(have.body.pipeThrough(new TransformStream({
					transform(chunk, controller) {
						told(chunk.length);
						controller.enqueue(chunk);
					},
				})));
			}
			const response = await request(CLIENT);
			// A server that tells the encoding has the browser decompress it.
			if (!response.ok || !response.body || response.headers.get("Content-Encoding")) {
				await response.body?.cancel();
				return null;
			}
			const [now, later] = response.body.pipeThrough(checked(CLIENT, told)).tee();
			stored = cache.put(CLIENT, new Response(later, { headers: { "Content-Type": "application/gzip" } })).then(() => true, (err) => {
				console.warn("komarugram: the client is not kept for work without a network: " + err);
				return false;
			});
			return wasm(now);
		} catch (err) {
			console.warn("komarugram: nothing is kept for work without a network: " + err);
			return null;
		}
	};

	// reload loads the page again, but not over and over: it returns false
	// if it did so a moment ago.
	const RELOADED = "komarugram-reloaded";
	const reloadedNow = () => {
		try {
			return Date.now() - Number(sessionStorage.getItem(RELOADED)) < 30000;
		} catch {
			return true;
		}
	};
	const reload = () => {
		if (reloadedNow()) return false;
		try {
			sessionStorage.setItem(RELOADED, String(Date.now()));
		} catch {
			return false;
		}
		location.reload();
		return true;
	};

	// take has a worker that waits replace the one in use. The worker refuses
	// while another page is open. id, if given, must be the worker's build.
	const take = (worker, id) => new Promise((resolve) => {
		const { port1, port2 } = new MessageChannel();
		port1.onmessage = ({ data }) => resolve(data);
		worker.postMessage({ take: id ?? true }, [port2]);
		// No answer is taken for a yes: the page must not go on then under a
		// worker of another build.
		setTimeout(() => resolve(true), TAKE);
	});

	// reached waits until a worker is in one of the states, and tells whether
	// it is; giveUp is given a function that ends the wait.
	const INSTALLED = ["installed", "activating", "activated"], ACTIVE = ["activating", "activated"];
	const reached = (worker, states, giveUp = () => {}) => new Promise((resolve) => {
		const look = () => {
			if (states.includes(worker.state)) resolve(true);
			else if (worker.state === "redundant") resolve(false);
		};
		worker.addEventListener("statechange", look);
		giveUp(() => resolve(false));
		look();
	});

	// update looks, before the client starts, whether the server has a newer
	// build than the one kept, and changes to it. It resolves to true when
	// the page is about to be loaded again, and to false to go on with this
	// build: at the latest when the download brings nothing for a while, or
	// when the user does not wait for it. The new build is then taken by a
	// later load. show(done, total, skip) draws the progress.
	const update = async (show) => {
		const workers = navigator.serviceWorker;
		if (!build?.kept || !workers?.controller || reloadedNow()) return false;
		try {
			const registration = await workers.getRegistration();
			if (!registration) return false;
			if (!registration.waiting) {
				const asked = registration.update().catch(() => {});
				await Promise.race([asked, new Promise((late) => setTimeout(late, ASK))]);
			}
			const next = registration.waiting ?? registration.installing;
			if (!next) return false;
			let timer, listen;
			const ready = await reached(next, INSTALLED, (skip) => {
				const wait = () => {
					clearTimeout(timer);
					timer = setTimeout(skip, STALL);
				};
				listen = ({ data }) => {
					if (!data?.installing) return;
					wait();
					show(...data.installing, skip);
				};
				workers.addEventListener("message", listen);
				workers.startMessages();
				wait();
			});
			clearTimeout(timer);
			workers.removeEventListener("message", listen);
			if (!ready || !await take(next)) return false;
			// Loaded sooner, the page could still come from the old worker.
			await reached(next, ACTIVE, (skip) => setTimeout(skip, TAKE));
			return reload();
		} catch (err) {
			console.warn("komarugram: no update: " + err);
			return false;
		}
	};

	// start registers the service worker once the client runs, and has it
	// keep the files of this page. A page that came from the cache has all.
	const start = async () => {
		const workers = navigator.serviceWorker;
		if (!workers || !supported() || globalThis.komarugramNoWorker) return;
		try {
			// The worker need not download what the page just did.
			const have = await stored;
			const before = await workers.getRegistration();
			const registration = await workers.register("stream.js", { updateViaCache: "none" });
			if (build.kept || !have) return;
			if (before) await registration.update();
			const newest = registration.installing ?? registration.waiting ?? registration.active;
			if (!newest || !await reached(newest, INSTALLED)) return;
			// The page came from the network, past the worker of a build
			// before: the one of its own build can replace that at once.
			if (registration.waiting === newest) await take(newest, build.id);
			newest.postMessage({ keep: build.id });
		} catch (err) {
			console.warn("komarugram: the page is not kept for work without a network: " + err);
		}
	};

	// remove takes the worker and what it kept away: "?no-worker".
	const remove = async () => {
		globalThis.komarugramNoWorker = true;
		try {
			await (await navigator.serviceWorker?.getRegistration())?.unregister();
			if (typeof caches === "object") await forget(true);
		} catch (err) {
			console.warn("komarugram: the service worker stays: " + err);
		}
	};

	return { build, root, kept, fill, full, forget, client, update, start, remove, reload, isMismatched: () => mismatched };
})();
