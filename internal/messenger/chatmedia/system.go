// SPDX-License-Identifier: Unlicense OR MIT

package chatmedia

import (
	"context"
	"image"
	"log"

	"komarugram/pkg/mediacodec"
	"komarugram/pkg/mp4"
	"komarugram/pkg/vp9"
)

func openSystemVideo(ctx context.Context, file *mp4.File) (gifVideo, error) {
	v, err := mediacodec.OpenMP4(ctx, file)
	if err != nil {
		return nil, err // Not a nil *mediacodec.File in an interface.
	}
	return v, nil
}

// systemGIFs reports whether GIFs play with the system's decoders.
func (m *Manager) systemGIFs() bool { return m.openSystem != nil && !m.gifWASM }

// playGIFSystem plays an MP4 GIF with a decoder of the system's whenever it
// is to animate, as playGIFSandbox does in the sandbox. played is false where
// it cannot, or no more: a file the system does not decode, or every decoder
// it has in use. The GIF then plays without it until it is loaded again.
func (m *Manager) playGIFSystem(ctx context.Context, e *entry, id string, data []byte, publish func(image.Image, error)) (played bool) {
	fail := func(err error) bool {
		if ctx.Err() != nil {
			return true
		}
		if _, known := m.systemFailed.LoadOrStore(id, true); !known {
			log.Printf("GIF %s is not decoded by the system: %v", id, err)
		}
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
		v, err := m.openSystem(ctx, file)
		if err != nil {
			return fail(err)
		}
		err = m.playVideoFrames(ctx, e, v, from, publish)
		v.Close(context.Background())
		if err != nil {
			return fail(err)
		}
		if ctx.Err() != nil {
			return true
		}
	}
}

// openSticker opens the video sticker in data, decoded by the system where e
// is, and in rt's sandbox otherwise.
func (m *Manager) openSticker(ctx context.Context, rt *vp9.Runtime, e *entry, name string, data []byte) (*vp9.Sticker, error) {
	if e.systemSticker {
		return rt.OpenStickerWith(ctx, name, data, mediacodec.StickerFrames)
	}
	return rt.OpenSticker(ctx, name, data)
}
