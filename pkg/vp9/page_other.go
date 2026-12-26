// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package vp9

import (
	"context"
	"image"

	"komarugram/pkg/webm"
)

// page plays a sticker with the browser's decoder; there is none here.
type page struct{}

func openPage(*webm.File, int) *page { return nil }

func (*page) frame(context.Context, int, *image.RGBA) error { return nil }
func (*page) close()                                        {}
