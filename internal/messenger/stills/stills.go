// SPDX-License-Identifier: Unlicense OR MIT

// Package stills decodes still pictures at the size they are shown in. In a
// browser a worker of the page's does it: there Go has the page's only
// thread, and a photo decoded on it stops the interface and the sound.
package stills

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/draw"

	"komarugram/pkg/resample"
)

// ErrTooLarge is a picture of more pixels than are decoded.
var ErrTooLarge = errors.New("image dimensions exceed limit")

// Size is the size a picture of w×h is wanted in.
type Size func(w, h int) image.Point

// Decode decodes the picture in data and scales it to size, or leaves it as
// large as it is when size is nil. The formats are those registered with
// package image.
func Decode(ctx context.Context, data []byte, size Size) (*image.RGBA, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 8192 || cfg.Height > 8192 || int64(cfg.Width)*int64(cfg.Height) > 24_000_000 {
		return nil, ErrTooLarge
	}
	want := image.Pt(cfg.Width, cfg.Height)
	if size != nil {
		want = size(cfg.Width, cfg.Height)
	}
	return decode(ctx, data, image.Pt(cfg.Width, cfg.Height), want)
}

// decodeHere is Decode on the caller's goroutine.
func decodeHere(data []byte, want image.Point) (*image.RGBA, error) {
	im, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	bounds := im.Bounds()
	if want != bounds.Size() {
		return resample.Resize(im, want.X, want.Y), nil
	}
	if rgba, ok := im.(*image.RGBA); ok {
		return rgba, nil
	}
	rgba := image.NewRGBA(image.Rectangle{Max: want})
	draw.Draw(rgba, rgba.Rect, im, bounds.Min, draw.Src)
	return rgba, nil
}
