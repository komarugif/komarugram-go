// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js && (!android || !cgo)

package roundvideo

import (
	"context"
	"runtime"

	"komarugram/pkg/camera"
)

// source is a camera to record with.
type source struct {
	// Each alternative opens one camera and a microphone.
	inputs [][]string
	audio  string
}

func devices(ctx context.Context, ff string) ([]source, error) {
	videos, audios, err := camera.Devices(ctx, ff)
	if err != nil {
		return nil, err
	}
	return sources(videos, audios, runtime.GOOS)
}

// sources joins each camera with the microphone.
func sources(videos, audios []string, system string) ([]source, error) {
	var out []source
	if system == "linux" {
		for _, path := range videos {
			base := []string{"-thread_queue_size", "8", "-f", "v4l2", "-i", path}
			s := source{audio: "1:a"}
			for _, driver := range []string{"pulse", "alsa"} {
				s.inputs = append(s.inputs, append(base[:len(base):len(base)], "-thread_queue_size", "64", "-f", driver, "-i", "default"))
			}
			out = append(out, s)
		}
		return out, nil
	}
	if len(audios) == 0 {
		return nil, ErrMic
	}
	for _, v := range videos {
		s := source{audio: "0:a"}
		if system == "darwin" {
			for _, rate := range []string{"30", "25", "15"} {
				s.inputs = append(s.inputs, []string{"-f", "avfoundation", "-framerate", rate, "-i", v + ":" + audios[0]})
			}
		} else {
			s.inputs = [][]string{{"-f", "dshow", "-i", "video=" + v + ":audio=" + audios[0]}}
		}
		out = append(out, s)
	}
	return out, nil
}
