// SPDX-License-Identifier: Unlicense OR MIT

// Keeps the client's files on the browser's disk: in the origin private file
// system (OPFS), whose files only a dedicated worker can write in place.
// store.js, in the page, holds the tree of names and sends what changes; the
// messages are carried out in the order sent, which is what makes the store
// consistent whenever it is cut off.
//
// The names are not those of OPFS, where moving a directory, or a file over
// another, is not everywhere possible, let alone atomic. The bytes of a file
// are in a slot, a file of data/ named by a number, and the tree is a log of
// what was done to it. There are two logs: once one has grown, the tree is
// written whole at the start of the other, which goes on from there. The
// whole one of the higher generation is read. A frame of a log carries its
// checksum, so that one written in part, or left from a generation before,
// ends the reading.
//
// What a file system promises a database holds here: after an fsync, the
// file's bytes, its length and all done to the tree before it are on the
// disk. A slot let go is used again only once the log says so on the disk.
"use strict";

const MAGIC = 0x5346474b, FORMAT = 1, HEADER = 16;
// LOG_STEP is what a log grows by, ahead of what is written: a full disk
// still takes the frames that tell of files deleted.
const LOG_STEP = 1 << 20;
// How many slots stay open, and how many empty ones wait to be used again:
// opening and making a file is what takes long, in Firefox most of all.
const MAX_OPEN = 48, MAX_FREE = 8;
// SETTLE is how long the length of a file no one syncs may wait for the log.
const SETTLE = 200;
const LOCK = "komarugram-go/store";

const crcTable = new Uint32Array(256).map((_, n) => {
	for (let k = 0; k < 8; k++) n = n & 1 ? 0xedb88320 ^ (n >>> 1) : n >>> 1;
	return n;
});
const crc = (bytes, seed) => {
	let c = ~seed;
	for (let i = 0; i < bytes.length; i++) c = crcTable[(c ^ bytes[i]) & 255] ^ (c >>> 8);
	return ~c >>> 0;
};

const fail = (code, what) => Object.assign(new Error(code + ": " + what), { code });
const codeOf = (err) => err.code && typeof err.code === "string" ? err.code : err.name === "QuotaExceededError" ? "ENOSPC" : "EIO";
const sleep = (ms) => new Promise((done) => setTimeout(done, ms));

// Tree is the names, as the log tells them. A node is a directory when it
// has kids; id 1 is the root.
class Tree {
	constructor() {
		this.nodes = new Map([[1, { id: 1, mode: 0o40755, t: Date.now(), kids: new Map() }]]);
		this.next = 2;
	}

	// apply does one record. A record of a node no longer there is of a file
	// deleted while open, and says nothing.
	apply(r) {
		switch (r[0]) {
		case "c": {
			const [, parent, name, id, mode, t] = r;
			const node = { id, mode, t, size: 0, slot: 0 };
			if ((mode & 0o170000) === 0o40000) node.kids = new Map();
			this.nodes.get(parent).kids.set(name, node);
			this.nodes.set(id, node);
			this.next = Math.max(this.next, id + 1);
			break;
		}
		case "u":
			this.nodes.get(r[1]).kids.delete(r[2]);
			break;
		case "r": {
			const from = this.nodes.get(r[1]), node = from.kids.get(r[2]);
			from.kids.delete(r[2]);
			this.nodes.get(r[3]).kids.set(r[4], node);
			break;
		}
		case "s": {
			const node = this.nodes.get(r[1]);
			if (node) [, , node.size, node.t, node.slot] = r;
			break;
		}
		case "m": {
			const node = this.nodes.get(r[1]);
			if (node) [, , node.mode, node.t] = r;
			break;
		}
		default:
			throw fail("EIO", "a record of the kind " + r[0]);
		}
	}

	// list is every node with a name, a directory before what is in it.
	list() {
		const out = [];
		const walk = (dir) => {
			for (const [name, n] of dir.kids) {
				out.push([n.id, dir.id, name, n.mode, n.t, n.size, n.slot]);
				if (n.kids) walk(n);
			}
		};
		walk(this.nodes.get(1));
		return out;
	}

	static from(whole) {
		const tree = new Tree();
		for (const [id, parent, name, mode, t, size, slot] of whole.nodes) {
			tree.apply(["c", parent, name, id, mode, t]);
			if (size || slot) tree.apply(["s", id, size, t, slot]);
		}
		tree.next = Math.max(tree.next, whole.next);
		return tree;
	}
}

class Store {
	// open reads the store of dir, a directory of OPFS, or starts one there.
	static async open(dir) {
		const s = new Store();
		s.data = await dir.getDirectoryHandle("data", { create: true });
		s.logs = [];
		for (const name of ["log0", "log1"]) s.logs.push(await Store.handle(dir, name));
		s.encoder = new TextEncoder();
		// The nodes whose length the log does not know yet, the frames it
		// had no room for, and the slots to let go after the next flush.
		s.unsized = new Set();
		s.unwritten = [];
		s.garbage = [];
		s.slots = new Map();
		s.free = [];
		s.uses = 0;
		// unflushed is set while anything done is not on the disk for sure.
		s.unflushed = false;

		const found = [];
		for await (const name of s.data.keys()) found.push(Number(name));
		const read = s.logs.map((log) => Store.read(log));
		const good = read.map((r, i) => [r, i]).filter(([r]) => r.tree).sort((a, b) => b[0].gen - a[0].gen);
		if (good.length === 0) {
			if (read.some((r) => r.newer)) throw fail("EVERSION", "the store is of a newer version");
			if (found.length > 0) throw fail("ECORRUPT", "the store's list of files cannot be read");
			s.tree = new Tree();
			s.log = 1;
			s.gen = 0;
			s.compact();
		} else {
			const [r, i] = good[0];
			if (read.some((o) => o.newer && o.gen > r.gen)) throw fail("EVERSION", "the store is of a newer version");
			s.tree = r.tree;
			s.log = i;
			s.gen = r.gen;
			s.at = r.end;
			s.whole = r.whole;
			// What follows the last good frame was cut off as it was written.
		}
		s.nextSlot = 1;
		const used = new Set();
		for (const n of s.tree.nodes.values()) if (n.slot) used.add(n.slot);
		for (const slot of [...found, ...used]) s.nextSlot = Math.max(s.nextSlot, slot + 1);
		for (const slot of found) if (!used.has(slot)) await s.release(slot);
		return s;
	}

	// handle opens a file for this worker alone. The worker of a page just
	// left may hold it for a moment more.
	static async handle(dir, name) {
		const file = await dir.getFileHandle(name, { create: true });
		for (let tries = 0; ; tries++) {
			try {
				return await file.createSyncAccessHandle();
			} catch (err) {
				if (err.name !== "NoModificationAllowedError" || tries === 50) throw err;
				await sleep(100);
			}
		}
	}

	// read reads a log to its last good frame.
	static read(log) {
		const size = log.getSize(), bytes = new Uint8Array(size), view = new DataView(bytes.buffer);
		log.read(bytes, { at: 0 });
		if (size < HEADER || view.getUint32(0, true) !== MAGIC || view.getUint32(12, true) !== crc(bytes.subarray(0, 12), 0)) return {};
		const gen = view.getUint32(8, true);
		if (view.getUint32(4, true) !== FORMAT) return { newer: true, gen };
		const decoder = new TextDecoder();
		let at = HEADER, tree = null, whole = 0;
		while (at + 8 <= size) {
			const n = view.getUint32(at, true);
			if (n === 0 || at + 8 + n > size) break;
			const body = bytes.subarray(at + 8, at + 8 + n);
			if (crc(body, gen) !== view.getUint32(at + 4, true)) break;
			const frame = JSON.parse(decoder.decode(body));
			at += 8 + n;
			if (tree) {
				tree.apply(frame);
			} else {
				tree = Tree.from(frame);
				whole = at;
			}
		}
		return { gen, tree, end: at, whole };
	}

	frame(value, gen) {
		const body = this.encoder.encode(JSON.stringify(value));
		const out = new Uint8Array(8 + body.length), view = new DataView(out.buffer);
		view.setUint32(0, body.length, true);
		view.setUint32(4, crc(body, gen), true);
		out.set(body, 8);
		return out;
	}

	// put writes bytes to a log, grown ahead of them. The zeros after them
	// end the reading, and so does what was there before.
	static put(log, bytes, at) {
		const end = at + bytes.length;
		if (end > log.getSize()) log.truncate(Math.ceil(end / LOG_STEP) * LOG_STEP);
		if (log.write(bytes, { at }) < bytes.length) throw fail("ENOSPC", "the log");
	}

	// compact starts the other log with the whole tree.
	compact() {
		const gen = this.gen + 1, log = this.logs[1 - this.log];
		const header = new Uint8Array(HEADER), view = new DataView(header.buffer);
		view.setUint32(0, MAGIC, true);
		view.setUint32(4, FORMAT, true);
		view.setUint32(8, gen, true);
		view.setUint32(12, crc(header.subarray(0, 12), 0), true);
		const whole = this.frame({ next: this.tree.next, nodes: this.tree.list() }, gen);
		// The header goes last: until then the log is of no generation.
		Store.put(log, new Uint8Array(HEADER), 0);
		Store.put(log, whole, HEADER);
		log.flush();
		Store.put(log, header, 0);
		log.flush();
		this.log = 1 - this.log;
		this.gen = gen;
		this.whole = this.at = HEADER + whole.length;
		// The whole tree has them.
		this.unwritten = [];
	}

	// record does r to the tree and writes it to the log.
	record(r) {
		this.sizes();
		this.tree.apply(r);
		this.append(r);
	}

	append(r) {
		this.unwritten.push(r);
		this.write();
	}

	// write writes the records the log lacks. On a full disk they wait, in
	// their order, for what comes next.
	write() {
		if (this.unwritten.length === 0) return;
		if (this.at > Math.max(LOG_STEP, 4 * this.whole)) {
			try {
				this.compact();
				return;
			} catch (err) {
				if (codeOf(err) !== "ENOSPC") throw err;
			}
		}
		try {
			while (this.unwritten.length > 0) {
				const f = this.frame(this.unwritten[0], this.gen);
				Store.put(this.logs[this.log], f, this.at);
				this.at += f.length;
				this.unwritten.shift();
			}
		} catch (err) {
			if (codeOf(err) !== "ENOSPC") throw err;
			// The other log has its room from before.
			this.compact();
		}
	}

	// sizes tells the log the lengths of the files written since.
	sizes() {
		if (this.unsized.size === 0) return;
		const nodes = [...this.unsized];
		this.unsized.clear();
		for (const n of nodes) this.unwritten.push(["s", n.id, n.size, n.t, n.slot]);
		this.write();
	}

	// flush puts the log on the disk, and lets go of the slots it freed. The
	// bytes go before it, so that it tells of no file whose bytes are not
	// there: a file written and put in the place of another, with no fsync
	// between, is the old one or the new one.
	async flush() {
		this.flushFiles();
		this.sizes();
		this.write();
		this.logs[this.log].flush();
		this.unflushed = false;
		const garbage = this.garbage;
		this.garbage = [];
		for (const slot of garbage) await this.release(slot);
	}

	flushFiles() {
		for (const s of this.slots.values()) {
			if (!s.dirty) continue;
			s.h.flush();
			s.dirty = false;
		}
	}

	// release empties a slot, for another file or to be deleted. It is empty
	// on the disk too before another file takes it: cut off before its own
	// bytes are there, that file would else show those of the old one, and a
	// database's journal of a transaction long done would undo it.
	async release(slot) {
		const s = await this.slot(slot);
		s.h.truncate(0);
		s.dirty = false;
		if (this.free.length < MAX_FREE) {
			s.h.flush();
			this.free.push(slot);
			return;
		}
		s.h.close();
		this.slots.delete(slot);
		await this.data.removeEntry(String(slot));
	}

	// slot is the open file of a slot.
	async slot(number) {
		let s = this.slots.get(number);
		if (!s) {
			if (this.slots.size >= MAX_OPEN) {
				let oldest, which;
				for (const [k, v] of this.slots) if (!oldest || v.used < oldest.used) [which, oldest] = [k, v];
				if (oldest.dirty) oldest.h.flush();
				oldest.h.close();
				this.slots.delete(which);
			}
			s = { h: await Store.handle(this.data, String(number)), dirty: false, used: 0 };
			this.slots.set(number, s);
		}
		s.used = ++this.uses;
		return s;
	}

	node(id) {
		const n = this.tree.nodes.get(id);
		if (!n) throw fail("EIO", "no file " + id);
		return n;
	}

	// file is the node to write to and its slot, taken now if it has none.
	async file(id) {
		const n = this.node(id);
		if (!n.slot) n.slot = this.free.pop() || this.nextSlot++;
		return [n, await this.slot(n.slot)];
	}

	changed(n, size, t) {
		n.size = size;
		n.t = t;
		this.unsized.add(n);
	}

	async write_(m) {
		const [n, s] = await this.file(m.i);
		s.dirty = true;
		if (s.h.write(m.b, { at: m.at }) < m.b.length) throw fail("ENOSPC", "write");
		this.changed(n, Math.max(n.size, m.at + m.b.length), m.t);
	}

	async do(m) {
		if (m.k !== "read" && m.k !== "sync" && m.k !== "pass") this.unflushed = true;
		switch (m.k) {
		case "tree":
			// The system may write the log before the files: a file must not
			// take another's name with its bytes not there.
			if (m.r[0] === "r") this.flushFiles();
			this.record(m.r);
			return;
		case "write":
			return this.write_(m);
		case "truncate": {
			const [n, s] = await this.file(m.i);
			s.dirty = true;
			s.h.truncate(m.size);
			this.changed(n, m.size, m.t);
			return;
		}
		case "read": {
			const n = this.node(m.i), b = new Uint8Array(m.n);
			// What the disk lost of a file no one synced reads as zeros.
			if (n.slot) (await this.slot(n.slot)).h.read(b, { at: m.at });
			return b;
		}
		case "sync":
			return this.flush();
		case "gone": {
			// No name and no descriptor leads to it any more.
			const n = this.tree.nodes.get(m.i);
			this.tree.nodes.delete(m.i);
			this.unsized.delete(n);
			if (n && n.slot) this.garbage.push(n.slot);
			return;
		}
		case "pass":
			return;
		}
		throw fail("EIO", "a request of the kind " + m.k);
	}
}

// serve carries out the page's messages one after another.
const serve = (store, port) => {
	const queue = [];
	let running = false, timer = 0;
	const settle = async () => {
		timer = 0;
		if (running) return arm();
		running = true;
		try {
			await store.flush();
		} catch (err) {
			console.warn("komarugram: the store: " + err);
		}
		running = false;
		if (queue.length > 0) run();
	};
	const arm = () => {
		if (!timer && store.unflushed) timer = setTimeout(settle, SETTLE);
	};
	const run = async () => {
		running = true;
		while (queue.length > 0) {
			const m = queue.shift();
			try {
				const result = await store.do(m);
				if (m.id) port.postMessage({ id: m.id, result }, result ? [result.buffer] : []);
			} catch (err) {
				port.postMessage({ id: m.id, i: m.i, code: codeOf(err), error: String(err) });
			}
		}
		running = false;
		arm();
	};
	port.onmessage = (event) => {
		queue.push(event.data);
		if (!running) run();
	};
};

// own takes the store for this worker until it ends: two clients would write
// over each other. A page just left lets go a moment later.
const own = async () => {
	for (let tries = 0; tries < 12; tries++) {
		const got = await new Promise((done, broken) => {
			navigator.locks.request(LOCK, { ifAvailable: true }, (lock) => {
				done(!!lock);
				return lock ? new Promise(() => {}) : undefined;
			}).catch(broken);
		});
		if (got) return;
		await sleep(250);
	}
	throw fail("EBUSY", "the store is open in another tab");
};

const DIRECTORY = "komarugram";

if (typeof WorkerGlobalScope !== "undefined") {
	self.onmessage = async ({ data }) => {
		try {
			if (!navigator.locks || !navigator.storage?.getDirectory || typeof FileSystemSyncAccessHandle === "undefined") {
				throw fail("ENOSYS", "the browser has no file system for the page");
			}
			// A private window may have the interface and refuse it.
			const root = await navigator.storage.getDirectory().catch((err) => { throw fail("ENOSYS", err); });
			await own();
			if (data.erase) await root.removeEntry(DIRECTORY, { recursive: true }).catch((err) => {
				if (err.name !== "NotFoundError") throw err;
			});
			const store = await Store.open(await root.getDirectoryHandle(DIRECTORY, { create: true }));
			serve(store, self);
			postMessage({ next: store.tree.next, nodes: store.tree.list() });
		} catch (err) {
			postMessage({ code: codeOf(err), error: String(err) });
		}
	};
}
