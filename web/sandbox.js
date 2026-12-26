// SPDX-License-Identifier: Unlicense OR MIT

// The page owns deadlines. A timer in a worker cannot interrupt a stuck
// WebAssembly call. Limit the worker count even for a whole grid of emoji.
globalThis.decoderSandbox = (() => {
	"use strict";
	const slots = [null, null];
	let next = 0;
	function pool(index) {
		const worker = new Worker("decoder.js");
		const pending = new Map();
		let serial = 0, dead = false;
		function fail(reason) {
			if (dead) return;
			dead = true;
			worker.terminate();
			slots[index] = null;
			for (const job of pending.values()) {
				clearTimeout(job.timer);
				job.reject(reason);
			}
			pending.clear();
		}
		worker.onerror = event => fail(event.message || "decoder worker unavailable");
		worker.onmessage = ({data}) => {
			const job = pending.get(data.serial);
			if (!job) return;
			// A suspended file read waits for the host, outside the CPU limit.
			clearTimeout(job.timer);
			if (data.read) {
				if (!job.read) return fail("no decoder file source");
				job.read(data.offset, data.length, bytes => {
					if (dead || !pending.has(data.serial)) return;
					job.arm();
					worker.postMessage({serial: data.serial, bytes}, bytes ? [bytes.buffer] : []);
				});
				return;
			}
			pending.delete(data.serial);
			if (data.error) job.reject(data.error);
			else job.resolve(data);
		};
		return (id, timeout, read, request, transfers = []) => new Promise((resolve, reject) => {
			if (dead) return reject("decoder worker stopped");
			const key = ++serial;
			const job = {resolve, reject, read, arm() {
				this.timer = setTimeout(() => fail("decoder timeout"), timeout);
			}};
			worker.postMessage({...request, id, serial: key}, transfers);
			pending.set(key, job);
			job.arm();
		});
	}

	return {
		async open(module, timeout, start, read, file) {
			const id = ++next, index = id % slots.length;
			const send = (slots[index] ??= pool(index)).bind(null, id, timeout, read);
			const {size} = await send({op: "open", module, start, file}, file ? [file.buffer] : []);
			return {
				size,
				lottie(handle, index, width, height) { return send({op: "lottie", handle, index, width, height}); },
				vp9(handle, bytes, maxSide) { return send({op: "vp9", handle, bytes, maxSide}, [bytes.buffer]); },
				voice(handle, input, output, limit, packets, skip, count, port) {
					const transfers = packets.map(p => p.buffer);
					if (port) transfers.push(port);
					return send({op: "voice", handle, input, output, limit, packets, skip, count, port}, transfers);
				},
				pcm(codec, handle, bytes, input, output, limit, channels) {
					return send({op: "pcm", codec, handle, bytes, input, output, limit, channels}, bytes ? [bytes.buffer] : []);
				},
				avc(handle, bytes, maxSide, chroma) {
					return send({op: "avc", handle, bytes, maxSide, chroma}, bytes ? [bytes.buffer] : []);
				},
				call(name, args) { return send({op: "call", name, args}); },
				write(at, bytes) { return send({op: "write", at, bytes}, [bytes.buffer]); },
				read(at, length) { return send({op: "read", at, length}); },
				close() { return send({op: "close"}); },
			};
		},
	};
})();
