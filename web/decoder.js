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
		if (width <= 0 || height <= 0 || width > maxSide || height > maxSide) {
			throw new Error("vp9: frame size over the limit");
		}
		const cw = Math.ceil(width / 2), ch = Math.ceil(height / 2);
		const pixels = new Uint8Array(width * height + 2 * cw * ch);
		let offset = 0;
		for (let plane = 0; plane < 3; plane++) {
			const ptr = ex.vpxw_plane(handle, plane) >>> 0, stride = ex.vpxw_stride(handle, plane);
			const w = plane ? cw : width, h = plane ? ch : height;
			if (!ptr || stride < w) throw new Error("vp9: invalid plane");
			const src = new Uint8Array(ex.memory.buffer, ptr, (h - 1) * stride + w);
			for (let row = 0; row < h; row++) {
				pixels.set(src.subarray(row * stride, row * stride + w), offset);
				offset += w;
			}
		}
		return {bytes: pixels, width, height};
	} finally {
		ex.vpxw_dealloc(packet);
	}
}

async function run(msg) {
	const {id, op, module, name, args, serial} = msg;
	if (op === "close") {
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
		instances.delete(data.id);
		postMessage({serial, error: String(err)});
	}
};
