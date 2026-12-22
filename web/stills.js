// SPDX-License-Identifier: Unlicense OR MIT

// Decodes still pictures and scales them, off the page's thread: the browser
// does both. internal/messenger/stills asks, and answers come by the number
// of the request, in any order.
"use strict";

async function decode({bytes, width, height}) {
	// As Go's decoders have it: neither the profile nor the Exif is minded.
	const picture = await createImageBitmap(new Blob([bytes]), {
		colorSpaceConversion: "none", imageOrientation: "none",
		resizeWidth: width, resizeHeight: height, resizeQuality: "high",
	});
	const canvas = new OffscreenCanvas(width, height);
	const context = canvas.getContext("2d", {willReadFrequently: true});
	context.drawImage(picture, 0, 0);
	picture.close();
	const pix = context.getImageData(0, 0, width, height).data;
	// Go's image.RGBA is premultiplied, a canvas gives colours that are not.
	for (let i = 3; i < pix.length; i += 4) {
		const a = pix[i];
		if (a === 255) continue;
		pix[i - 3] = Math.round(pix[i - 3] * a / 255);
		pix[i - 2] = Math.round(pix[i - 2] * a / 255);
		pix[i - 1] = Math.round(pix[i - 1] * a / 255);
	}
	return new Uint8Array(pix.buffer);
}

onmessage = async ({data}) => {
	try {
		const pix = await decode(data);
		postMessage({id: data.id, pix}, [pix.buffer]);
	} catch (err) {
		postMessage({id: data.id, error: String(err)});
	}
};
