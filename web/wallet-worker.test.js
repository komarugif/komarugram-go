// SPDX-License-Identifier: Unlicense OR MIT

// The wallet's worker over a small module made here, driven as engine_js.go
// drives it. node --test web/wallet-worker.test.js
const { test } = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const { webcrypto } = require("node:crypto");
const vm = require("node:vm");

const section = (id, ...body) => [id, body.length, ...body];
const name = (text) => [text.length, ...Buffer.from(text)];
const I32 = 0x7f, LOAD = [0x28, 2, 0], STORE = [0x36, 2, 0], ADD = 0x6a;
const num = (n) => n < 64 ? [0x41, n] : [0x41, (n & 0x7f) | 0x80, n >> 7]; // up to 8191

// go counts its runs at 0, takes 8 random bytes at 16, asks the host about
// 100 and 200, and answers the sum of the answers.
const go = [
	0, // locals
	...num(0), ...num(0), ...LOAD, ...num(1), ADD, ...STORE,
	...num(16), ...num(8), 0x10, 1, 0x1a,
	...num(32), ...num(100), 0x10, 0, ...STORE,
	...num(36), ...num(200), 0x10, 0, ...STORE,
	...num(32), ...LOAD, ...num(36), ...LOAD, ADD, 0x0b,
];
const module_ = new WebAssembly.Module(new Uint8Array([
	0, 0x61, 0x73, 0x6d, 1, 0, 0, 0,
	...section(1, 3, 0x60, 1, I32, 1, I32, 0x60, 2, I32, I32, 1, I32, 0x60, 0, 1, I32),
	...section(2, 2, ...name("host"), ...name("ask"), 0, 0,
		...name("wasi_snapshot_preview1"), ...name("random_get"), 0, 1),
	...section(3, 1, 2),
	...section(5, 1, 0, 1),
	...section(7, 2, ...name("memory"), 2, 0, ...name("go"), 0, 2),
	...section(10, 1, go.length, ...go),
]));

const start = async () => {
	let told, id = 0;
	const context = vm.createContext({ WebAssembly, crypto: webcrypto, performance, postMessage: (m) => told(m) });
	vm.runInContext(readFileSync(join(__dirname, "wallet-worker.js"), "utf8"), context);
	const ask = (op, m = {}) => new Promise((done) => {
		told = done;
		context.onmessage({ data: { id: ++id, op, ...m } });
	});
	const opened = await ask("open", { module: module_ });
	assert.deepEqual([...opened.exports], ["go"]);
	return ask;
};

test("a call made again asks for each thing once", async () => {
	const ask = await start();
	const first = await ask("call", { name: "go", args: [] });
	assert.equal(first.host, "ask");
	assert.deepEqual([...first.args], [100]);
	const random = Buffer.from((await ask("read", { at: 16, length: 8 })).bytes);
	const second = await ask("answer", { value: 5 });
	assert.deepEqual([...second.args], [200]);
	const end = await ask("answer", { value: 7 });
	assert.equal(end.host, undefined);
	assert.equal(end.value, 12);
	const memory = Buffer.from((await ask("read", { at: 0, length: 24 })).bytes);
	assert.equal(memory.readUInt32LE(0), 1, "the runs before left something in the memory");
	assert.deepEqual(memory.subarray(16), random, "the engine was given other randomness");
	assert.notDeepEqual(random, Buffer.alloc(8));
});

test("what the client writes for an answer is there in every run, and wiped after", async () => {
	const ask = await start();
	await ask("call", { name: "go", args: [] });
	const secret = new Uint8Array([1, 2, 3]);
	assert.equal((await ask("write", { at: 64, bytes: secret })).ok, true);
	await ask("answer", { value: 0 });
	assert.deepEqual([...(await ask("read", { at: 64, length: 3 })).bytes], [1, 2, 3]);
	await ask("answer", { value: 0 });
	assert.deepEqual([...secret], [0, 0, 0]);
	assert.deepEqual([...(await ask("read", { at: 64, length: 3 })).bytes], [1, 2, 3]);
	await ask("wipe", { at: 64, length: 3 });
	assert.deepEqual([...(await ask("read", { at: 64, length: 3 })).bytes], [0, 0, 0]);
	assert.equal((await ask("write", { at: 65535, bytes: new Uint8Array(2) })).ok, false);
	assert.equal((await ask("read", { at: 65535, length: 2 })).bytes, undefined);
});

test("a call within a call ends the engine", async () => {
	const ask = await start();
	await ask("call", { name: "go", args: [] });
	assert.match((await ask("call", { name: "go", args: [] })).error, /within a call/);
});
