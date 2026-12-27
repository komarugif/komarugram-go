// SPDX-License-Identifier: Unlicense OR MIT

package voice

import "context"

// live reads the microphone as a call needs it, with little delay and with
// what the system does against echoes, until ctx ends; nil where a recorder's
// way is taken.
var live func(ctx context.Context, take func([]int16)) error

// Listen gives take the sound of the microphone, mono at Rate, as it comes,
// until ctx ends or the microphone does. take is not to keep the samples.
func Listen(ctx context.Context, ffmpeg string, take func([]int16)) error {
	if live != nil {
		return live(ctx, take)
	}
	if native == nil {
		path, err := FFmpeg(ffmpeg)
		if err != nil {
			return err
		}
		ffmpeg = path
	}
	r := startTo(ctx, ffmpeg, take)
	select {
	case <-r.done:
	case <-ctx.Done():
		r.Cancel()
		<-r.done
		return ctx.Err()
	}
	return r.Failed()
}
