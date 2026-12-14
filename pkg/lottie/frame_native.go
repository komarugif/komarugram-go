// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package lottie

import (
	"context"
	"fmt"
	"image"
	"math"
	"time"
)

func (a *Animation) renderFrame(ctx context.Context, index int, dst *image.RGBA) (time.Duration, error) {
	started := time.Now()
	res, err := a.render.Call(ctx,
		a.instance,
		uint64(math.Float32bits(float32(index))),
		uint64(a.Size.X), uint64(a.Size.Y),
		1, // antialias
	)
	if err != nil {
		return 0, fmt.Errorf("%s: render: %w", a.Name, err)
	}
	took := time.Since(started)
	if err := a.runtime.sandbox.Check(ctx, a.module, started); err != nil {
		return took, fmt.Errorf("%s: %w", a.Name, err)
	}
	if res[0] == 0 {
		return took, fmt.Errorf("%s: renderer returned no frame", a.Name)
	}

	pixels, ok := a.module.Memory().Read(uint32(res[0]), uint32(a.Size.X*a.Size.Y*4))
	if !ok {
		return took, fmt.Errorf("%s: frame outside sandbox memory", a.Name)
	}
	// tlottie hands back straight alpha in RGBA byte order, while image.RGBA
	// and Gio both expect the colours premultiplied.
	premultiply(dst.Pix, pixels)
	return took, nil
}

func premultiply(dst, src []byte) {
	for i := 0; i+3 < len(src) && i+3 < len(dst); i += 4 {
		alpha := uint32(src[i+3])
		if alpha == 0xff {
			copy(dst[i:i+4], src[i:i+4])
			continue
		}
		dst[i] = byte(uint32(src[i]) * alpha / 0xff)
		dst[i+1] = byte(uint32(src[i+1]) * alpha / 0xff)
		dst[i+2] = byte(uint32(src[i+2]) * alpha / 0xff)
		dst[i+3] = byte(alpha)
	}
}
