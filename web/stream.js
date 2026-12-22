// SPDX-License-Identifier: Unlicense OR MIT

// A service worker that gives the page's <video> a file which the client
// downloads as it is read. The element asks for ranges of stream/<token>/…;
// each is asked of the page, where Go (pkg/player) answers it. Nothing is
// kept here, and all other requests go to the network untouched.
"use strict";
const prefix = new URL("stream/", self.registration.scope).href;

// An answer is a part of what was asked, whole and short: browsers ask for
// the rest as they come to it. A long one would have to be fed as it plays,
// and the browser may end a worker that feeds it.
const part = 1 << 20;

self.oninstall = () => self.skipWaiting();
self.onactivate = event => event.waitUntil(self.clients.claim());
// A page reloaded past its worker asks to be served again.
self.onmessage = event => event.waitUntil(self.clients.claim());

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

self.onfetch = event => {
	if (event.request.url.startsWith(prefix)) event.respondWith(answer(event));
};
