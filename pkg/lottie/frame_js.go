// SPDX-License-Identifier: Unlicense OR MIT

package lottie

import (
	"context"
	"fmt"
	"image"
	"syscall/js"
	"time"
)

// Render, premultiply and transfer in one round trip. Copy straight into
// the caller's image instead of allocating another full frame in Go.
func (a *Animation) renderFrame(ctx context.Context, index int, dst *image.RGBA) (time.Duration, error) {
	started := time.Now()
	reply, err := a.module.Request(ctx, "lottie", a.instance, index, a.Size.X, a.Size.Y)
	took := time.Since(started)
	if err != nil {
		return took, fmt.Errorf("%s: render: %w", a.Name, err)
	}
	if err := a.runtime.sandbox.Check(ctx, a.module, started); err != nil {
		return took, fmt.Errorf("%s: %w", a.Name, err)
	}
	if js.CopyBytesToGo(dst.Pix, reply.Get("bytes")) != a.Size.X*a.Size.Y*4 {
		return took, fmt.Errorf("%s: incomplete frame", a.Name)
	}
	return took, nil
}
