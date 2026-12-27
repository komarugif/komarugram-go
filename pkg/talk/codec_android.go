// SPDX-License-Identifier: Unlicense OR MIT

//go:build cgo

package talk

import (
	"context"
	"image"
	"time"

	"komarugram/pkg/mediacodec"
	"komarugram/pkg/vp8"
)

func init() {
	systemEncoder = func(size image.Point, kbps int) (videoEncoder, error) {
		e, err := mediacodec.OpenEncoder(mediacodec.EncoderFormat{MIME: mediacodec.VP8, Width: size.X, Height: size.Y, FrameRate: 24, BitRate: kbps * 1000, Live: true})
		if err != nil {
			return nil, err
		}
		// One that cannot be asked for a key frame leaves the other side
		// without a picture after a loss.
		if err := e.Tune(kbps*1000, false); err != nil {
			e.Close()
			return nil, err
		}
		return &phoneEncoder{e: e}, nil
	}
	systemDecoder = func() (videoDecoder, error) { return &phoneDecoder{waiting: true}, nil }
}

type phoneEncoder struct {
	e       *mediacodec.Encoder
	started bool
}

func (p *phoneEncoder) Encode(_ context.Context, picture *image.YCbCr, at, _ time.Duration, key bool) ([][]byte, error) {
	if key && p.started {
		if err := p.e.Tune(0, true); err != nil {
			return nil, err
		}
	}
	p.started = true
	if err := p.e.SendPicture(picture, at); err != nil {
		return nil, err
	}
	packets, err := p.e.Take(30 * time.Millisecond)
	var frames [][]byte
	for _, one := range packets {
		frames = append(frames, one.Data)
	}
	return frames, err
}

func (p *phoneEncoder) SetBitrate(_ context.Context, kbps int) error {
	return p.e.Tune(kbps*1000, false)
}

func (p *phoneEncoder) Close(context.Context) { p.e.Close() }

// phoneDecoder is the system's decoder, opened for the size a key frame tells.
type phoneDecoder struct {
	v       *mediacodec.Video
	size    image.Point
	waiting bool
	at      time.Duration
}

func (p *phoneDecoder) Waiting() bool { return p.waiting }
func (p *phoneDecoder) Lose()         { p.waiting = true }

func (p *phoneDecoder) Decode(_ context.Context, frame []byte) (*image.YCbCr, error) {
	size, key := vp8.KeySize(frame)
	if p.waiting && !key {
		return nil, nil
	}
	if key && (p.v == nil || size != p.size) {
		if p.v != nil {
			p.v.Close()
		}
		var err error
		if p.v, err = mediacodec.OpenVideo(mediacodec.VideoFormat{MIME: mediacodec.VP8, Width: size.X, Height: size.Y, MaxSample: maxFrameSize}); err != nil {
			p.v = nil
			return nil, err
		}
		p.size = size
	}
	p.at += time.Second / 30
	picture, err := p.v.DecodeLive(frame, p.at)
	p.waiting = err != nil
	if err != nil {
		p.v.Close()
		p.v = nil
	}
	return picture, err
}

func (p *phoneDecoder) Close(context.Context) {
	if p.v != nil {
		p.v.Close()
	}
}
