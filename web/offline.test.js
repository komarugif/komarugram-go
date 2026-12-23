// SPDX-License-Identifier: Unlicense OR MIT

// node --test web/offline.test.js
//
// The service worker (stream.js with offline.js) over a server, a cache and
// pages made up here.
const { test } = require("node:test");
const assert = require("node:assert/strict");
const { createHash, webcrypto } = require("node:crypto");
const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const vm = require("node:vm");

const root = "https://example.org/app/";
const sha256 = (b) => createHash("sha256").update(b).digest();

// digest is the one cmd/web-build counts; its test has the same bytes.
function digest(b) {
	const all = createHash("sha256");
	for (let at = 0; at < b.length; at += 1 << 20) all.update(sha256(b.subarray(at, at + (1 << 20))));
	return all.digest("hex");
}

function build(id, files) {
	const list = {};
	for (const [name, text] of Object.entries(files)) list[name] = [digest(Buffer.from(text)), Buffer.byteLength(text)];
	return { id, files: list, contents: files };
}

// site is a server and what the browser keeps, over the lives of workers.
function site() {
	const stores = new Map();
	const s = { files: {}, down: false, room: Infinity, asked: [], pages: [], stores };
	s.fetch = async (request) => {
		const url = new URL(typeof request === "string" ? request : request.url, root);
		const name = url.pathname.slice(new URL(root).pathname.length) || "index.html";
		s.asked.push(name);
		if (s.down === true || s.down === name) throw new TypeError("Failed to fetch");
		if (!(name in s.files)) return new Response("", { status: 404 });
		return new Response(s.files[name], { headers: { "Content-Security-Policy": "default-src 'self'" } });
	};
	s.caches = {
		has: async (name) => stores.has(name),
		keys: async () => [...stores.keys()],
		delete: async (name) => stores.delete(name),
		async open(name) {
			if (!stores.has(name)) stores.set(name, new Map());
			const store = stores.get(name);
			return {
				match: async (file) => store.has(file) ? new Response(store.get(file).body, { headers: store.get(file).headers }) : undefined,
				async put(file, response) {
					const body = Buffer.from(await response.arrayBuffer());
					if (body.length > s.room) throw Object.assign(new Error("full"), { name: "QuotaExceededError" });
					store.set(file, { body, headers: [...response.headers] });
				},
			};
		},
	};
	return s;
}

// worker starts the service worker of a build; active is whether the site has
// one already.
function worker(s, b, active) {
	const context = vm.createContext({
		console: { warn() {} }, URL, Response, Headers, TransformStream, DecompressionStream, MessageChannel,
		crypto: webcrypto, isSecureContext: true, fetch: s.fetch, caches: s.caches, setInterval, clearInterval,
		location: new URL("stream.js", root),
		navigator: { storage: { estimate: async () => ({ quota: 1e9, usage: 0 }) } },
		registration: { active: active ? {} : null },
		clients: {
			matchAll: async () => s.pages,
			get: async (id) => s.pages.find((page) => page.id === id),
			claim: async () => { context.claimed = true; },
			openWindow: async (url) => { context.opened = url; },
		},
		skipWaiting: async () => { context.took = true; },
		importScripts(...files) {
			for (const file of files) {
				vm.runInContext(file === "files.js" ? "globalThis.komarugramBuild = " + JSON.stringify({ id: b.id, files: b.files })
					: readFileSync(join(__dirname, file), "utf8"), context);
			}
		},
	});
	context.self = context;
	vm.runInContext(readFileSync(join(__dirname, "stream.js"), "utf8"), context);
	const send = async (handler, event) => {
		const waits = [];
		context[handler]({ waitUntil: (p) => waits.push(p), respondWith: (p) => { event.answered = p; }, ...event });
		await Promise.all(waits);
	};
	return {
		context, send,
		async get(address, { mode = "no-cors", clientId = "page", headers = {} } = {}) {
			let answered;
			context.onfetch({
				request: { url: new URL(address, root).href, method: "GET", mode, headers: new Headers(headers) },
				clientId, respondWith: (p) => { answered = p; },
			});
			return answered && (await answered).text();
		},
		async take(id) {
			let taken;
			await send("onmessage", { data: { take: id }, ports: [{ postMessage: (t) => { taken = t; } }] });
			return taken;
		},
	};
}

const page = { id: "page", type: "window", url: root + "?demo", postMessage() {} };
const one = build("one", { "index.html": "page 1", "loader.js": "loader 1", "messenger.wasm.gz": "client 1" });
const two = build("two", { "index.html": "page 2", "loader.js": "loader 2", "messenger.wasm.gz": "client 2" });

test("the digest is the one of cmd/web-build", () => {
	assert.equal(digest(Buffer.from("komaru".repeat(400000))), "2da4db427a8be27253c97b7632a775b295d2c9122891a800feee11e2283c39b3");
});

test("a file over a MiB is checked in parts", async () => {
	const s = site(), big = build("big", { "index.html": "page", "messenger.wasm.gz": "komaru".repeat(400000) });
	s.files = big.contents;
	const w = worker(s, big, true);
	await w.send("oninstall", {});
	assert.ok(await w.context.komarugramOffline.kept());
});

test("the first worker keeps the page once asked, and opens it with no network", async () => {
	const s = site();
	s.files = { ...one.contents, "test.html": "test" };
	s.pages = [page, { ...page, id: "test", url: root + "test.html" }];
	const w = worker(s, one, false);
	await w.send("oninstall", {});
	assert.deepEqual(s.asked, []);
	await w.send("onmessage", { data: { keep: "two" } });
	assert.deepEqual(s.asked, [], "a page of another build has it keep nothing");
	await w.send("onmessage", { data: { keep: "one" } });
	s.down = true;
	assert.equal(await w.get("?demo", { mode: "navigate", clientId: "" }), "page 1");
	assert.equal(await w.get("loader.js"), "loader 1");
	assert.match(await w.get("files.js"), /"kept":true/);
	for (const address of ["relay/example.org/loader.js", "test.html", "loader.js?x", "stream.js"]) {
		assert.equal(await w.get(address), undefined, address);
	}
	assert.equal(await w.get("loader.js", { headers: { Range: "bytes=0-1" } }), undefined);
	assert.equal(await w.get("?no-worker", { mode: "navigate" }), undefined);
	await assert.rejects(w.get("loader.js", { clientId: "test" }), /Failed to fetch/, "a test page gets the server's files");
});

test("an update cut off leaves the old build whole, and goes on later", async () => {
	const s = site();
	s.files = one.contents;
	s.pages = [page];
	const old = worker(s, one, true);
	await old.send("oninstall", {});
	s.files = two.contents;
	s.down = "messenger.wasm.gz";
	await assert.rejects(worker(s, two, true).send("oninstall", {}), /Failed to fetch/);
	assert.equal(await old.get("loader.js"), "loader 1");
	s.down = false;
	s.asked = [];
	const next = worker(s, two, true);
	await next.send("oninstall", {});
	assert.deepEqual(s.asked, ["messenger.wasm.gz"]);
	assert.equal(next.context.took, undefined, "it waits to be asked");
	s.pages = [page, { ...page, id: "other" }];
	assert.equal(await next.take(true), false, "another page is open");
	s.pages = [page];
	assert.equal(await next.take("one"), false, "a page of another build");
	assert.equal(await next.take(true), true);
	await next.send("onactivate", {});
	assert.equal(s.stores.size, 1);
	assert.equal(await next.get("loader.js"), "loader 2");
});

for (const [why, spoil] of [
	["files of another build", (s) => { s.files = { ...two.contents, "loader.js": "loader 3" }; }],
	["no room", (s) => { s.room = 1; }],
]) {
	test("a new build is not kept, and does not wait for ever: " + why, async () => {
		const s = site();
		s.files = one.contents;
		s.pages = [page];
		await worker(s, one, true).send("oninstall", {});
		s.files = two.contents;
		spoil(s);
		const next = worker(s, two, true);
		await next.send("oninstall", {});
		await next.send("onactivate", {});
		assert.equal(await next.get("loader.js"), s.files["loader.js"], "the page comes from the network");
	});
}

test("a click on a notification brings its page, or opens one", async () => {
	const s = site(), told = [];
	const w = worker(s, one, true);
	const notification = { tag: "a/5", data: { page: page.url }, close() {} };
	s.pages = [{ ...page, url: root }, { ...page, postMessage: (m) => told.push(m), focus: async () => told.push("focus") }];
	await w.send("onnotificationclick", { notification });
	assert.equal(JSON.stringify(told), JSON.stringify([{ notified: "a/5" }, "focus"]));
	s.pages = [];
	await w.send("onnotificationclick", { notification });
	assert.equal(w.context.opened, root);
});
