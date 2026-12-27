// SPDX-License-Identifier: Unlicense OR MIT

// Package camera gives the pictures of the machine's cameras: for the video
// messages (pkg/roundvideo) and for calls. On Android the NDK's Camera2 does,
// and FFmpeg elsewhere. A browser records by its page (web/recorder.js).
package camera

import (
	"context"
	"errors"
	"image"
	"time"

	"komarugram/pkg/voice"
)

// These are why a camera gives nothing, where it is told.
var (
	ErrCamera = errors.New("no camera")
	ErrDevice = errors.New("capture interrupted")
	ErrAccess = voice.ErrAccess
	ErrBusy   = voice.ErrBusy
)

const (
	// Rate is how many pictures a second a Source gives at most.
	Rate = 24
	// opening and silence are how long an open camera may give nothing, at
	// first and later.
	opening = 10 * time.Second
	silence = 5 * time.Second
)

// pace leaves out pictures of a camera that gives more than Rate a second.
type pace struct{ next time.Duration }

// due reports whether the picture taken at at is one to go on.
func (p *pace) due(at time.Duration) bool {
	const each = time.Second / Rate
	// They come unevenly: one a little early is not left out for it.
	if at < p.next-each/8 {
		return false
	}
	p.next = max(p.next, at-each) + each
	return true
}

// Source is a camera whose pictures go on their way as they come.
type Source struct {
	// Front is one that looks at the user, who expects to see themself as in
	// a mirror. The pictures are not mirrored.
	Front bool
	run   func(ctx context.Context, size image.Point, take func(*image.YCbCr)) error
}

// Run gives take the camera's pictures, upright, of 4:2:0 and the levels of
// video, until ctx ends or the camera does. They have the size asked for, or
// that with its sides swapped where the device is held so; take keeps them.
func (s Source) Run(ctx context.Context, size image.Point, take func(*image.YCbCr)) error {
	return s.run(ctx, size, take)
}

// Fake is a camera of a test's or of the demo's.
func Fake(front bool, run func(ctx context.Context, size image.Point, take func(*image.YCbCr)) error) Source {
	return Source{Front: front, run: run}
}
