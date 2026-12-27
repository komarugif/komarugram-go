// SPDX-License-Identifier: Unlicense OR MIT

package voice

import "context"

// live reads the microphone as a call needs it, with little delay and with
// what the system does against echoes, until ctx ends; nil where a recorder's
// way is taken.
var live func(ctx context.Context, device string, take func([]int16)) error

// Device is a microphone or a speaker, by the system's identifier.
type Device struct{ ID, Name string }

// list is Devices of the system, nil where the client chooses none.
var list func() (microphones, speakers []Device, err error)

// Devices are those a call may be told to use. There are none where the choice
// is only the system's.
func Devices() (microphones, speakers []Device, err error) {
	if list == nil {
		return nil, nil, nil
	}
	return list()
}

// Listen gives take the sound of the microphone, mono at Rate, as it comes,
// until ctx ends or the microphone does. take is not to keep the samples.
// device is one of Devices, "" for the system's default, which is taken for one
// that is away, too.
func Listen(ctx context.Context, ffmpeg, device string, take func([]int16)) error {
	if live != nil {
		return live(ctx, device, take)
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
