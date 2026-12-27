// SPDX-License-Identifier: Unlicense OR MIT

//go:build cgo

package roundvideo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"os"
	"time"

	"komarugram/pkg/camera"
	"komarugram/pkg/intent"
	"komarugram/pkg/mediacodec"
	"komarugram/pkg/mp4"
	"komarugram/pkg/resample"
	"komarugram/pkg/voice"
)

const (
	// opening and silence are how long an open camera may give nothing, at
	// first and later.
	opening = 10 * time.Second
	silence = 5 * time.Second
	// settle is how long after the start the thumbnail is still taken anew,
	// as a camera sets its exposure.
	settle = 400 * time.Millisecond
	// thumbnail is the side of it.
	thumbnail = 240
	frameRate = 30
)

// Record runs off the window's drawing. The caller owns the returned file. The
// system records and encodes; the file is made here.
func Record(ctx context.Context, _ string, commands <-chan Command, update func(Frame)) (Result, error) {
	for _, permission := range []string{"android.permission.CAMERA", "android.permission.RECORD_AUDIO"} {
		if allowed, err := intent.Permit(ctx, permission); err != nil {
			return Result{}, err
		} else if !allowed {
			return Result{}, ErrAccess
		}
	}
	all, err := camera.Lenses(Side)
	if err != nil {
		return Result{}, err
	}
	encoder, err := mediacodec.OpenEncoder(mediacodec.EncoderFormat{MIME: mediacodec.H264, Width: Side, Height: Side, FrameRate: frameRate, BitRate: 1_000_000})
	if err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	defer encoder.Close()
	r := &recording{ctx: ctx, encoder: encoder, update: update, multiple: len(all) > 1}
	defer func() {
		if r.mic != nil {
			r.mic.Cancel()
		}
	}()
	// The sound goes on while the camera is changed.
	for index := 0; ; index++ {
		command, err := r.film(all[index%len(all)], commands)
		if err != nil {
			return Result{}, err
		}
		if command != Switch {
			return r.finish(command == 0)
		}
	}
}

// recording is a video message on its way.
type recording struct {
	ctx      context.Context
	encoder  *mediacodec.Encoder
	update   func(Frame)
	multiple bool
	// mic starts with the first picture, and began is when its first sample
	// was taken: the time of the pictures is told by the sound.
	mic   *voice.Recorder
	began time.Time
	// last is when the last picture sent shows,
	// and taken how many were.
	last  time.Duration
	taken int
	first *image.RGBA
	level *image.YCbCr
}

// film records with a camera until a command, or 0 at the time limit.
func (r *recording) film(l camera.Lens, commands <-chan Command) (Command, error) {
	open, err := l.Open()
	if err != nil {
		return 0, err
	}
	defer open.Close()
	square := image.NewYCbCr(image.Rect(0, 0, Side, Side), image.YCbCrSubsampleRatio420)
	// clock is where the camera's own stands at the start of the sound.
	var clock time.Duration
	seen, wait := time.Now(), opening
	for shown := 0; ; {
		select {
		case <-r.ctx.Done():
			return 0, r.ctx.Err()
		case command := <-commands:
			if command == Switch && !r.multiple {
				break
			}
			return command, nil
		default:
		}
		if r.mic != nil {
			if err := r.mic.Failed(); err != nil {
				return 0, err
			}
			if r.mic.Duration() >= Limit {
				return 0, nil
			}
		}
		p, at, ok, err := open.Next()
		if err != nil {
			return 0, err
		}
		if !ok {
			if time.Since(seen) > wait {
				return 0, fmt.Errorf("%w: the camera gives no pictures", ErrDevice)
			}
			continue
		}
		now := time.Now()
		seen, wait = now, silence
		if r.mic == nil {
			r.mic = voice.Start(r.ctx, "")
		}
		if r.began.IsZero() {
			sound := r.mic.Duration()
			if sound == 0 {
				continue
			}
			r.began = now.Add(-sound)
		}
		if clock == 0 {
			// Pictures come unevenly, and are taken evenly.
			clock = at - now.Sub(r.began)
		}
		at -= clock
		if r.taken > 0 && at <= r.last {
			continue
		}
		p.Upright(square, open.Turn, l.Front)
		if err := r.send(square, at); err != nil {
			return 0, err
		}
		// Every other picture is shown, as a camera gives 30 a second.
		if shown++; shown%2 == 1 {
			r.show(square, at)
		}
	}
}

func (r *recording) send(square *image.YCbCr, at time.Duration) error {
	if r.level == nil {
		r.level = image.NewYCbCr(square.Rect, square.SubsampleRatio)
	}
	camera.Limit(r.level, square)
	if err := r.encoder.SendPicture(r.level, at); err != nil {
		return fmt.Errorf("%w: %w", ErrDevice, err)
	}
	r.last = at
	r.taken++
	return nil
}

func (r *recording) show(square *image.YCbCr, at time.Duration) {
	im := image.NewRGBA(square.Rect)
	draw.Draw(im, im.Rect, square, image.Point{}, draw.Src)
	if r.first == nil || at <= settle {
		r.first = im
	}
	r.update(Frame{Image: im, Duration: r.mic.Duration(), Level: r.mic.Level(), Multiple: r.multiple})
}

// finish makes the file of what was recorded.
func (r *recording) finish(full bool) (Result, error) {
	if r.mic == nil || r.first == nil {
		return Result{}, ErrShort
	}
	pcm, err := r.mic.Stop()
	r.mic = nil
	if err != nil {
		return Result{}, err
	}
	pcm = pcm[:min(len(pcm), int(Limit/time.Second)*voice.Rate)]
	length := voice.Duration(pcm)
	if length < minimum {
		return Result{}, ErrShort
	}
	packets, config, err := r.encoder.Finish(r.ctx)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrDevice, err)
	}
	pictures, err := pictureTrack(packets, config, length)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrDevice, err)
	}
	sound, err := voice.AACTrack(r.ctx, pcm)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrDevice, err)
	}
	var thumb bytes.Buffer
	if err := jpeg.Encode(&thumb, resample.Resize(r.first, thumbnail, thumbnail), &jpeg.Options{Quality: 80}); err != nil {
		return Result{}, err
	}
	file, err := os.CreateTemp("", "komarugram-round-*.mp4")
	if err != nil {
		return Result{}, err
	}
	if err := errors.Join(mp4.Mux(file, pictures, sound), file.Close()); err != nil {
		os.Remove(file.Name())
		return Result{}, err
	}
	return Result{Path: file.Name(), Duration: length, Thumbnail: thumb.Bytes(), Full: full}, nil
}
