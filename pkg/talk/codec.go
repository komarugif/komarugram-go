// SPDX-License-Identifier: Unlicense OR MIT

package talk

import (
	"context"
	"image"
	"time"

	"komarugram/pkg/vp8"
)

// videoEncoder and videoDecoder are of VP8: libvpx in a sandbox, or on Android
// the system's (codec_android.go).
type videoEncoder interface {
	// Encode returns the frames that are ready: none where one is left out, or
	// comes with the next picture.
	Encode(ctx context.Context, p *image.YCbCr, at, lasts time.Duration, key bool) ([][]byte, error)
	SetBitrate(ctx context.Context, kbps int) error
	Close(ctx context.Context)
}

type videoDecoder interface {
	// Decode returns nil for a frame that shows no picture.
	Decode(ctx context.Context, frame []byte) (*image.YCbCr, error)
	// Waiting reports whether the next frame has to be a key frame, as after
	// Lose.
	Waiting() bool
	Lose()
	Close(ctx context.Context)
}

// systemEncoder and systemDecoder open the system's codecs; nil where there
// are none.
var (
	systemEncoder func(size image.Point, kbps int) (videoEncoder, error)
	systemDecoder func() (videoDecoder, error)
)

func openEncoder(ctx context.Context, size image.Point, kbps int) (videoEncoder, error) {
	if systemEncoder != nil {
		if e, err := systemEncoder(size, kbps); err == nil {
			return e, nil
		}
	}
	e, err := vp8.NewEncoder(ctx, size, kbps)
	if err != nil {
		return nil, err
	}
	return sandboxed{e}, nil
}

type sandboxed struct{ *vp8.Encoder }

func (s sandboxed) Encode(ctx context.Context, p *image.YCbCr, at, lasts time.Duration, key bool) ([][]byte, error) {
	frame, _, err := s.Encoder.Encode(ctx, p, at, lasts, key)
	if err != nil || frame == nil {
		return nil, err
	}
	return [][]byte{frame}, nil
}

func openDecoder(ctx context.Context) (videoDecoder, error) {
	if systemDecoder != nil {
		if d, err := systemDecoder(); err == nil {
			return d, nil
		}
	}
	return vp8.NewDecoder(ctx)
}
