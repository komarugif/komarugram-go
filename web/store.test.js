// SPDX-License-Identifier: Unlicense OR MIT

// The store on a disk made up: memfs.js over store.js over store-worker.js,
// as in the page, and OPFS in memory, which can be cut off at any moment
// with what was not flushed lost. node --test web/store.test.js
const { test } = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const { promisify } = require("node:util");
const vm = require("node:vm");

const source = (name) => readFileSync(join(__dirname, name), "utf8");
const named = (name) => Object.assign(new Error(name), { name });

// chance is a generator of its own for each seed.
const chance = (seed) => () => {
	seed = (seed + 0x6d2b79f5) | 0;
	let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
	t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
	return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
};

// OPFS: a file has its bytes as written and as flushed, with the writes
// between them.
class File_ {
	bytes = new Uint8Array(0);
	flushed = new Uint8Array(0);
	since = [];
	open = false;
}
const written = (bytes, op) => {
	const size = op.size ?? Math.max(bytes.length, op.at + op.b.length);
	const out = new Uint8Array(size);
	out.set(bytes.subarray(0, size));
	if (op.b) out.set(op.b, op.at);
	return out;
};
class Disk_ {
	files = new Map();
	room = Infinity;
	opened = 0;
	used() {
		let n = 0;
		for (const f of this.files.values()) n += f.bytes.length;
		return n;
	}
	dir(path) {
		const disk = this;
		return {
			getDirectoryHandle: async (name) => disk.dir(path + name + "/"),
			async *keys() {
				for (const name of [...disk.files.keys()]) if (name.startsWith(path)) yield name.slice(path.length);
			},
			removeEntry: async (name) => {
				for (const [k, f] of disk.files) {
					if (k !== path + name && !k.startsWith(path + name + "/")) continue;
					if (f.open) throw named("NoModificationAllowedError");
					disk.files.delete(k);
				}
			},
			getFileHandle: async (name) => {
				if (!disk.files.has(path + name)) disk.files.set(path + name, new File_());
				const f = disk.files.get(path + name);
				return {
					createSyncAccessHandle: async () => {
						if (f.open) throw named("NoModificationAllowedError");
						f.open = true;
						disk.opened++;
						const change = (op) => {
							const next = written(f.bytes, op);
							if (next.length > f.bytes.length && disk.used() + next.length - f.bytes.length > disk.room) throw named("QuotaExceededError");
							f.bytes = next;
							f.since.push(op);
						};
						return {
							getSize: () => f.bytes.length,
							read: (b, { at }) => {
								const part = f.bytes.subarray(at, at + b.length);
								b.set(part);
								return part.length;
							},
							write: (b, { at }) => { change({ at, b: b.slice() }); return b.length; },
							truncate: (size) => change({ size }),
							flush: () => { f.flushed = f.bytes; f.since = []; },
							close: () => { f.open = false; disk.opened--; },
						};
					},
				};
			},
		};
	}
	// cut is the disk after the power went: of what was not flushed, some
	// writes are there, in any order, and some are not.
	cut(random) {
		const after = new Disk_();
		for (const [name, f] of this.files) {
			const g = new File_();
			g.bytes = f.flushed;
			for (const op of f.since) if (random(name) < 0.5) g.bytes = written(g.bytes, op);
			g.flushed = g.bytes;
			after.files.set(name, g);
		}
		return after;
	}
	// killed is the disk after the tab went: all written is there.
	killed() {
		const after = new Disk_();
		for (const [name, f] of this.files) {
			const g = new File_();
			g.bytes = g.flushed = f.bytes;
			after.files.set(name, g);
		}
		return after;
	}
}

// page is a page over disk: its fs, its files under /home/web kept.
const page = async (disk, { locks = new Set(), erase = false } = {}) => {
	const made = [];
	class Worker {
		constructor(name) {
			const inbox = [];
			const scope = {
				console: { warn() {} }, TextEncoder, TextDecoder, setTimeout, clearTimeout, WorkerGlobalScope: class {}, FileSystemSyncAccessHandle: class {},
				navigator: {
					storage: { getDirectory: async () => disk.dir("/") },
					locks: {
						request: async (name, _, taken) => {
							if (locks.has(name)) return taken(null);
							locks.add(name);
							return taken({});
						},
					},
				},
				postMessage: (data) => { if (!this.ended) setImmediate(() => this.ended || this.onmessage({ data })); },
			};
			scope.self = scope;
			vm.runInContext(source(name), vm.createContext(scope));
			this.scope = scope;
			this.inbox = inbox;
			made.push(this);
		}
		postMessage(data) {
			this.inbox.push(data);
			setImmediate(() => { if (!this.ended && this.inbox.length) this.scope.onmessage({ data: this.inbox.shift() }); });
		}
		terminate() { this.ended = true; }
	}
	const context = vm.createContext({ TextDecoder, Blob, queueMicrotask, console: { log() {}, warn() {}, error() {} }, isSecureContext: true, Worker, navigator: {} });
	vm.runInContext(source("memfs.js"), context);
	vm.runInContext(source("store.js"), context);
	const store = await context.komarugramStore.open({ erase });
	context.fs.mount("/home/web", store);
	const fs = { constants: context.fs.constants };
	for (const [name, op] of Object.entries(context.fs)) if (typeof op === "function" && !["mount", "download", "writeSync", "_write"].includes(name)) fs[name] = promisify(op);
	const names = fs.readdir;
	// An array of this realm, for deepEqual.
	fs.readdir = async (path) => [...await names(path)];
	fs.end = () => { for (const w of made) w.ended = true; };
	fs.put = async (path, text, sync = true) => {
		const fd = await fs.open(path, context.fs.constants.O_CREAT | context.fs.constants.O_TRUNC | context.fs.constants.O_WRONLY, 0o600);
		const b = Buffer.from(text);
		await fs.write(fd, new Uint8Array(b), 0, b.length, null);
		if (sync) await fs.fsync(fd);
		await fs.close(fd);
	};
	fs.get = async (path) => {
		const fd = await fs.open(path, 0, 0);
		const { size } = await fs.fstat(fd), b = new Uint8Array(size);
		await fs.read(fd, b, 0, size, null);
		await fs.close(fd);
		return Buffer.from(b).toString();
	};
	return fs;
};
const code = (what) => (err) => err.code === what;

test("what is under the mount is there for the next page, and what is not is gone", async () => {
	const disk = new Disk_();
	const a = await page(disk);
	await a.mkdir("/home/web/.config", 0o700);
	await a.mkdir("/tmp", 0o777);
	await a.put("/home/web/.config/settings.json", "{}");
	await a.put("/home/web/.config/empty", "");
	await a.put("/tmp/recording", "sound");
	await a.put("/home/web/history.db", "pages");
	await a.put("/home/web/history.db.lock", "");
	await a.mkdir("/home/web/history.db-shm", 0o777);
	await a.rename("/home/web/.config", "/home/web/.moved");
	await a.chmod("/home/web/.moved/settings.json", 0o640);
	await a.utimes("/home/web/.moved/settings.json", 5, 7);
	await assert.rejects(a.rename("/tmp/recording", "/home/web/recording"), code("EXDEV"));
	await a.put("/home/web/last", "");
	a.end();

	const b = await page(disk.cut(() => 0));
	assert.deepEqual((await b.readdir("/home/web")).sort(), [".moved", "history.db", "last"]);
	assert.equal(await b.get("/home/web/.moved/settings.json"), "{}");
	assert.equal(await b.get("/home/web/.moved/empty"), "");
	assert.equal(await b.get("/home/web/history.db"), "pages");
	const st = await b.stat("/home/web/.moved/settings.json");
	assert.equal(st.mode & 0o777, 0o640);
	assert.equal(st.mtimeMs, 7000);
	await assert.rejects(b.stat("/tmp/recording"), code("ENOENT"));
	b.end();
});

test("a file deleted or replaced while open stays readable until closed", async () => {
	const fs = await page(new Disk_());
	await fs.put("/home/web/a", "old");
	const fd = await fs.open("/home/web/a", 0, 0);
	await fs.put("/home/web/b", "new");
	await fs.rename("/home/web/b", "/home/web/a");
	for (let i = 0; i < 12; i++) await fs.put("/home/web/c" + i, "another file " + i);
	const b = new Uint8Array(3);
	assert.equal(await fs.read(fd, b, 0, 3, 0), 3);
	assert.equal(Buffer.from(b).toString(), "old");
	await fs.close(fd);
	assert.equal(await fs.get("/home/web/a"), "new");
	fs.end();
});

test("writes past the end and truncation leave zeros, as on a disk", async () => {
	const fs = await page(new Disk_());
	const fd = await fs.open("/home/web/a", fs.constants.O_CREAT | fs.constants.O_RDWR, 0o600);
	await fs.write(fd, new Uint8Array([1, 2, 3, 4]), 0, 4, 0);
	await fs.ftruncate(fd, 2);
	await fs.write(fd, new Uint8Array([9]), 0, 1, 5);
	const b = new Uint8Array(8);
	assert.equal(await fs.read(fd, b, 0, 8, 0), 6);
	assert.deepEqual([...b], [1, 2, 0, 0, 0, 9, 0, 0]);
	fs.end();
});

// A database does this: a journal of what is to change, on the disk before
// the change, and deleted once that is on the disk. Whenever the power goes,
// what is there must be before or after a change, never between.
test("cut off at any moment, a journaled file is whole and what was acknowledged is there", async () => {
	for (let seed = 0; seed < 60; seed++) {
		const random = chance(seed);
		let disk = new Disk_(), acknowledged = 0;
		for (let life = 0; life < 4; life++) {
			const fs = await page(disk);
			const db = "/home/web/db", journal = "/home/web/db-journal";
			const names = await fs.readdir("/home/web");
			const sum = (s) => [...s].reduce((a, c) => (a * 31 + c.charCodeAt(0)) >>> 0, 7).toString(16).padStart(8, "0");
			if (names.includes("db-journal")) {
				const j = await fs.get(journal);
				// A journal cut off as it was written comes before any change.
				if (j.length > 8 && sum(j.slice(8)) === j.slice(0, 8)) await fs.put(db, j.slice(8));
				await fs.unlink(journal);
			}
			const state = names.includes("db") ? await fs.get(db) : "";
			const at = state ? Number(state.slice(0, 6)) : 0;
			assert.equal(state, state && String(at).padStart(6, "0").repeat(400), "seed " + seed + ": between two changes");
			assert.ok(at >= acknowledged - 1, "seed " + seed + ": " + at + " after " + acknowledged);
			let stop = false;
			const work = (async () => {
				for (let i = at + 1; !stop; i++) {
					const old = i === 1 ? "" : String(i - 1).padStart(6, "0").repeat(400);
					if (old) await fs.put(journal, sum(old) + old);
					await fs.put(db, String(i).padStart(6, "0").repeat(400));
					if (old) await fs.unlink(journal);
					acknowledged = i;
				}
			})().catch(() => {});
			await new Promise((done) => setTimeout(done, random() * 12));
			fs.end();
			stop = true;
			disk = random() < 0.3 ? disk.killed() : disk.cut(random);
			// What waits for the page that ended never comes.
			void work;
		}
	}
});

test("a slot changes hands only once the log on the disk says so, and empty", async () => {
	const lost = (what) => (name) => name.includes(what) ? 1 : 0;
	const disk = new Disk_();
	const fs = await page(disk);
	await fs.put("/home/web/a", "AAAA");
	await fs.unlink("/home/web/a");
	await fs.put("/home/web/b", "BBBB", false);
	const b = new Uint8Array(1), fd = await fs.open("/home/web/b", 0, 0);
	await fs.read(fd, b, 0, 1, 0);
	// The log lost what came after the last fsync, the files did not.
	const before = await page(disk.cut(lost("/log")));
	assert.deepEqual(await before.readdir("/home/web"), ["a"]);
	assert.equal(await before.get("/home/web/a"), "AAAA");
	before.end();

	await fs.unlink("/home/web/b");
	await fs.close(fd);
	await fs.put("/home/web/e", "EEEE");
	await fs.unlink("/home/web/e");
	await fs.put("/home/web/c", "CCCC");
	await fs.put("/home/web/d", "DDDD", false);
	await fs.put("/home/web/f", "", false);
	await fs.stat("/home/web/f");
	const e = await fs.open("/home/web/d", 0, 0);
	await fs.read(e, b, 0, 1, 0);
	// The files lost what came after the last fsync, the log did not.
	const after = await page(disk.cut(lost("/data/")));
	assert.equal(await after.get("/home/web/c"), "CCCC");
	assert.equal(await after.get("/home/web/d"), "\0\0\0\0");
	after.end();
	fs.end();
});

test("a file put in the place of another without an fsync is never empty", async () => {
	const disk = new Disk_();
	const fs = await page(disk);
	await fs.put("/home/web/settings", "old");
	await fs.put("/home/web/settings.tmp", "new", false);
	await fs.rename("/home/web/settings.tmp", "/home/web/settings");
	const now = await page(disk.cut(() => 1));
	assert.equal(await now.get("/home/web/settings"), "old");
	now.end();
	await new Promise((done) => setTimeout(done, 300));
	const later = await page(disk.cut(() => 1));
	assert.equal(await later.get("/home/web/settings"), "new");
	later.end();
	fs.end();
});

test("what comes to the worker at once goes to the disk without an fsync", async () => {
	const disk = new Disk_();
	const fs = await page(disk);
	await fs.put("/home/web/settings", "old");
	const fd = await fs.open("/home/web/tmp", fs.constants.O_CREAT | fs.constants.O_WRONLY, 0o600);
	await fs.stat("/home/web");
	await Promise.all([
		fs.write(fd, new Uint8Array(Buffer.from("new")), 0, 3, null),
		fs.close(fd),
		fs.rename("/home/web/tmp", "/home/web/settings"),
		fs.mkdir("/home/web/dir", 0o700),
	]);
	// The system wrote the log on its own, and the files not yet.
	await new Promise((done) => setTimeout(done, 40));
	const soon = await page(disk.cut((name) => name.includes("/data/") ? 1 : 0));
	assert.equal(await soon.get("/home/web/settings"), "new");
	soon.end();
	await new Promise((done) => setTimeout(done, 300));
	const later = await page(disk.cut(() => 1));
	assert.equal(await later.get("/home/web/settings"), "new");
	assert.deepEqual((await later.readdir("/home/web")).sort(), ["dir", "settings"]);
	later.end();
	// Names alone do too.
	await fs.rename("/home/web/dir", "/home/web/moved");
	await new Promise((done) => setTimeout(done, 300));
	const last = await page(disk.cut(() => 1));
	assert.deepEqual((await last.readdir("/home/web")).sort(), ["moved", "settings"]);
	last.end();
	fs.end();
});

test("the log is written anew as it grows, and the slots are used again", async () => {
	const disk = new Disk_();
	const fs = await page(disk);
	const journal = "/home/web/" + "a-long-name-".repeat(60);
	for (let i = 0; i < 1500; i++) {
		await fs.put(journal, String(i), i % 50 === 0);
		await fs.unlink(journal);
	}
	await fs.put("/home/web/end", "end");
	fs.end();
	assert.ok(disk.used() < 5 << 20, "the disk holds " + disk.used());
	assert.ok(disk.files.size < 70, disk.files.size + " files");
	const again = await page(disk.cut(() => 0));
	assert.deepEqual(await again.readdir("/home/web"), ["end"]);
	again.end();
});

test("a full disk is told by the write or the fsync after it, and deleting gives room", async () => {
	const disk = new Disk_();
	const fs = await page(disk);
	await fs.put("/home/web/big", "x".repeat(100000));
	disk.room = disk.used() + 1000;
	await assert.rejects(fs.put("/home/web/more", "y".repeat(5000)), code("ENOSPC"));
	await fs.unlink("/home/web/more");
	await fs.unlink("/home/web/big");
	await fs.put("/home/web/small", "s");
	await fs.put("/home/web/more", "y".repeat(5000));
	fs.end();
	const again = await page(disk.cut(() => 0));
	assert.equal((await again.get("/home/web/more")).length, 5000);
	assert.deepEqual((await again.readdir("/home/web")).sort(), ["more", "small"]);
	again.end();
});

test("a second tab, a newer store and a broken one are refused, and none is touched", async () => {
	const locks = new Set(), disk = new Disk_();
	const fs = await page(disk, { locks });
	await fs.put("/home/web/a", "a");
	await assert.rejects(page(disk, { locks }), code("EBUSY"));
	fs.end();

	const newer = disk.killed();
	for (const f of [...newer.files].filter(([k]) => k.includes("/log")).map(([, f]) => f)) {
		if (f.bytes.length === 0) continue;
		const b = f.bytes.slice(), view = new DataView(b.buffer);
		view.setUint32(4, 2, true);
		let c = ~0;
		for (let i = 0; i < 12; i++) { c ^= b[i]; for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1; }
		view.setUint32(12, ~c >>> 0, true);
		f.bytes = f.flushed = b;
	}
	await assert.rejects(page(newer), code("EVERSION"));

	const broken = disk.killed();
	for (const [k, f] of broken.files) if (k.includes("/log")) f.bytes = f.flushed = f.bytes.slice().fill(7);
	await assert.rejects(page(broken), code("ECORRUPT"));
	const erased = await page(broken.killed(), { erase: true });
	assert.deepEqual(await erased.readdir("/home/web"), []);
	erased.end();
});
