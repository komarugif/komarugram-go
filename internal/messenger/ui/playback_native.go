// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package ui

import (
	"context"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/audio"
)

// Native playback always uses the shared mixer.
func prepareWorklet(context.Context, model.MessageKind, audio.Source, *audioSource, *audio.Stretched, int64, func(error)) (audioPlayback, error) {
	return nil, nil
}
