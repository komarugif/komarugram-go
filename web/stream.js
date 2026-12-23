// SPDX-License-Identifier: Unlicense OR MIT

// The service worker of the page. A site's address has one, so it does all
// that takes one:
//
//   - gives the page's <video> a file which the client downloads as it is
//     read. The element asks for ranges of stream/<token>/…; each is asked of
//     the page, where Go (pkg/player) answers it. Nothing of it is kept;
//   - opens the page with no network, from the files offline.js keeps;
//   - tells the page that a notification was clicked, where the page cannot
//     show one by itself (internal/notify).
//
// All other requests go to the network untouched.
//
// A worker serves the files of its own build, to pages of that build alone. So
// it never replaces the one before by itself (skipWaiting): it waits until no
// page is open, or until the page asks, before its client starts (offline.js,
// update). cmd/web-build ends this file with the build's id, by which the
// browser sees that there is a new one.
"use strict";
importScripts("files.js", "offline.js");
const offline = komarugramOffline;
const root = offline.root.href;
const prefix = root + "stream/";

// An answer is a part of what was asked, whole and short: browsers ask for
// the rest as they come to it. A long one would have to be fed as it plays,
// and the browser may end a worker that feeds it.
const part = 1 << 20;

self.oninstall = event => event.waitUntil(install());
self.onactivate = event => event.waitUntil(offline.forget());

async function install() {
	// The first worker is wanted at once, for videos: the page has it keep
	// the files later ("keep").
	if (!self.registration.active) return;
	try {
		await offline.fill(tell());
	} catch (err) {
		// The network failed: the build before stays, and the browser tries
		// again. Otherwise (no room for two builds, or files that are not
		// the ones listed) it must not stay for ever: this worker is
		// installed with nothing kept, and the page comes from the network.
		if (err.code !== "EBUILD" && err.name !== "QuotaExceededError" && !await offline.full()) throw err;
		console.warn("komarugram: the new build is not kept: " + err);
	}
}

// tell returns a function that tells the pages how far the download is.
function tell() {
	let last = 0;
	return async (done, total) => {
		const now = Date.now();
		if (now - last < 200) return;
		last = now;
		for (const page of await self.clients.matchAll({type: "window", includeUncontrolled: true})) {
			page.postMessage({installing: [done, total]});
		}
	};
}

self.onmessage = event => {
	const {data} = event;
	if (typeof data !== "object" || data === null) return;
	// A page that started without the worker asks to be served by it. One of
	// another build is not: it would get the files of this one.
	if ("claim" in data && (data.claim === offline.build.id || !isPage(event.source.url))) event.waitUntil(self.clients.claim());
	if ("take" in data) event.waitUntil(take(data.take).then(taken => event.ports[0].postMessage(taken)));
	if (data.keep === offline.build.id) {
		event.waitUntil(offline.fill().catch(err => console.warn("komarugram: the page is not kept: " + err)));
	}
};

// take replaces the worker in use by this one, unless another page is open:
// it would be left with a worker of another build.
async function take(id) {
	if (id !== true && id !== offline.build.id) return false;
	const pages = await self.clients.matchAll({type: "window", includeUncontrolled: true});
	if (pages.filter(page => page.url.startsWith(root)).length > 1) return false;
	await self.skipWaiting();
	return true;
}

async function answer(event) {
	const client = await self.clients.get(event.clientId);
	const range = /^bytes=(\d+)-(\d*)$/.exec(event.request.headers.get("Range") ?? "bytes=0-");
	if (!client || !range) return new Response(null, {status: client ? 416 : 404});
	const start = Number(range[1]);
	const end = Math.min(range[2] === "" ? Infinity : Number(range[2]) + 1, (Math.floor(start / part) + 1) * part);
	const {port1, port2} = new MessageChannel();
	let watch;
	const reply = await new Promise(resolve => {
		port1.onmessage = ({data}) => resolve(data);
		client.postMessage({stream: event.request.url, start, end}, [port2]);
		// A page that has gone does not answer, and a request left waiting
		// keeps the browser from registering the worker for the next one.
		watch = setInterval(async () => {
			if (!await self.clients.get(event.clientId)) resolve({status: 404});
		}, 1000);
	});
	clearInterval(watch);
	port1.close();
	if (reply.status) return new Response(null, {status: reply.status});
	return new Response(reply.bytes, {status: 206, headers: {
		"Accept-Ranges": "bytes",
		"Cache-Control": "no-store",
		"Content-Length": String(reply.bytes.length),
		"Content-Range": `bytes ${start}-${start + reply.bytes.length - 1}/${reply.size}`,
		"Content-Type": reply.type,
	}});
}

// isPage tells whether an address is the client's page: not test.html, nor a
// page opened past the worker.
function isPage(address) {
	const url = new URL(address);
	return (url.origin + url.pathname === root || url.origin + url.pathname === root + "index.html") && !url.searchParams.has("no-worker");
}

// wanted is the file of the page a request is for, or "": only those listed
// are kept, so nothing of the relay, no test and no part of a file.
function wanted(request) {
	if (request.method !== "GET" || request.headers.has("Range")) return "";
	if (request.mode === "navigate") return isPage(request.url) ? "index.html" : "";
	const file = request.url.startsWith(root) ? request.url.slice(root.length) : "";
	return file === "files.js" || Object.hasOwn(offline.build.files, file) ? file : "";
}

async function serve(event, file) {
	const cache = await offline.kept();
	if (cache) {
		const client = event.request.mode !== "navigate" && event.clientId ? await self.clients.get(event.clientId) : null;
		if (client?.type !== "window" || isPage(client.url)) {
			const response = await cache.match(file);
			if (response) return response;
		}
	}
	return fetch(event.request);
}

self.onfetch = event => {
	if (event.request.url.startsWith(prefix)) return event.respondWith(answer(event));
	const file = wanted(event.request);
	if (file) event.respondWith(serve(event, file));
};

self.onnotificationclick = event => {
	event.notification.close();
	event.waitUntil(open(event.notification));
};

// open brings the page that showed a notification, which then opens the
// chat; one closed since is only opened.
async function open({tag, data}) {
	const pages = await self.clients.matchAll({type: "window", includeUncontrolled: true});
	const page = pages.find(({url}) => url === data?.page);
	if (!page) return self.clients.openWindow(root);
	page.postMessage({notified: tag});
	await page.focus();
}
