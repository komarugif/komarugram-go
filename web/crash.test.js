// SPDX-License-Identifier: Unlicense OR MIT

// node --test web/crash.test.js
const { test } = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const vm = require("node:vm");

function page() {
	const context = vm.createContext({ TextDecoder, Blob, clearTimeout });
	for (const file of ["memfs.js", "crash.js"]) {
		vm.runInContext(readFileSync(join(__dirname, file), "utf8"), context);
	}
	const go = { _scheduledTimeouts: new Map(), _resume() { assert.fail("late resume"); } };
	const instance = { exports: { mem: new WebAssembly.Memory({ initial: 1 }) } };
	const exits = [];
	const run = () => context.runClient(go, instance, (code, report) => exits.push({ code, report }));
	return { go, instance, run, exits, fs: context.fs };
}

test("preserves a split fatal header through ring wrap and a long dump", async () => {
	const { go, run, exits, fs, instance } = page();
	go.run = () => {
		fs.writeSync(1, Buffer.from("stdout only\n"));
		fs.writeSync(2, Buffer.from("x".repeat(2200000) + "\ncontext\nfat"));
		const data = Buffer.from("al error: сбой\n");
		fs.writeSync(2, data);
		data.fill(0);
		fs.writeSync(2, Buffer.from("frame\n".repeat(400000)));
		instance.exports.mem.grow(1);
		go.exit(2);
	};
	await run();
	const text = await exits[0].report.text();
	assert.match(text, /Go exit code: 2\nWASM linear memory \(bytes\): 131072/);
	assert.match(text, /context\nfatal error: сбой\nframe/);
	assert.match(text, /\[dump truncated\]/);
	assert.ok(exits[0].report.size < 2100000);
});

test("exit clears retries and ignores late callbacks", async () => {
	const { go, run, exits, fs } = page();
	go._scheduledTimeouts.set(1, setTimeout(() => assert.fail("late timer"), 0));
	go.run = () => go.exit(0);
	await run();
	go._resume();
	assert.equal(go._scheduledTimeouts.size, 0);
	assert.equal(fs.onStderr, undefined);
	assert.deepEqual(exits, [{ code: 0, report: undefined }]);
});

for (const stage of ["run", "resume"]) {
	test("traps during " + stage + " produce a single report", async () => {
		const { go, run, exits, fs } = page();
		const trap = () => {
			fs.writeSync(1, Buffer.from("stdout only\n"));
			fs.writeSync(2, Buffer.from("unfinished line"));
			throw new WebAssembly.RuntimeError("test trap");
		};
		go.run = () => {};
		if (stage === "resume") go._resume = trap;
		if (stage === "run") go.run = trap;
		await run();
		go._resume();
		go._resume();
		assert.equal(exits.length, 1);
		const text = await exits[0].report.text();
		assert.match(text, /test trap/);
		assert.doesNotMatch(text, /stdout only/);
		assert.ok(text.endsWith("unfinished line"));
	});
}
