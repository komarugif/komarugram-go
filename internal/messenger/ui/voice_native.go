// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package ui

import (
	"context"

	"komarugram/pkg/audio"
	"komarugram/pkg/opus"
)

// Native playback always uses the shared mixer.
func prepareVoice(context.Context, *opus.Reader, *audioSource, *audio.Stretched, int64, func(error)) (audioPlayback, error) {
	return nil, nil
}
