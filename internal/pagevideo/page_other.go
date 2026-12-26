// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package pagevideo

import (
	"context"
	"image"
	"time"

	"gioui.org/io/event"
)

// Supported is set where windows are in a page.
const Supported = false

type hostPage struct{}

// Attach takes the window's place in the page from its events.
func (*hostPage) Attach(event.Event) {}

// Open opens the video of data, of type mime, to play without its sound, over
// and over. kept is given its stills, the first of them, within box, before
// Open returns; changed draws the window again.
func Open(ctx context.Context, data []byte, mime string, box image.Point, kept func(image.Image), changed func()) (*Clip, error) {
	return nil, ErrFormat
}

// OpenSound opens the video of data, of type mime, to play with its sound, as
// its owner asks of the Sound returned. The clip shows it.
func OpenSound(ctx context.Context, data []byte, mime string, box image.Point, length time.Duration, kept func(image.Image), changed func(), failed func(error)) (*Clip, Sound, error) {
	return nil, nil, ErrFormat
}
