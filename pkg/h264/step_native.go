// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package h264

import (
	"context"
	"errors"
	"fmt"
	"image"
)

func (v *Video) step(ctx context.Context) (*image.YCbCr, error) {
	picture, err := v.decoder.Receive(ctx)
	if errors.Is(err, errAgain) {
		if e := v.feed(ctx); e != nil {
			return nil, e
		}
	}
	return picture, err
}

// feed sends the decoder the next sample, or the end of the stream.
func (v *Video) feed(ctx context.Context) error {
	if v.next < v.File.Len() {
		sample, err := v.File.Sample(v.next, v.sample)
		if err != nil {
			return err
		}
		v.sample = sample
		v.next++
		err = v.decoder.Send(ctx, sample)
		var broken *StreamError
		switch {
		case err == nil || errors.As(err, &broken):
			// A broken sample is FFmpeg's to conceal.
			return nil
		case errors.Is(err, errAgain), errors.Is(err, errEOF):
			return fmt.Errorf("h264: the decoder takes no samples")
		}
		return err
	}
	if v.ended {
		return fmt.Errorf("h264: the decoder asks for samples after the end")
	}
	v.ended = true
	if err := v.decoder.Send(ctx, nil); err != nil && !errors.Is(err, errEOF) {
		return err
	}
	return nil
}
