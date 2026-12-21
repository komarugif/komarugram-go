// SPDX-License-Identifier: Unlicense OR MIT

package h264

import (
	"context"
	"errors"
	"image"
	"syscall/js"
	"time"
)

// step offers one sample and gets one picture in a single trip. A decoder
// with delayed output can return a picture without taking the sample.
func (v *Video) step(ctx context.Context) (*image.YCbCr, error) {
	d := v.decoder
	var packet js.Value
	if !v.ended {
		var sample []byte
		if v.next < v.File.Len() {
			var err error
			sample, err = v.File.Sample(v.next, v.sample)
			if err != nil {
				return nil, err
			}
			v.sample = sample
		}
		// An empty packet starts draining. Undefined only polls the decoder.
		packet = js.Global().Get("Uint8Array").New(len(sample))
		js.CopyBytesToJS(packet, sample)
	}
	chroma := 0
	if d.told && d.format.Depth == 8 && !d.format.RGB {
		chroma = int(d.format.Chroma)
	}
	started := time.Now()
	reply, err := d.module.Request(ctx, "avc", d.handle, packet, d.runtime.maxSide, chroma)
	if err != nil {
		return nil, err
	}
	if err = d.runtime.sandbox.Check(ctx, d.module, started); err != nil {
		return nil, err
	}
	if reply.Get("consumed").Bool() {
		if v.next < v.File.Len() {
			v.next++
		} else {
			v.ended = true
		}
	}
	if err := statusError(int32(reply.Get("status").Int())); err != nil {
		return nil, err
	}
	w, h := reply.Get("width").Int(), reply.Get("height").Int()
	if w <= 0 || h <= 0 || w > d.runtime.maxSide || h > d.runtime.maxSide {
		return nil, errors.New("h264: invalid frame size")
	}
	ratio := image.YCbCrSubsampleRatio420
	if !reply.Get("is420").Bool() {
		ratio, err = d.sampling()
		if err != nil {
			return nil, err
		}
	}
	if d.frame.Rect.Dx() != w || d.frame.Rect.Dy() != h {
		d.frame = *image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	}
	src := reply.Get("bytes")
	if js.CopyBytesToGo(d.frame.Y, src) != len(d.frame.Y) {
		return nil, errors.New("h264: truncated luma")
	}
	src = src.Call("subarray", len(d.frame.Y))
	if ratio == image.YCbCrSubsampleRatio420 {
		for _, plane := range [][]byte{d.frame.Cb, d.frame.Cr} {
			if js.CopyBytesToGo(plane, src) != len(plane) {
				return nil, errors.New("h264: truncated chroma")
			}
			src = src.Call("subarray", len(plane))
		}
	} else {
		full := ratio == image.YCbCrSubsampleRatio444
		stride := (w + 1) / 2
		if full {
			stride = w
		}
		n := stride * h
		buf := make([]byte, n*2)
		if js.CopyBytesToGo(buf, src) != len(buf) {
			return nil, errors.New("h264: truncated chroma")
		}
		cb, cr, _ := d.to420(buf[:n], buf[n:], stride, full, w, h)
		copy(d.frame.Cb, cb)
		copy(d.frame.Cr, cr)
	}
	return &d.frame, nil
}
