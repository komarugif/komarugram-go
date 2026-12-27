// SPDX-License-Identifier: Unlicense OR MIT

//go:build cgo

package camera

import (
	"context"
	"fmt"
	"image"
	"time"

	"komarugram/pkg/intent"
)

// Sources are the cameras of the device, that on its front first, once the
// user lets the client use them.
func Sources(ctx context.Context, _ string) ([]Source, error) {
	if allowed, err := intent.Permit(ctx, "android.permission.CAMERA"); err != nil {
		return nil, err
	} else if !allowed {
		return nil, ErrAccess
	}
	all, err := Lenses(480)
	if err != nil {
		return nil, err
	}
	var out []Source
	for _, l := range all {
		out = append(out, Source{Front: l.Front, run: l.stream})
	}
	return out, nil
}

func (l Lens) stream(ctx context.Context, size image.Point, take func(*image.YCbCr)) error {
	open, err := l.Open()
	if err != nil {
		return err
	}
	defer open.Close()
	var pace pace
	seen, wait := time.Now(), opening
	for ctx.Err() == nil {
		p, at, ok, err := open.Next()
		if err != nil {
			return err
		}
		if !ok {
			if time.Since(seen) > wait {
				return fmt.Errorf("%w: the camera gives no pictures", ErrDevice)
			}
			continue
		}
		seen, wait = time.Now(), silence
		if !pace.due(at) {
			continue
		}
		shape := size
		portrait := (open.Turn%180 != 0) == (p.width > p.height)
		if portrait != (size.X < size.Y) {
			shape.X, shape.Y = shape.Y, shape.X
		}
		upright := image.NewYCbCr(image.Rectangle{Max: shape}, image.YCbCrSubsampleRatio420)
		p.Upright(upright, open.Turn, false)
		Limit(upright, upright)
		take(upright)
	}
	return ctx.Err()
}
