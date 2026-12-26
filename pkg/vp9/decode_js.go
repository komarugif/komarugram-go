// SPDX-License-Identifier: Unlicense OR MIT

package vp9

import (
	"context"
	"errors"
	"image"
	"syscall/js"
)

// The worker returns tightly packed Y, Cb and Cr. Reuse the Go frame until
// the dimensions change, just as the native decoder reuses its planes.
func (d *Decoder) decode(ctx context.Context, packet []byte) (*image.YCbCr, error) {
	input := js.Global().Get("Uint8Array").New(len(packet))
	js.CopyBytesToJS(input, packet)
	reply, err := d.module.Request(ctx, "vp9", d.handle, input, d.runtime.maxSide)
	if err != nil {
		return nil, err
	}
	w, h := reply.Get("width").Int(), reply.Get("height").Int()
	if w <= 0 || h <= 0 || w > d.runtime.maxSide || h > d.runtime.maxSide {
		return nil, errors.New("vp9: invalid frame size")
	}
	if d.scratch == nil || d.scratch.Rect.Dx() != w || d.scratch.Rect.Dy() != h {
		d.scratch = image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	}
	src := reply.Get("bytes")
	for _, plane := range [][]byte{d.scratch.Y, d.scratch.Cb, d.scratch.Cr} {
		if js.CopyBytesToGo(plane, src) != len(plane) {
			return nil, errors.New("vp9: truncated frame")
		}
		src = src.Call("subarray", len(plane))
	}
	return d.scratch, nil
}
