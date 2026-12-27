// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js && (!android || !cgo)

package camera

import (
	"context"
	"errors"
	"image"
	"testing"
	"time"

	"komarugram/internal/testenv"
	"komarugram/pkg/video"
)

func TestDeviceLists(t *testing.T) {
	for _, tc := range []struct {
		mac  bool
		list string
	}{
		{true, "[AVFoundation @ abc] [0] FaceTime\n[AVFoundation @ abc] [1] Capture screen 0\n[AVFoundation @ abc] AVFoundation audio devices:\n[AVFoundation @ abc] [0] Mic"},
		{false, "[dshow @ abc] \"Webcam\" (video)\n[dshow @ abc] \"Mic\" (audio)"},
	} {
		if videos, audios := parseDevices(tc.list, tc.mac); len(videos) != 1 || len(audios) != 1 {
			t.Errorf("%v %v", videos, audios)
		}
	}
}

// FFmpeg's own picture stands for a camera: the first input is none.
func TestCapture(t *testing.T) {
	testenv.Integration(t, "FFmpeg")
	ff := video.ResolveFFmpeg("")
	if ff == "" {
		t.Skip("needs FFmpeg")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	size := image.Pt(320, 240)
	count := 0
	inputs := [][]string{{"-f", "no-such-format", "-i", "x"}, {"-re", "-f", "lavfi", "-i", "color=white:size=640x360:rate=30"}}
	err := capture(ctx, ff, inputs, size, func(p *image.YCbCr) {
		if p.Rect.Size() != size || p.Y[0] < 230 || p.Y[len(p.Y)-1] < 230 {
			t.Errorf("a picture of %v, %d", p.Rect, p.Y[0])
		}
		if count++; count == 24 {
			cancel()
		}
	})
	// One more may be on its way when it is told to end.
	if count < 24 || count > 26 || !errors.Is(err, context.Canceled) {
		t.Errorf("%d pictures: %v", count, err)
	}
	if err := capture(t.Context(), ff, inputs[:1], size, func(*image.YCbCr) {}); err == nil {
		t.Error("no camera is a camera")
	}
}
