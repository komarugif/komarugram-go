// SPDX-License-Identifier: Unlicense OR MIT

package mediacodec

import (
	"context"
	"image"
	"time"

	"komarugram/pkg/vp9"
)

// frames decodes the frames of a sticker one at a time.
type frames struct {
	video *Video
	sent  int
}

// StickerFrames starts a decoder for a stream of a video sticker of size:
// see vp9.Runtime.OpenStickerWith.
func StickerFrames(size image.Point) (vp9.FrameDecoder, error) {
	video, err := OpenFrames(size.X, size.Y, 0)
	if err != nil {
		return nil, err
	}
	return &frames{video: video}, nil
}

func (f *frames) Decode(_ context.Context, packet []byte) (*image.YCbCr, error) {
	// The times only go on, a loop after another: nothing reads them.
	at := time.Duration(f.sent) * time.Second / 60
	f.sent++
	return f.video.Decode(packet, at)
}

func (f *frames) Close(context.Context) { f.video.Close() }
