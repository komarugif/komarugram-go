// SPDX-License-Identifier: Unlicense OR MIT

// node --test web/background.test.js
const { test } = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const vm = require("node:vm");

function page() {
	const p = { badges: [], workers: 0 };
	p.document = {
		title: "KomaruGram", hidden: false,
		querySelector: () => ({}),
		addEventListener: (type, f) => { p.look = f; },
	};
	p.context = vm.createContext({
		document: p.document,
		navigator: { setAppBadge: async (n) => p.badges.push(n), clearAppBadge: async () => p.badges.push(0) },
		MutationObserver: class { constructor(f) { p.changed = f; } observe() {} },
		Worker: class { constructor() { p.workers++; p.worker = this; } terminate() { p.workers--; } },
	});
	vm.runInContext(readFileSync(join(__dirname, "background.js"), "utf8"), p.context);
	p.background = p.context.komarugramBackground;
	return p;
}

test("the count stays in the title when the client changes it", () => {
	const p = page();
	p.background.unread(3);
	assert.equal(p.document.title, "(3) KomaruGram");
	p.changed();
	assert.equal(p.document.title, "(3) KomaruGram");
	p.document.title = "KomaruGram — Alice";
	p.changed();
	assert.equal(p.document.title, "(3) KomaruGram — Alice");
	p.background.unread(0);
	assert.equal(p.document.title, "KomaruGram — Alice");
	assert.deepEqual(p.badges, [3, 0]);
});

test("Go is woken only while the page is hidden and the client runs", () => {
	const p = page();
	let woken = 0;
	const go = { _scheduledTimeouts: new Map([[1, 0]]), _resume() { woken++; } };
	p.background.keepTimers(go);
	assert.equal(p.workers, 0);
	p.document.hidden = true;
	p.look();
	p.worker.onmessage();
	assert.equal(woken, 1);
	go._scheduledTimeouts.clear();
	p.worker.onmessage();
	assert.equal(woken, 1);
	p.document.hidden = false;
	p.look();
	assert.equal(p.workers, 0);
});

test("a page locked while hidden shows nothing before the client draws again", () => {
	const p = page();
	const style = { opacity: "" }, frames = [], looks = new Set();
	p.document.getElementById = () => ({ style });
	p.document.addEventListener = (type, f) => looks.add(f);
	p.document.removeEventListener = (type, f) => looks.delete(f);
	p.context.requestAnimationFrame = (f) => frames.push(f);
	const look = () => [...looks].forEach((f) => f());
	p.background.cover();
	assert.equal(style.opacity, "", "a page on screen is not covered");
	p.document.hidden = true;
	p.background.cover();
	assert.equal(style.opacity, "0");
	p.document.hidden = false;
	look();
	assert.equal(style.opacity, "0");
	while (frames.length) frames.shift()();
	assert.equal(style.opacity, "");
	assert.equal(looks.size, 0);
});
