// SPDX-License-Identifier: Unlicense OR MIT

package chatmedia

import (
	"context"
	"errors"
	"image"
	"sync/atomic"
	"testing"
	"time"

	"komarugram/pkg/h264"
	"komarugram/pkg/mp4"
)

// systemVideo is a GIF of the system's decoder, which fails after left
// pictures.
type systemVideo struct {
	file   *mp4.File
	next   int
	left   int
	closed *atomic.Int32
}

func (v *systemVideo) Size() image.Point        { return image.Pt(v.file.Width, v.file.Height) }
func (v *systemVideo) Pictures() int            { return len(v.file.Times) }
func (v *systemVideo) Time(i int) time.Duration { return v.file.Times[i] }
func (v *systemVideo) Next(context.Context) (int, error) {
	if v.left--; v.left < 0 {
		return 0, errors.New("the media server died")
	}
	i := v.next % len(v.file.Times)
	v.next++
	return i, nil
}
func (v *systemVideo) Seek(context.Context, time.Duration) (int, error) { v.next = 0; return 0, nil }
func (v *systemVideo) SetFast(context.Context, bool) error              { return nil }
func (v *systemVideo) Picture(size image.Point) *image.RGBA {
	return image.NewRGBA(image.Rectangle{Max: size})
}
func (v *systemVideo) PictureInto(dst *image.RGBA) *image.RGBA { return dst }
func (v *systemVideo) Close(context.Context)                   { v.closed.Add(1) }

// A GIF plays with the system's decoder, and goes on in the sandbox once
// that fails; the sandbox chosen, the system is not asked.
func TestGIFPlaysWithTheSystem(t *testing.T) {
	source, msg := savedGIF(t)
	for _, c := range []struct {
		name          string
		sandbox       bool
		left          int
		opened, falls bool
	}{
		{"plays", false, 1 << 20, true, false},
		{"fails", false, 2, true, true},
		{"sandbox chosen", true, 1 << 20, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			var opened, closed, sandbox atomic.Int32
			m := NewShared(source, func() {})
			m.ConfigureDecoders(false, c.sandbox, "/nonexistent/ffmpeg")
			m.openSystem = func(_ context.Context, file *mp4.File) (gifVideo, error) {
				opened.Add(1)
				return &systemVideo{file: file, left: c.left, closed: &closed}, nil
			}
			m.avc.open = func(context.Context) (*h264.Runtime, error) {
				sandbox.Add(1)
				return nil, errors.New("no decoder in this test")
			}
			pictures := map[image.Image]bool{}
			for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
				im, row := savedFrame(m, msg)
				if row {
					t.Fatal("the row plays as one, with FFmpeg")
				}
				if im != nil {
					pictures[im] = true
				}
				if c.falls && sandbox.Load() > 0 || !c.falls && len(pictures) > 5 {
					break
				}
			}
			m.Close()
			if opened.Load() > 0 != c.opened || sandbox.Load() > 0 != c.falls {
				t.Errorf("opened %d decoders of the system's and %d sandboxes", opened.Load(), sandbox.Load())
			}
			if opened.Load() != closed.Load() {
				t.Errorf("%d decoders of the system's opened, %d closed", opened.Load(), closed.Load())
			}
		})
	}
}
