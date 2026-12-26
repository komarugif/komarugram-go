// SPDX-License-Identifier: Unlicense OR MIT

package webp

import "image"

// The arithmetic here is libwebp's (src/dsp/yuv.h and upsampling.c), to the
// bit, so that a picture is the one Telegram Desktop and browsers show.

// convert writes the colours of a decoded frame into pix, four bytes a
// pixel, and leaves every fourth, the alpha, as it is.
//
// The frame has a sample of chroma for four pixels, at the middle of them.
// Each pixel takes the chroma of the four samples around it, by how near
// they are: 9, 3, 3 and 1 of 16. The rows between two rows of samples are
// therefore made in pairs, and the first and the last alone.
func convert(pix []byte, stride int, frame *image.YCbCr) {
	w, h := frame.Rect.Dx(), frame.Rect.Dy()
	cw := (w + 1) / 2
	luma := func(y int) []byte { return frame.Y[y*frame.YStride:][:w] }
	chroma := func(y int) (cb, cr []byte) {
		at := y * frame.CStride
		return frame.Cb[at:][:cw], frame.Cr[at:][:cw]
	}
	out := func(y int) []byte { return pix[y*stride:][:w*4] }

	cb, cr := chroma(0)
	convertRow(out(0), luma(0), cb, cr, cb, cr)
	for y := 1; y < h; y += 2 {
		nextCb, nextCr := cb, cr
		if y+1 < h {
			nextCb, nextCr = chroma((y + 1) / 2)
		}
		convertRow(out(y), luma(y), cb, cr, nextCb, nextCr)
		if y+1 < h {
			convertRow(out(y+1), luma(y+1), nextCb, nextCr, cb, cr)
		}
		cb, cr = nextCb, nextCr
	}
}

// convertRow converts a row of pixels, whose nearer row of chroma is cb and
// cr, and the farther one farCb and farCr.
func convertRow(out, luma, cb, cr, farCb, farCr []byte) {
	// Both samples of a place in one number, 16 bits each.
	sample := func(cb, cr []byte, x int) uint32 { return uint32(cb[x]) | uint32(cr[x])<<16 }
	const two, eight = 2 | 2<<16, 8 | 8<<16
	near, far := sample(cb, cr, 0), sample(farCb, farCr, 0)
	put(out, luma[0], (3*near+far+two)>>2)
	last := (len(luma) - 1) / 2
	for x := 1; x <= last; x++ {
		nextNear, nextFar := sample(cb, cr, x), sample(farCb, farCr, x)
		// Rounded as libwebp rounds, in two steps: the bits that fall from
		// one half into the other are cut off by put.
		sum := near + nextNear + far + nextFar + eight
		across := (sum + 2*(nextNear+far)) >> 3
		along := (sum + 2*(near+nextFar)) >> 3
		put(out[x*8-4:], luma[x*2-1], (across+near)>>1)
		put(out[x*8:], luma[x*2], (along+nextNear)>>1)
		near, far = nextNear, nextFar
	}
	if len(luma)%2 == 0 {
		put(out[len(luma)*4-4:], luma[len(luma)-1], (3*near+far+two)>>2)
	}
}

// put writes the colour of luma and chroma, Cb in the low half of it and Cr
// in the high one: BT.601 with luma in 16…235 and chroma in 16…240.
func put(out []byte, luma uint8, chroma uint32) {
	y, u, v := int32(luma)*19077>>8, int32(chroma&0xff), int32(chroma>>16&0xff)
	out = out[:3:3]
	out[0] = clip(y + v*26149>>8 - 14234)
	out[1] = clip(y - u*6419>>8 - v*13320>>8 + 8708)
	out[2] = clip(y + u*33050>>8 - 17685)
}

// clip takes the six bits of fraction off v and holds it within a byte.
func clip(v int32) uint8 {
	if uint32(v) < 256<<6 {
		return uint8(v >> 6)
	}
	if v < 0 {
		return 0
	}
	return 255
}
