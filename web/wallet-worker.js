// SPDX-License-Identifier: Unlicense OR MIT

// Runs one wallet engine for internal/messenger/wallet (engine_js.go), which
// starts a worker for each engine and ends it with the engine. Nothing else
// runs here, and the decoders' workers get nothing of what is here.
//
// The engine's imports from "host" are synchronous, and their answers come
// from the client on the page's thread: a request to Telegram, a write to a
// database. A worker cannot wait for those without SharedArrayBuffer, whose
// headers would break the frames of Mini Apps, or JSPI, which Firefox lacks.
// So the call into the engine is made again: an import with no answer yet
// ends it by an exception and the client is asked; then a new instance, with
// the memory as it was before the call, runs the call from its start, and is
// given every answer it was given before. The client is asked for each thing
// once. This holds only if the engine does the same each time, so what else
// it could tell two runs by, the clock and randomness, is among the answers,
// and an engine that asks something different is an error.
//
// The one global of the engine's that changes is its stack pointer, which is
// back at its start between calls, as it is in a new instance
// (TestEngineModuleCanRunAgain in the wallet's tests).
"use strict";

const PAGE = 65536;
// ANSWERS is how many answers one call may take: an engine that asks without
// end is stopped.
const ANSWERS = 10000;

let compiled = null, engine = null;
// call is the call in progress: the memory before it, the answers it was
// given and how many of them this run has taken, and the question the client
// is asked now.
let call = null;
const asked = new Error("the client is asked");

const bytes = () => new Uint8Array(engine.memory.buffer);
const wipe = (...buffers) => { for (const b of buffers) b.fill(0); };
const same = (a, b) => a.length === b.length && a.every((x, i) => x === b[i]);
const range = (at, length) => {
	const all = bytes();
	return at + length <= all.length ? all.subarray(at, at + length) : null;
};

// answer is what an import gives the engine: the answer of a run before, or
// a new one, which live makes here and the client makes where there is none.
function answer(name, args, live) {
	if (!call) throw new Error(name + " outside a call");
	args = args.map((x) => typeof x === "number" ? x >>> 0 : x);
	let known = call.answers[call.taken];
	if (!known) {
		if (call.answers.length >= ANSWERS) throw new Error("the engine asks without end");
		known = { name, args, read: [], write: [], value: 0 };
		if (!live) {
			call.question = known;
			throw asked;
		}
		live(known, ...args);
		call.answers.push(known);
	} else if (known.name !== name || !same(known.args, args) ||
		!known.read.every(({ at, b }) => same(b, range(at, b.length)))) {
		throw new Error("the engine did not repeat its call at " + name);
	}
	call.taken++;
	for (const { at, b } of known.write) range(at, b.length).set(b);
	return known.value;
}

const wasi = {
	random_get: (at, length) => answer("random_get", [at, length], (known, at, length) => {
		const b = new Uint8Array(length);
		for (let i = 0; i < length; i += PAGE) crypto.getRandomValues(b.subarray(i, i + PAGE));
		known.write.push({ at, b });
	}),
	clock_time_get: (clock, precision, at) => answer("clock_time_get", [clock, precision, at], (known, clock, precision, at) => {
		const ms = clock === 0 ? Date.now() : performance.now();
		const b = new Uint8Array(8);
		new DataView(b.buffer).setBigUint64(0, BigInt(Math.round(ms * 1000)) * 1000n, true);
		known.write.push({ at, b });
	}),
	environ_sizes_get(count, size) {
		range(count >>> 0, 4).fill(0);
		range(size >>> 0, 4).fill(0);
		return 0;
	},
	environ_get: () => 0,
	sched_yield: () => 0,
	// What the engine prints, a panic's message, is told to no one: it may
	// quote what the engine was given.
	fd_write(fd, parts, count, wrote) {
		const view = new DataView(engine.memory.buffer);
		let n = 0;
		for (let i = 0; i < count; i++) n += view.getUint32((parts >>> 0) + 8 * i + 4, true);
		view.setUint32(wrote >>> 0, n, true);
		return 0;
	},
	proc_exit(code) { throw new Error("the engine exited with " + code); },
};

// begin makes an instance, with the memory given.
function begin(memory) {
	const host = {};
	for (const { module: from, name } of WebAssembly.Module.imports(compiled)) {
		if (from === "host") host[name] = (...args) => answer(name, args);
	}
	const { exports } = new WebAssembly.Instance(compiled, { host, wasi_snapshot_preview1: wasi });
	engine = exports;
	if (!memory) return;
	const missing = (memory.length - engine.memory.buffer.byteLength) / PAGE;
	if (missing > 0) engine.memory.grow(missing);
	bytes().set(memory);
}

// run runs the call from its start, to its end or to a question.
function run() {
	call.taken = 0;
	let value;
	try {
		value = engine[call.name](...call.args);
	} catch (err) {
		if (err !== asked) throw err;
		return { host: call.question.name, args: call.question.args };
	}
	if (call.taken !== call.answers.length) throw new Error("the engine did not repeat its call");
	forget();
	return { value: value === undefined ? undefined : value >>> 0 };
}

// forget wipes what the call left here: secrets were among the answers.
function forget() {
	if (!call) return;
	wipe(call.before);
	for (const known of call.question ? [...call.answers, call.question] : call.answers) {
		wipe(...known.read.map((r) => r.b), ...known.write.map((w) => w.b));
	}
	call = null;
}

const operations = {
	open({ module }) {
		compiled = module;
		begin();
		return { exports: Object.keys(engine).filter((name) => typeof engine[name] === "function") };
	},
	call({ name, args }) {
		if (call) throw new Error("a call within a call");
		call = { name, args, before: bytes().slice(), answers: [], taken: 0, question: null };
		return run();
	},
	// answer gives the client's answer to the question, and goes on.
	answer({ value }) {
		const known = call.question;
		call.question = null;
		known.value = value;
		call.answers.push(known);
		wipe(bytes());
		begin(call.before);
		return run();
	},
	read({ at, length }) {
		const there = range(at, length);
		if (!there) return {};
		// What the client read of the question has to be the same each time.
		call?.question?.read.push({ at, b: there.slice() });
		return { bytes: there.slice() };
	},
	write({ at, bytes: b }) {
		const there = range(at, b.length);
		if (!there) return { ok: false };
		// A write during a question is a part of its answer.
		if (call?.question) {
			call.question.write.push({ at, b });
		} else {
			there.set(b);
			wipe(b);
		}
		return { ok: true };
	},
	wipe({ at, length }) {
		range(at, length)?.fill(0);
		return {};
	},
	close() {
		forget();
		if (engine) wipe(bytes());
		engine = compiled = null;
		return {};
	},
};

onmessage = ({ data }) => {
	const { id, op } = data;
	try {
		const reply = operations[op](data);
		postMessage({ id, ...reply }, reply.bytes ? [reply.bytes.buffer] : []);
	} catch (err) {
		// The client ends the worker.
		forget();
		postMessage({ id, error: String(err) });
	}
};
