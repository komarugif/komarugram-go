// SPDX-License-Identifier: Unlicense OR MIT

// Plays WebM stickers off the page's thread: the browser decodes VP9
// (WebCodecs), and this worker makes of it the pictures shown. The colours
// and the alpha of a sticker are two streams of plain VP9, so a browser
// needs no support of alpha in WebM. pkg/vp9 asks for the frames.
"use strict";

// ahead is how many frames are made ready before they are asked for.
const ahead = 3;
const stickers = new Map();

// keyframe reads the type of a VP9 packet from its header (6.2).
function keyframe(packet) {
	const bit = i => packet[i >> 3] >> (7 - (i & 7)) & 1;
	const at = bit(2) && bit(3) ? 5 : 4; // profile 3 has a reserved bit
	return !bit(at) && !bit(at + 1);
}

// Sticker plays a loop. A frame is known by its position, which counts on
// from one loop to the next: position p is of packet p % n.
class Sticker {
	constructor({bytes, sizes, maxSide, colors, alphaLimited}) {
		this.packets = [];
		let at = 0;
		const take = n => n ? bytes.subarray(at, at += n) : null;
		for (let i = 0; i < sizes.length; i += 2) {
			this.packets.push({color: take(sizes[i]), alpha: take(sizes[i + 1])});
		}
		this.maxSide = maxSide;
		this.colors = colors;
		this.alphaLimited = alphaLimited;
		this.fed = 0; // the next position to give the decoders
		this.wanted = -1; // the position asked for last
		this.ahead = 0; // more once a second frame is asked for: many show one
		this.request = null; // who waits for it
		this.parts = new Map(); // positions with a stream still to come
		this.ready = new Map(); // positions made into pictures
		this.flushing = false;
		this.spare = []; // buffers for planes, used again
		this.color = this.decoder("color");
		this.alpha = this.packets.some(p => p.alpha) ? this.decoder("alpha") : null;
	}

	decoder(stream) {
		const d = new VideoDecoder({
			output: frame => this.output(stream, frame).catch(err => this.fail(err)),
			error: err => this.fail(err),
		});
		// A sticker is small: a decoder of the system's takes longer to start
		// than to decode it, and there are few of them.
		d.configure({codec: "vp09.00.31.08", hardwareAcceleration: "prefer-software", optimizeForLatency: true});
		d.ondequeue = () => this.pump();
		return d;
	}

	frame(request) {
		const {index, width, height} = request;
		if (this.width !== width || this.height !== height) {
			// What is ready is of another size: the loop goes on to its next
			// turn.
			this.width = width;
			this.height = height;
			this.ready.clear();
			this.wanted = Math.max(this.wanted, this.fed - 1);
		}
		const n = this.packets.length;
		if (this.wanted >= 0) this.ahead = ahead;
		let p = this.wanted + 1;
		p += (index - p % n + n) % n;
		this.wanted = p;
		for (const q of this.ready.keys()) if (q < p) this.ready.delete(q);
		this.request = request;
		this.answer();
		this.pump();
	}

	answer() {
		const picture = this.ready.get(this.wanted);
		if (!this.request || !picture) return;
		this.ready.delete(this.wanted);
		postMessage({serial: this.request.serial, pix: picture}, [picture.buffer]);
		this.request = null;
	}

	// pump gives the decoders what is to be ready soon. A decoder that holds
	// frames back is given more, while a frame is waited for; the end of a
	// loop has it give all, as the next one starts with a keyframe.
	pump() {
		if (this.closed || this.wanted < 0) return;
		try {
			while (!this.flushing) {
				const queued = this.color.decodeQueueSize + (this.alpha?.decodeQueueSize || 0);
				if (this.fed > this.wanted + this.ahead && !(this.request && queued === 0 && this.fed < this.wanted + 32)) return;
				if (queued > 2 * ahead) return;
				const p = this.fed++, packet = this.packets[p % this.packets.length];
				this.parts.set(p, {alpha: packet.alpha ? undefined : null});
				for (const stream of ["color", "alpha"]) {
					const data = packet[stream];
					if (data) this[stream].decode(new EncodedVideoChunk({type: keyframe(data) ? "key" : "delta", timestamp: p, data}));
				}
				if (this.fed % this.packets.length === 0) this.flush();
			}
		} catch (err) {
			this.fail(err);
		}
	}

	async flush() {
		this.flushing = true;
		try {
			await Promise.all([this.color.flush(), this.alpha?.flush()]);
			await Promise.all(Array.from(this.parts.values(), part => part.copying));
			this.flushing = false;
			if (this.request && this.wanted < this.fed && !this.ready.has(this.wanted)) throw new Error("a frame is missing");
			this.pump();
		} catch (err) {
			this.fail(err);
		}
	}

	async output(stream, frame) {
		const p = frame.timestamp, part = this.parts.get(p);
		if (this.closed || !part) return frame.close();
		if (p < this.wanted) {
			// Passed over: decoded for the frames after it alone.
			frame.close();
			part[stream] = null;
			if (part.color !== undefined && part.alpha !== undefined) this.parts.delete(p);
			return;
		}
		const copied = this.copy(stream, frame);
		part.copying = Promise.all([part.copying, copied]);
		part[stream] = await copied;
		if (this.closed || part.color === undefined || part.alpha === undefined) return;
		this.parts.delete(p);
		if (part.color && p >= this.wanted) {
			this.ready.set(p, compose(part.color, part.alpha, this.width, this.height, this.colors));
		}
		for (const planes of [part.color, part.alpha]) if (planes) this.spare.push(planes.bytes);
		this.answer();
		this.pump();
	}

	// copy takes the planes of a frame out of the browser's memory.
	async copy(stream, frame) {
		try {
			const {width, height} = frame.visibleRect;
			if (width > this.maxSide || height > this.maxSide) throw new Error("frame size over the limit");
			const {format} = frame, rgb = /^(RGB|BGR)[AX]$/.test(format), packed = format === "NV12";
			if (!rgb && !packed && format !== "I420" && format !== "I420A") throw new Error("frames of format " + format);
			const size = frame.allocationSize();
			let bytes = this.spare.pop();
			if (!bytes || bytes.length < size) bytes = new Uint8Array(size);
			const planes = await frame.copyTo(bytes);
			const plane = (i, skip = 0) => bytes.subarray(planes[i].offset + skip);
			const yStride = planes[0].stride;
			if (rgb && stream === "alpha") {
				unconvert(bytes, planes[0].offset, yStride, width, height, this.alphaLimited);
				return {bytes, width, height, y: bytes, yStride: width};
			}
			if (rgb) {
				// Firefox gives its frames converted already.
				const red = format.startsWith("RGB") ? 0 : 2;
				return {
					bytes, width, height, rgb, yStep: 4, cStep: 4, shift: 0, zero: 0, yStride, cStride: yStride,
					y: plane(0, red), u: plane(0, 1), v: plane(0, 2 - red),
				};
			}
			return {
				bytes, width, height, yStep: 1, cStep: packed ? 2 : 1, shift: 1, zero: 128, yStride, cStride: planes[1].stride,
				y: plane(0), u: plane(1), v: packed ? plane(1, 1) : plane(2),
			};
		} finally {
			frame.close();
		}
	}

	fail(err) {
		if (this.closed) return;
		if (this.request) postMessage({serial: this.request.serial, error: String(err)});
		this.request = null;
		this.error = String(err);
		this.close();
	}

	close() {
		this.closed = true;
		for (const d of [this.color, this.alpha]) if (d && d.state !== "closed") d.close();
		this.parts.clear();
		this.ready.clear();
		this.spare = [];
	}
}

// unconvert makes the luma of a gray picture converted to RGB, at the start
// of bytes: it is the alpha as it was coded. Out of the limited range, the
// conversion has lost only the nearly clear and the nearly opaque.
function unconvert(bytes, offset, stride, width, height, limited) {
	const luma = Uint8Array.from({length: 256}, (_, v) => limited && v > 0 && v < 255 ? Math.round(v * 219 / 255 + 16) : v);
	for (let y = 0, o = 0; y < height; y++) {
		for (let x = 0, p = offset + y * stride + 1; x < width; x++, p += 4) bytes[o++] = luma[bytes[p]];
	}
}

// The rest is pkg/resample's VideoScaler for video with alpha: blocks of
// pixels are averaged, premultiplied, while that leaves at least the size
// shown, and what is left is filtered with Catmull-Rom.

function blocks(src, dst) {
	let f = 1;
	while (f < 16 && Math.floor(src / (f * 2)) >= dst) f *= 2;
	return f;
}

// small holds the picture on its way, spare is where the filter puts it next,
// and wide is a row of it.
let small = new Float32Array(0), spare = small, wide = small;
const room = (buffer, n) => buffer.length < n ? new Float32Array(n) : buffer;

// average fills small with the means of the blocks: alpha×luma,
// alpha×(chroma-128) and alpha, in 0…255; or alpha×red, green and blue.
function average(im, mask, fx, fy, bw, bh) {
	const {width, height, y: luma, u, v, yStride, cStride, yStep, cStep, shift, zero} = im;
	const alpha = mask?.y, aStride = mask?.yStride;
	const aw = mask ? Math.min(mask.width, width) : 0, ah = mask ? Math.min(mask.height, height) : 0;
	const out = small = room(small, bw * bh * 4);
	if (fx === 1 && fy === 1 && aw === width && ah === height) return premultiply(im, mask, out);
	for (let by = 0, o = 0; by < bh; by++) {
		const y0 = by * fy, y1 = Math.min(y0 + fy, height);
		for (let bx = 0; bx < bw; bx++, o += 4) {
			const x0 = bx * fx, x1 = Math.min(x0 + fx, width);
			let sy = 0, su = 0, sv = 0, sa = 0;
			for (let y = y0; y < y1; y++) {
				const row = y * yStride, crow = (y >> shift) * cStride, arow = y * aStride;
				const masked = y < ah ? aw : 0;
				for (let x = x0; x < x1; x++) {
					const a = x < masked ? alpha[arow + x] : 255;
					if (a === 0) continue;
					const c = crow + (x >> shift) * cStep;
					sy += a * luma[row + x * yStep];
					su += a * u[c];
					sv += a * v[c];
					sa += a;
				}
			}
			const n = (y1 - y0) * (x1 - x0);
			out[o] = sy / (255 * n);
			out[o + 1] = (su - zero * sa) / (255 * n);
			out[o + 2] = (sv - zero * sa) / (255 * n);
			out[o + 3] = sa / n;
		}
	}
}

// premultiply is average for blocks of one pixel.
function premultiply({width, height, y: luma, u, v, yStride, cStride, yStep, cStep, shift, zero}, {y: alpha, yStride: aStride}, out) {
	for (let y = 0, o = 0; y < height; y++) {
		const row = y * yStride, crow = (y >> shift) * cStride, arow = y * aStride;
		for (let x = 0; x < width; x++, o += 4) {
			const a = alpha[arow + x];
			if (a === 0) {
				out[o] = out[o + 1] = out[o + 2] = out[o + 3] = 0;
				continue;
			}
			const c = crow + (x >> shift) * cStep, part = a * (1 / 255);
			out[o] = part * luma[row + x * yStep];
			out[o + 1] = part * (u[c] - zero);
			out[o + 2] = part * (v[c] - zero);
			out[o + 3] = a;
		}
	}
}

function catmullRom(x) {
	x = Math.abs(x);
	if (x < 1) return (1.5 * x - 2.5) * x * x + 1;
	if (x < 2) return ((-.5 * x + 2.5) * x - 4) * x + 2;
	return 0;
}

// weights are the taps of dst pixels over src, which cover extent of them:
// count for each pixel, from its start on. Those of a sticker are asked for
// with each of its frames.
const kept = new Map();
function weights(src, extent, dst) {
	const key = src + " " + extent + " " + dst;
	let taps = kept.get(key);
	if (taps) return taps;
	const scale = extent / dst, stretch = Math.max(scale, 1), support = 2 * stretch;
	const count = Math.min(Math.ceil(2 * support) + 1, src);
	taps = {count, start: new Int32Array(dst), w: new Float32Array(dst * count)};
	for (let i = 0; i < dst; i++) {
		const center = (i + .5) * scale - .5;
		const lo = Math.max(Math.floor(center - support) + 1, 0);
		const hi = Math.min(Math.floor(center + support), src - 1);
		const start = Math.min(lo, src - count);
		let sum = 0;
		for (let j = lo; j <= hi; j++) sum += catmullRom((j - center) / stretch);
		for (let j = lo; j <= hi; j++) taps.w[i * count + j - start] = catmullRom((j - center) / stretch) / sum;
		taps.start[i] = start;
	}
	if (kept.size > 32) kept.clear();
	kept.set(key, taps);
	return taps;
}

// filter scales small, bw×bh, to w×h, into itself: down the rows, then along
// each.
function filter(bw, bh, ex, ey, w, h) {
	const xs = weights(bw, ex, w), ys = weights(bh, ey, h);
	const line = bw * 4, from = small, mid = wide = room(wide, line);
	const to = small = room(spare, w * h * 4);
	spare = from;
	const {count, start, w: along} = xs;
	for (let y = 0, o = 0; y < h; y++) {
		mid.fill(0, 0, line);
		for (let i = 0; i < ys.count; i++) {
			const weight = ys.w[y * ys.count + i], p = (ys.start[y] + i) * line;
			if (weight !== 0) for (let x = 0; x < line; x++) mid[x] += weight * from[p + x];
		}
		for (let x = 0, k = 0; x < w; x++, o += 4) {
			let a = 0, b = 0, c = 0, d = 0;
			for (let p = start[x] * 4, end = k + count; k < end; k++, p += 4) {
				const weight = along[k];
				a += weight * mid[p];
				b += weight * mid[p + 1];
				c += weight * mid[p + 2];
				d += weight * mid[p + 3];
			}
			to[o] = a;
			to[o + 1] = b;
			to[o + 2] = c;
			to[o + 3] = d;
		}
	}
}

// compose makes a w×h picture, premultiplied as Go's image.RGBA is. colors
// are pkg/resample's factors.
function compose(im, mask, w, h, {gain, black, rv, gu, gv, bu}) {
	const {rgb} = im;
	const fx = blocks(im.width, w), fy = blocks(im.height, h);
	const bw = Math.ceil(im.width / fx), bh = Math.ceil(im.height / fy);
	average(im, mask, fx, fy, bw, bh);
	if (bw !== w || bh !== h) filter(bw, bh, im.width / fx, im.height / fy, w, h);
	// Clamped and rounded as it is written; colour also stays within its
	// alpha, which the filter may overshoot.
	const pix = new Uint8ClampedArray(w * h * 4), from = small, dark = black / 255;
	for (let i = 0; i < pix.length; i += 4) {
		const a = Math.min(from[i + 3], 255);
		if (a <= 0) continue;
		pix[i + 3] = a;
		if (rgb) {
			pix[i] = Math.min(from[i], a);
			pix[i + 1] = Math.min(from[i + 1], a);
			pix[i + 2] = Math.min(from[i + 2], a);
			continue;
		}
		const l = (from[i] - dark * from[i + 3]) * gain, u = from[i + 1], v = from[i + 2];
		pix[i] = Math.min(l + rv * v, a);
		pix[i + 1] = Math.min(l - gu * u - gv * v, a);
		pix[i + 2] = Math.min(l + bu * u, a);
	}
	return pix;
}

onmessage = ({data}) => {
	const {op, id, serial} = data;
	try {
		switch (op) {
		case "open":
			stickers.set(id, new Sticker(data));
			break;
		case "frame": {
			const sticker = stickers.get(id);
			if (!sticker || sticker.closed) throw new Error(sticker?.error || "no such sticker");
			sticker.frame(data);
			break;
		}
		case "close":
			stickers.get(id)?.close();
			stickers.delete(id);
			break;
		}
	} catch (err) {
		// An opening that failed is told by the first frame asked for.
		if (op === "open") stickers.set(id, {closed: true, error: String(err), close() {}});
		else if (serial) postMessage({serial, error: String(err)});
	}
};
