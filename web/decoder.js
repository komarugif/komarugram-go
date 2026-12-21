// SPDX-License-Identifier: Unlicense OR MIT

// Only packaged or digest-checked decoders reach this worker. No filesystem,
// process environment, account keys or networking are passed to a module.
"use strict";
const instances = new Map();
const reads = new Map();
const badFD = () => 8;
function imports(state, module, file) {
	const memory = () => state.exports.memory.buffer;
	const wasi = {
		fd_close: badFD, fd_read: badFD, fd_write: badFD, fd_seek: badFD,
		fd_fdstat_get: badFD, fd_fdstat_set_flags: badFD, fd_prestat_get: badFD,
		fd_prestat_dir_name: badFD, path_open: badFD,
		proc_exit(code) { throw new Error("decoder exited " + code); },
		environ_sizes_get(count, size) {
			const v = new DataView(memory());
			v.setUint32(count, 0, true);
			v.setUint32(size, 0, true);
			return 0;
		},
		environ_get() { return 0; },
		clock_time_get(clock, precision, out) {
			new DataView(memory()).setBigUint64(out, 0n, true);
			return 0;
		},
	};
	const result = {wasi_snapshot_preview1: wasi};
	if (!WebAssembly.Module.imports(module).some(i => i.module === "host")) return result;

	// dr_libs calls host.read synchronously. JS Promise Integration suspends
	// only this instance while Go fetches a range. Older browsers get a
	// bounded snapshot for small files.
	function copy(at, bytes) {
		if (!bytes) return -1;
		new Uint8Array(memory(), at >>> 0, bytes.length).set(bytes);
		return bytes.length;
	}
	if (file) {
		result.host = {read(offset, at, n) {
			if (offset < 0n || n < 0) return -1;
			return copy(at, file.subarray(Number(offset), Number(offset) + n));
		}};
	} else {
		state.suspending = true;
		result.host = {read: new WebAssembly.Suspending(async (offset, at, length) => {
			if (offset < 0n || offset > BigInt(Number.MAX_SAFE_INTEGER) || length < 0) return -1;
			const bytes = await new Promise(resolve => {
				reads.set(state.serial, resolve);
				postMessage({serial: state.serial, read: true, offset: Number(offset), length});
			});
			return copy(at, bytes);
		})};
	}
	return result;
}

// Decode and pack the three planes in one worker turn. Never transfer the
// module's own memory or allocate a frame before checking its dimensions.
function vp9(ex, {bytes, handle, maxSide}) {
	const packet = ex.vpxw_alloc(bytes.length) >>> 0;
	if (!packet) throw new Error("vp9: sandbox out of memory");
	try {
		new Uint8Array(ex.memory.buffer, packet, bytes.length).set(bytes);
		const status = ex.vpxw_decode(handle, packet, bytes.length);
		if (status) throw new Error("vp9: decode failed with status " + status);
		const width = ex.vpxw_width(handle), height = ex.vpxw_height(handle);
		if (ex.vpxw_subsampling(handle) !== 11) throw new Error("vp9: unsupported chroma subsampling");
		const pixels = packYUV(ex, handle, width, height, maxSide, 1, ex.vpxw_plane, ex.vpxw_stride);
		return {bytes: pixels, width, height};
	} finally {
		ex.vpxw_dealloc(packet);
	}
}

function packYUV(ex, handle, width, height, maxSide, chroma, planeAt, strideAt) {
	if (width <= 0 || height <= 0 || width > maxSide || height > maxSide) {
		throw new Error("video: frame size over the limit");
	}
	const cw = chroma === 3 ? width : Math.ceil(width / 2);
	const ch = chroma === 1 ? Math.ceil(height / 2) : height;
	const pixels = new Uint8Array(width * height + 2 * cw * ch);
	let offset = 0;
	for (let plane = 0; plane < 3; plane++) {
		const ptr = planeAt(handle, plane) >>> 0, stride = strideAt(handle, plane);
		const w = plane ? cw : width, h = plane ? ch : height;
		if (!ptr || stride < w) throw new Error("video: invalid plane");
		const src = new Uint8Array(ex.memory.buffer, ptr, (h - 1) * stride + w);
		if (stride === w) {
			pixels.set(src, offset);
			offset += src.length;
			continue;
		}
		for (let row = 0; row < h; row++) {
			pixels.set(src.subarray(row * stride, row * stride + w), offset);
			offset += w;
		}
	}
	return pixels;
}

// Drain available pictures before sending another sample. Only consume
// the offered packet on EAGAIN. Keep the end marker distinct from a poll.
function avc(ex, {handle, bytes, maxSide, chroma}) {
	const again = 1, eof = 2;
	let status = ex.h264w_receive(handle);
	let consumed = false;
	if (status === again) {
		if (!bytes) throw new Error("h264: decoder requested input after the end");
		let ptr = 0;
		if (bytes.length) {
			ptr = ex.h264w_alloc(bytes.length) >>> 0;
			if (!ptr) throw new Error("h264: sandbox out of memory");
		}
		try {
			if (ptr) new Uint8Array(ex.memory.buffer, ptr, bytes.length).set(bytes);
			const sent = ex.h264w_send(handle, ptr, bytes.length);
			if (sent === again || (sent === eof && ptr)) throw new Error("h264: decoder takes no samples");
			if (!ptr && sent !== 0 && sent !== eof) return {status: sent, consumed: true};
			// As on desktop, let FFmpeg conceal a damaged input sample.
			consumed = true;
		} finally {
			if (ptr) ex.h264w_dealloc(ptr);
		}
		status = ex.h264w_receive(handle);
	}
	if (status) return {status, consumed};
	const width = ex.h264w_width(handle), height = ex.h264w_height(handle);
	const is420 = ex.h264w_yuv420(handle) === 1;
	if (!is420 && chroma !== 2 && chroma !== 3) throw new Error("h264: unsupported chroma format");
	const pixels = packYUV(ex, handle, width, height, maxSide, is420 ? 1 : chroma, ex.h264w_plane, ex.h264w_stride);
	return {bytes: pixels, width, height, is420, status, consumed};
}

// Transfer only the samples produced, never a view of module memory.
// Opus and AAC return sample counts. dr_libs returns interleaved frames.
async function pcm(state, {codec, handle, bytes, input, output, limit, channels}) {
	const ex = state.exports;
	let count;
	if (codec === "dr") {
		const frames = state.suspending ? await WebAssembly.promising(ex.drw_read)(handle) : ex.drw_read(handle);
		if (frames <= 0) return {};
		if (frames > limit) throw new Error("drdec: invalid frame count");
		count = frames * channels;
		output = ex.drw_pcm(handle) >>> 0;
	} else {
		new Uint8Array(ex.memory.buffer, input, bytes.length).set(bytes);
		if (codec === "opus") {
			count = ex.opusw_decode(handle, input, bytes.length, output, limit);
			if (count < 0 || count > limit) throw new Error("opus: decode failed with status " + count);
		} else if (codec === "aac") {
			count = ex.aacw_decode(handle, input, bytes.length, output);
			// A broken unit is concealed by Go using its duration.
			if (count <= 0 || count > limit) return {};
		} else {
			throw new Error("unknown audio codec");
		}
	}
	if (!output) throw new Error("decoder returned no samples");
	return {bytes: new Uint8Array(ex.memory.buffer, output, count * 2).slice()};
}

async function run(msg) {
	const {id, op, module, name, args, serial} = msg;
	if (op === "close") {
		instances.get(id)?.voice?.close();
		instances.delete(id);
		return {};
	}
	let state = instances.get(id);
	if (op === "open") {
		state = {serial};
		const instance = await WebAssembly.instantiate(module, imports(state, module, msg.file));
		state.exports = instance.exports;
		for (const start of msg.start) state.exports[start]?.();
		instances.set(id, state);
	}
	const ex = state.exports;
	const reply = {};
	switch (op) {
	case "lottie": {
		const {handle, index, width, height} = msg;
		const ptr = ex.tlottie_render(handle, index, width, height, 1) >>> 0;
		if (!ptr) throw new Error("tlottie returned no frame");
		// Transfer only the frame, premultiplied for Gio. Leave the module's
		// straight-alpha output intact in case it reuses a cached raster.
		const pixels = new Uint8Array(ex.memory.buffer, ptr, width * height * 4).slice();
		for (let i = 0; i < pixels.length; i += 4) {
			const alpha = pixels[i + 3];
			if (alpha === 255) continue;
			pixels[i] = pixels[i] * alpha / 255;
			pixels[i + 1] = pixels[i + 1] * alpha / 255;
			pixels[i + 2] = pixels[i + 2] * alpha / 255;
		}
		reply.bytes = pixels;
		break;
	}
	case "voice": {
		// Transfer mono 48 kHz PCM straight to the worklet. Each seek
		// replaces the channel so stale samples cannot enter a new queue.
		const {input, output, handle, limit, packets, skip, count, port} = msg;
		if (port) {
			state.voice?.close();
			state.voice = port;
			ex.opusw_reset(handle);
		}
		const samples = new Int16Array(count);
		let discard = skip, written = 0;
		for (const bytes of packets) {
			new Uint8Array(ex.memory.buffer, input, bytes.length).set(bytes);
			const n = ex.opusw_decode(handle, input, bytes.length, output, limit);
			if (n <= 0 || n > limit) throw new Error("opus: invalid voice packet");
			const start = Math.min(n, discard);
			discard -= start;
			const take = Math.min(count - written, n - start);
			samples.set(new Int16Array(ex.memory.buffer, output + 2 * start, take), written);
			written += take;
		}
		if (written !== count) throw new Error("opus: short voice batch");
		state.voice.postMessage(samples, [samples.buffer]);
		break;
	}
	case "avc":
		Object.assign(reply, avc(ex, msg));
		break;
	case "pcm":
		state.serial = serial;
		Object.assign(reply, await pcm(state, msg));
		break;
	case "vp9":
		Object.assign(reply, vp9(ex, msg));
		break;
	case "read":
		reply.bytes = new Uint8Array(ex.memory.buffer, msg.at, msg.length).slice();
		break;
	case "write":
		new Uint8Array(ex.memory.buffer, msg.at, msg.bytes.length).set(msg.bytes);
		break;
	case "call": {
		state.serial = serial;
		const fn = ex[name];
		// All other parameters are i32. Go passes the raw bits of floats
		// and decimal strings for i64 so the JS bridge loses no precision.
		if (name === "drw_open" || name === "drw_seek" || name === "vpxe_encode") args[1] = BigInt(args[1]);
		let value = state.suspending ? await WebAssembly.promising(fn)(...args) : fn(...args);
		if (name === "tlottie_frame_rate") value = new Uint32Array(new Float32Array([value]).buffer)[0];
		if (typeof value === "bigint") reply.value = BigInt.asUintN(64, value).toString();
		else if (value !== undefined) reply.value = value >>> 0;
		break;
	}
	}
	reply.size = ex.memory?.buffer.byteLength || 0;
	return reply;
}

onmessage = async ({data}) => {
	const {serial} = data;
	if (!data.op && "bytes" in data) {
		reads.get(serial)?.(data.bytes);
		reads.delete(serial);
		return;
	}
	try {
		const result = await run(data);
		postMessage({serial, ...result}, result.bytes ? [result.bytes.buffer] : []);
	} catch (err) {
		instances.get(data.id)?.voice?.close();
		instances.delete(data.id);
		postMessage({serial, error: String(err)});
	}
};
