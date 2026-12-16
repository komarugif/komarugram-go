// SPDX-License-Identifier: Unlicense OR MIT

package chatmedia

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/hwvideo"
	"komarugram/pkg/mp4"
)

// gifVideo is the video of a GIF as playVideoFrames plays it: decoded in
// the sandbox (h264.Video) or by the GPU, in the helper (hwvideo.Video).
type gifVideo interface {
	Size() image.Point
	Pictures() int
	Time(i int) time.Duration
	Next(ctx context.Context) (int, error)
	Seek(ctx context.Context, t time.Duration) (int, error)
	SetFast(ctx context.Context, fast bool) error
	// Picture and PictureInto give nil where the picture could not be
	// had, as from a helper that ended.
	Picture(size image.Point) *image.RGBA
	PictureInto(dst *image.RGBA) *image.RGBA
	Close(ctx context.Context)
}

// noPicture is errNoPicture with why v gave no picture, where it tells.
func noPicture(v gifVideo) error {
	if e, ok := v.(interface{ Err() error }); ok && e.Err() != nil {
		return fmt.Errorf("%w: %w", errNoPicture, e.Err())
	}
	return errNoPicture
}

// errNoPicture is the error of a video whose decoder gave no picture.
var errNoPicture = errors.New("the decoder gave no picture")

// SetHardware makes the GIFs of the lists of them (GIFRow) decode on
// the GPU with client, or, with nil, as every other GIF. It runs on the UI
// goroutine. New workers capture the setting.
func (m *Manager) SetHardware(client *hwvideo.Client) {
	if m.hardware == client {
		return
	}
	m.hardware = client
	m.hardwareGIFs = nil
	m.Release()
}

// HardwareGIFs reports whether the GIFs of msgs, a row of a list of them,
// play one by one, each decoded on the GPU, and marks them to, as GIFRow
// does for its row: for a list that leaves some of a row's GIFs out of
// the row it plays (a profile's section of GIFs), to have those decoded
// as the others are. It runs on the UI goroutine.
func (m *Manager) HardwareGIFs(msgs []model.Message) bool { return m.hardwareRow(msgs) }

// hardwareRow reports whether the GIFs of a row of a list of GIFs
// play one by one, each decoded on the GPU, and marks them to. They do
// unless hardware decoding is off or failed, or failed for one of them:
// the row then plays as it did without, with one FFmpeg.
func (m *Manager) hardwareRow(msgs []model.Message) bool {
	if m.hardware == nil || m.paused || m.quiet || m.hardware.Failed() != nil {
		return false
	}
	for _, msg := range msgs {
		if msg.Kind != model.MessageGIF || msg.Media == nil || msg.Media.MIMEType == "image/gif" {
			return false
		}
		if _, failed := m.hardwareFailed.Load(msg.Media.ID); failed {
			return false
		}
	}
	if m.hardwareGIFs == nil {
		m.hardwareGIFs = map[string]bool{}
	}
	for _, msg := range msgs {
		m.hardwareGIFs[msg.Media.ID] = true
	}
	return len(msgs) > 0
}

// playGIFHardware plays an MP4 GIF decoded on the GPU whenever it is to
// animate, as playGIFSandbox does in the sandbox. played is false where it
// cannot: a file the hardware does not decode, or a helper that ended. The
// GIF, id, is then played in software, from now on.
func (m *Manager) playGIFHardware(ctx context.Context, e *entry, id string, data []byte, publish func(image.Image, error)) (played bool) {
	client := m.hardware
	fail := func(err error) bool {
		if ctx.Err() != nil {
			return true
		}
		if _, known := m.hardwareFailed.LoadOrStore(id, true); !known {
			log.Printf("GIF %s is decoded in software: %v", id, err)
		}
		m.changed()
		return false
	}
	if client == nil {
		return false
	}
	file, err := mp4.Demux(data)
	if err != nil {
		return fail(err)
	}
	for {
		if err := waitAnimation(ctx, e); err != nil {
			return true
		}
		from, resume := e.resumeAt()
		if !resume {
			from = -1
		}
		v, err := client.Open(file)
		if errors.Is(err, hwvideo.ErrStopped) {
			// Stopped as it opened, every window hidden: it is opened
			// again when the GIF is to animate.
			continue
		}
		if err != nil {
			return fail(err)
		}
		err = m.playVideoFrames(ctx, e, v, from, publish)
		v.Close(context.Background())
		if errors.Is(err, hwvideo.ErrStopped) {
			// The helper was stopped, every window hidden, not failed: the
			// GIF goes on in a new one when it is to animate again.
			continue
		}
		if err != nil {
			return fail(err)
		}
		if ctx.Err() != nil {
			return true
		}
	}
}
