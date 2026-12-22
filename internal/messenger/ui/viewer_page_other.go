// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package ui

import (
	"context"
	"time"

	"komarugram/internal/messenger/model"
)

// pageVideos is set where a page plays the videos of the viewer.
const pageVideos = false

func openPageVideo(context.Context, model.Message, *audioFile, time.Duration, func(), func(error)) (pageVideo, error) {
	return nil, errFormat
}
