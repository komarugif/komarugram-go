// SPDX-License-Identifier: Unlicense OR MIT

// The browser's disk as memfs.js mounts it: what the client keeps, the
// accounts' sessions, the settings, the databases and the media, in the
// site's own storage. store-worker.js does the writing. The messages go to
// it in order and are carried out in that order, so a read sees the writes
// before it though nothing waits for those.
//
// open() gives the disk to mount, or throws an error whose code says why
// there is none: EBUSY, another tab has it; ENOSYS, this browser has none, or
// not here (it takes HTTPS or localhost); ECORRUPT and EVERSION, what is there
// cannot be read by this client.
(() => {
	"use strict";

	// WINDOW is how many bytes may be on their way to the worker before
	// writes wait for it.
	const WINDOW = 8 << 20;
	// BLOB is the largest piece read at once for a download.
	const BLOB = 4 << 20;

	const failure = (code, text) => Object.assign(new Error(text), { code });

	class Disk {
		#worker;
		#asked = new Map();
		#id = 0;
		#onWay = 0;
		#broken = null;

		constructor(worker, { next, nodes }) {
			this.#worker = worker;
			this.next = next;
			this.nodes = nodes;
			// failed is told of a write that failed, by the file's id.
			this.failed = () => {};
			worker.onmessage = ({ data }) => this.#answer(data);
			worker.onerror = (event) => this.#break(event.message);
			worker.onmessageerror = () => this.#break("a message was lost");
		}

		#answer({ id, i, code, error, result }) {
			if (code) console.warn("komarugram: the store: " + error);
			const asked = id && this.#asked.get(id);
			if (asked) {
				this.#asked.delete(id);
				if (code) asked[1](failure(code, error));
				else asked[0](result);
			} else if (code) {
				this.failed(i, failure(code, error));
			}
		}

		#break(why) {
			console.error("komarugram: the store's worker ended: " + why);
			this.#broken = failure("EIO", "the store's worker ended: " + why);
			for (const [, broken] of this.#asked.values()) broken(this.#broken);
			this.#asked.clear();
		}

		#ask(m) {
			if (this.#broken) return Promise.reject(this.#broken);
			return new Promise((done, broken) => {
				m.id = ++this.#id;
				this.#asked.set(m.id, [done, broken]);
				this.#worker.postMessage(m);
			});
		}

		tree(r) { this.#worker.postMessage({ k: "tree", r }); }
		gone(i) { this.#worker.postMessage({ k: "gone", i }); }
		truncate(i, size, t) { this.#worker.postMessage({ k: "truncate", i, size, t }); }
		// write takes b, which is not to be used after.
		write(i, at, b, t) {
			if (this.#broken) throw this.#broken;
			this.#onWay += b.length;
			this.#worker.postMessage({ k: "write", i, at, b, t }, [b.buffer]);
		}
		read(i, at, n) { return this.#ask({ k: "read", i, at, n }); }
		sync(i) { return this.#ask({ k: "sync", i }); }

		// room is a promise of room for more writes, or nothing when there is.
		room() {
			if (this.#onWay < WINDOW) return null;
			this.#onWay = 0;
			return this.#ask({ k: "pass" });
		}

		async blob(i, size, type) {
			const parts = [];
			for (let at = 0; at < size; at += BLOB) parts.push(await this.read(i, at, Math.min(BLOB, size - at)));
			return new Blob(parts, { type });
		}
	}

	globalThis.komarugramStore = {
		// open starts the worker; with erase, what is there goes first.
		async open({ erase = false } = {}) {
			if (!globalThis.isSecureContext || typeof Worker !== "function") {
				throw failure("ENOSYS", "storage needs HTTPS or localhost");
			}
			const worker = new Worker("store-worker.js");
			const first = await new Promise((done, broken) => {
				worker.onmessage = ({ data }) => done(data);
				worker.onerror = (event) => broken(failure("EIO", event.message || "store-worker.js did not start"));
				worker.postMessage({ erase });
			});
			if (first.code) {
				worker.terminate();
				throw failure(first.code, first.error);
			}
			return new Disk(worker, first);
		},

		// persist asks the browser not to delete the site's data for room:
		// Firefox asks the user, the others decide themselves.
		async persist() {
			const storage = navigator.storage;
			if (!storage?.persist) return false;
			return await storage.persisted() || await storage.persist();
		},
	};
})();
