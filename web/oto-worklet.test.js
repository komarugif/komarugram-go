// SPDX-License-Identifier: Unlicense OR MIT

// node --test web/oto-worklet.test.js
const { test } = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const vm = require("node:vm");

function stereo() {
	const reports = [];
	let Processor;
	vm.runInNewContext(readFileSync(join(__dirname, "oto-worklet.js"), "utf8"), {
		AudioWorkletProcessor: class {
			port = {postMessage: data => reports.push([...data])};
		},
		registerProcessor(name, ctor) {
			if (name === "komarugram-stereo") Processor = ctor;
		},
	});
	const node = new Processor();
	const send = data => node.port.onmessage({data});
	const block = (samples, from, to, generation = 0) =>
		send({pcm: Int16Array.from(samples).buffer, from, to, generation});
	const render = n => {
		const channels = [new Float32Array(n), new Float32Array(n)];
		assert.ok(node.process([], [channels]));
		return channels.map(c => [...c]);
	};
	return {send, block, render, reports};
}

test("stereo plays across blocks, pauses immediately and finishes only after draining", () => {
	const {send, block, render, reports} = stereo();
	block([16384, -8192, 8192, 0], 0, 4);
	block([0, 16384], 4, 6);
	send({eof: true, generation: 0});
	send({playing: true});
	send({volume: 0.5});
	assert.deepEqual(render(1), [[0.25], [-0.125]]);
	send({playing: false});
	assert.deepEqual(render(1), [[0], [0]]);
	assert.deepEqual(reports, [[0, 2, 1, false]]);
	send({playing: true});
	assert.deepEqual(render(3), [[0.125, 0, 0], [0, 0.25, 0]]);
	assert.deepEqual(reports.at(-1), [0, 6, 3, true]);
});

test("a seek discards partial blocks, late samples and the previous end marker", () => {
	const {send, block, render, reports} = stereo();
	send({playing: true});
	block([1, 2, 3, 4], 0, 2);
	render(1);
	send({clear: true, position: 100, generation: 1});
	block([5, 6], 2, 3);
	send({eof: true, generation: 0});
	assert.deepEqual(render(1), [[0], [0]]);
	assert.deepEqual(reports, []);
	block([8192, -8192], 100, 101, 1);
	assert.deepEqual(render(1), [[0.25], [-0.25]]);
	assert.deepEqual(reports.at(-1), [1, 101, 1, false]);
	send({eof: true, generation: 1});
	assert.deepEqual(reports.at(-1), [1, 101, 1, true]);
});

test("queued music survives a 64 ms stall and underruns never advance the track", () => {
	const {send, block, render, reports} = stereo();
	send({playing: true});
	for (let i = 0; i < 6; i++) {
		block(new Int16Array(4096).fill(16384), i*2048, (i+1)*2048);
	}
	// No replies from the page during the stall.
	for (let i = 0; i < 24; i++) assert.ok(render(128)[0].every(v => v === 0.5));
	assert.ok(reports.length > 0);
	render(12288 - 3072);
	render(128);
	assert.deepEqual(reports.at(-1), [0, 12288, 12288, false]);
	// A transition delay consumes output frames at a fixed source position.
	block([0, 0], 12288, 12288);
	render(128);
	assert.deepEqual(reports.at(-1), [0, 12288, 12289, false]);
});

test("direct Opus keeps both channels in sync and drains the last partial packet", () => {
	const {send, render, reports} = stereo();
	const input = {close() {}};
	send({input, generation: 0, position: 100, samples: 103});
	send({playing: true});
	input.onmessage({data: Int16Array.of(8192, -16384)});
	assert.deepEqual(render(2), [[0.25, -0.5], [0.25, -0.5]]);
	assert.deepEqual(reports.at(-1), [0, 102, 2, false]);
	input.onmessage({data: Int16Array.of(16384)});
	assert.deepEqual(render(2), [[0.5, 0], [0.5, 0]]);
	assert.deepEqual(reports.at(-1), [0, 103, 3, true]);
});

test("changing voice speed drops late decoder packets and keeps the same output", () => {
	const {send, block, render, reports} = stereo();
	let closed = false;
	const input = {close() { closed = true; }};
	send({playing: true});
	send({input, generation: 0, position: 0, samples: 4});
	input.onmessage({data: Int16Array.of(1, 2)});
	render(1);
	send({clear: true, position: 1, generation: 1});
	assert.ok(closed);
	input.onmessage({data: Int16Array.of(3, 4)});
	block([8192, 8192, -8192, -8192], 1, 4, 1);
	send({eof: true, generation: 1});
	assert.deepEqual(render(2), [[0.25, -0.25], [0.25, -0.25]]);
	assert.deepEqual(reports.at(-1), [1, 4, 2, true]);
});
