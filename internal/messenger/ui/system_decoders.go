// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"fmt"
	"log"
	"sync/atomic"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/pkg/mediacodec"
	"komarugram/pkg/sandbox"
)

// systemDecoding tells which media play with the system's decoders, Android's
// codecs, as the integrations choose; the sandboxes play what those do not.
// It is one for the process, as the settings are: what opens a video message
// or a sound knows neither its window nor them.
var systemDecoding struct{ video, audio atomic.Bool }

// systemMP4 reports whether the system's decoders play what the setting of
// MP4 animations is value: unless the sandbox was chosen, where there are any.
func systemMP4(value string) bool { return mediacodec.Supported && value != "wasm" }

// stickersWASM reports whether video stickers play in the sandbox, value
// being what the settings choose. With nothing chosen a system with decoders
// of its own (system) leaves them to the sandbox that compiles its decoder: a
// sticker is small and decoded once, takes two decoders with its alpha, and a
// set shown makes and ends dozens in a second, which Android's codecs died of.
// An interpreted decoder is too slow for them.
func stickersWASM(value string, system bool, compiles func() bool) bool {
	switch value {
	case "wasm":
		return true
	case "system":
		return false
	}
	return system && compiles()
}

func stickersInSandbox(value string) bool {
	return stickersWASM(value, mediacodec.Supported, sandbox.Compiles)
}

// configureSystemDecoding makes videos, video messages and sounds play as g
// chooses.
func configureSystemDecoding(g preferences.Global) {
	systemDecoding.video.Store(systemMP4(g.AnimationPlayer))
	systemDecoding.audio.Store(mediacodec.Supported && g.AudioPlayer != "wasm")
}

// systemPlays reports whether m is a video in a container read here, which
// the system's decoders are let try, whatever its size.
func systemPlays(m model.Message) bool {
	if m.Kind != model.MessageVideo || m.Media == nil {
		return false
	}
	switch m.Media.MIMEType {
	case "video/mp4", "video/quicktime", "video/3gpp", "", "video/webm", "video/x-matroska":
		return true
	}
	return false
}

// openSystemVideo is the video of width×height that open starts one of the
// system's decoders for; nil where the sandbox is to play it, and an error
// where it is too large for that too.
func openSystemVideo(ctx context.Context, width, height int, open func() (*mediacodec.File, error)) (*roundVideo, error) {
	if !systemDecoding.video.Load() {
		return nil, nil
	}
	v, err := open()
	if err == nil {
		return &roundVideo{video: v}, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	log.Printf("video of %dx%d is not decoded by the system: %v", width, height, err)
	if !videoHD(width, height) {
		return nil, fmt.Errorf("%w: %w", errFormat, err)
	}
	return nil, nil
}
