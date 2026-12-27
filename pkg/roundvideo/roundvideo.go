// SPDX-License-Identifier: Unlicense OR MIT

// Package roundvideo records square Telegram video messages. The display
// mask belongs to the player. Only the latest preview leaves the encoder.
package roundvideo

import (
	"errors"
	"image"
	"time"

	"komarugram/internal/pagevideo"
	"komarugram/pkg/camera"
	"komarugram/pkg/voice"
)

const (
	Side    = 400
	Limit   = time.Minute
	minimum = 200 * time.Millisecond
)

type Command int

const (
	Finish Command = iota + 1
	Switch
)

type Frame struct {
	Image *image.RGBA
	// Page shows the camera itself over Image, in a browser.
	Page     *pagevideo.Clip
	Duration time.Duration
	Level    float32
	Multiple bool
}

type Result struct {
	Path      string
	Duration  time.Duration
	Thumbnail []byte
	Full      bool
}

var (
	ErrCamera      = camera.ErrCamera
	ErrMic         = voice.ErrMic
	ErrAccess      = voice.ErrAccess
	ErrBusy        = voice.ErrBusy
	ErrEncoder     = errors.New("FFmpeg, ffprobe or encoder unavailable")
	ErrShort       = errors.New("video message too short")
	ErrDevice      = camera.ErrDevice
	ErrUnsupported = errors.New("no video capture backend")
)
