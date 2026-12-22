// SPDX-License-Identifier: Unlicense OR MIT

package chatmedia

import (
	"context"
	"image"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/internal/pagevideo"
)

// pageGIFRetained is how long a GIF the page plays is kept off screen, for a
// list scrolled back.
const pageGIFRetained = 5 * time.Second

// playGIFPage plays an MP4 GIF with a <video> of the page, once it is to
// animate, until ctx is done: the view shows it with Status.Hole, over the
// stills published here. played is false where the page does not play it.
func (m *Manager) playGIFPage(ctx context.Context, e *entry, msg model.Message, data []byte, publish func(image.Image, error)) (played bool) {
	if !pagevideo.Supported {
		return false
	}
	if waitAnimation(ctx, e) != nil {
		return true
	}
	e.mu.Lock()
	box := e.box
	e.mu.Unlock()
	clip, err := pagevideo.Open(ctx, data, msg.Media.MIMEType, box, func(im image.Image) { publish(im, nil) }, m.changed)
	if err != nil {
		return ctx.Err() != nil
	}
	defer clip.Close()
	if at, ok := e.resumeAt(); ok {
		clip.Seek(at)
	}
	e.mu.Lock()
	e.page = clip
	e.mu.Unlock()
	m.changed()
	<-ctx.Done()
	return true
}
