// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package stills

import (
	"context"
	"image"
)

func decode(_ context.Context, data []byte, _, want image.Point) (*image.RGBA, error) {
	return decodeHere(data, want)
}
