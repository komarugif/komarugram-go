// SPDX-License-Identifier: Unlicense OR MIT

// node --test web/download.test.js
const { test } = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const { promisify } = require("node:util");
const vm = require("node:vm");

test("a download snapshots only written bytes and releases its URL after the click", async () => {
	let blob, clicked, removed, cleanup;
	const context = vm.createContext({
		TextDecoder, Blob, queueMicrotask,
		document: {
			createElement(tag) {
				assert.equal(tag, "a");
				return {
					click() { clicked = [this.href, this.download]; },
					remove() { removed = true; },
				};
			},
			body: { appendChild() {} },
		},
		URL: {
			createObjectURL(b) { blob = b; return "blob:test"; },
			revokeObjectURL(url) { assert.equal(url, "blob:test"); blob = null; },
		},
		setTimeout(fn) { cleanup = fn; },
	});
	vm.runInContext(readFileSync(join(__dirname, "memfs.js"), "utf8"), context);
	const { fs } = context;
	const fd = await promisify(fs.open)("/tmpfile", fs.constants.O_CREAT | fs.constants.O_WRONLY, 0o600);
	fs.writeSync(fd, Buffer.from([0, 255, 7]));
	await promisify(fs.close)(fd);
	fs.download("/tmpfile", "файл.bin");
	await promisify(fs.unlink)("/tmpfile");
	assert.deepEqual(clicked, ["blob:test", "файл.bin"]);
	assert.ok(removed);
	assert.deepEqual([...new Uint8Array(await blob.arrayBuffer())], [0, 255, 7]);
	cleanup();
	assert.equal(blob, null);
	assert.throws(() => fs.download("/tmpfile", "missing"), /ENOENT/);
	assert.throws(() => fs.download("/", "folder"), /EISDIR/);
});
