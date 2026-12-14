// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package vp9

import (
	"context"
	"fmt"
	"image"
)

func (d *Decoder) decode(ctx context.Context, packet []byte) (*image.YCbCr, error) {
	ptr, err := d.call(ctx, "vpxw_alloc", uint64(len(packet)))
	if err != nil {
		return nil, err
	}
	if ptr == 0 {
		return nil, fmt.Errorf("vp9: sandbox out of memory")
	}
	defer d.call(ctx, "vpxw_dealloc", ptr) //nolint:errcheck // freeing cannot fail usefully

	if !d.module.Memory().Write(uint32(ptr), packet) {
		return nil, fmt.Errorf("vp9: packet does not fit in sandbox memory")
	}
	status, err := d.call(ctx, "vpxw_decode", d.handle, ptr, uint64(len(packet)))
	if err != nil {
		// A trap means the decoder bailed out inside the sandbox; the instance
		// cannot be reused, but nothing outside it is affected.
		return nil, err
	}
	if int32(status) != 0 {
		return nil, fmt.Errorf("vp9: decode failed with status %d", int32(status))
	}
	return d.readFrame(ctx)
}

// readFrame returns the decoded planes, in place in the sandbox's memory.
func (d *Decoder) readFrame(ctx context.Context) (*image.YCbCr, error) {
	width, err := d.call(ctx, "vpxw_width", d.handle)
	if err != nil {
		return nil, err
	}
	height, err := d.call(ctx, "vpxw_height", d.handle)
	if err != nil {
		return nil, err
	}
	subsampling, err := d.call(ctx, "vpxw_subsampling", d.handle)
	if err != nil {
		return nil, err
	}
	if int32(subsampling) != 11 {
		return nil, fmt.Errorf("vp9: unsupported chroma subsampling %d", int32(subsampling))
	}
	w, h := int(uint32(width)), int(uint32(height))
	if w <= 0 || h <= 0 || w > d.runtime.maxSide || h > d.runtime.maxSide {
		return nil, fmt.Errorf("vp9: frame size %dx%d is over the limit of %d", w, h, d.runtime.maxSide)
	}

	heights := [3]int{h, (h + 1) / 2, (h + 1) / 2}
	widths := [3]int{w, (w + 1) / 2, (w + 1) / 2}
	var ptrs, strides [3]int
	for plane := range ptrs {
		ptr, err := d.call(ctx, "vpxw_plane", d.handle, uint64(plane))
		if err != nil {
			return nil, err
		}
		stride, err := d.call(ctx, "vpxw_stride", d.handle, uint64(plane))
		if err != nil {
			return nil, err
		}
		if ptr == 0 || int32(stride) < int32(widths[plane]) {
			return nil, fmt.Errorf("vp9: plane %d is missing", plane)
		}
		ptrs[plane], strides[plane] = int(uint32(ptr)), int(int32(stride))
	}
	var views [3][]byte
	for plane := range views {
		// The last row need not be padded to the stride.
		size := strides[plane]*(heights[plane]-1) + widths[plane]
		view, ok := d.module.Memory().Read(uint32(ptrs[plane]), uint32(size))
		if !ok {
			return nil, fmt.Errorf("vp9: plane %d lies outside sandbox memory", plane)
		}
		views[plane] = view
	}
	if strides[1] == strides[2] {
		// The frame is read where libvpx left it, in sandbox memory, with
		// its padded rows: nothing is copied. The next call into the
		// module may change it, as Decode says.
		d.frame = image.YCbCr{Y: views[0], Cb: views[1], Cr: views[2], YStride: strides[0], CStride: strides[1],
			SubsampleRatio: image.YCbCrSubsampleRatio420, Rect: image.Rect(0, 0, w, h)}
		return &d.frame, nil
	}
	// image.YCbCr has one chroma stride; copy into a packed image.
	if d.scratch == nil || d.scratch.Rect.Dx() != w || d.scratch.Rect.Dy() != h {
		d.scratch = image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	}
	planes := [3][]byte{d.scratch.Y, d.scratch.Cb, d.scratch.Cr}
	packed := [3]int{d.scratch.YStride, d.scratch.CStride, d.scratch.CStride}
	for plane := range planes {
		for row := range heights[plane] {
			copy(planes[plane][row*packed[plane]:row*packed[plane]+widths[plane]], views[plane][row*strides[plane]:])
		}
	}
	return d.scratch, nil
}
