// SPDX-License-Identifier: Unlicense OR MIT

// Cuts one sprite of an emoji pack into cells, off the page's thread: the
// browser decodes the picture and compresses each cell. The format is that
// of internal/messenger/emojipacks/cells.go.
"use strict";

async function deflate(bytes) {
	const packer = new CompressionStream("deflate-raw");
	const out = new Response(packer.readable).arrayBuffer();
	const writer = packer.writable.getWriter();
	await Promise.all([writer.write(bytes), writer.close()]);
	return new Uint8Array(await out);
}

async function cut({bytes, cell, columns, count}) {
	const picture = await createImageBitmap(new Blob([bytes]), {colorSpaceConversion: "none"});
	const canvas = new OffscreenCanvas(picture.width, picture.height);
	const context = canvas.getContext("2d", {willReadFrequently: true});
	context.drawImage(picture, 0, 0);
	picture.close();
	const packed = [];
	for (let id = 0; id < count; id++) {
		const x = id % columns * cell, y = Math.floor(id / columns) * cell;
		const raw = context.getImageData(x, y, cell, cell).data;
		// Neighbours are alike: their differences pack better.
		const row = cell * 4, filtered = new Uint8Array(raw);
		for (let start = 0; start < raw.length; start += row) {
			for (let i = start + 4; i < start + row; i++) filtered[i] = raw[i] - raw[i - 4];
		}
		packed.push(await deflate(filtered));
	}
	const sizes = new Uint32Array(packed.map(p => p.length));
	const body = new Uint8Array(sizes.reduce((a, b) => a + b, 0));
	let at = 0;
	for (const p of packed) {
		body.set(p, at);
		at += p.length;
	}
	return {body, sizes: new Uint8Array(sizes.buffer)};
}

onmessage = async ({data}) => {
	try {
		const result = await cut(data);
		postMessage(result, [result.body.buffer, result.sizes.buffer]);
	} catch (err) {
		postMessage({error: String(err)});
	}
};
