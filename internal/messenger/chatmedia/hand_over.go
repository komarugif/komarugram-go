// SPDX-License-Identifier: Unlicense OR MIT

package chatmedia

import (
	"context"
	"strings"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/player"
)

// handedIdle is how long a file handed to another app is served with nothing
// asked of it: nobody tells when the app is done, and one paused at the end of
// what it read asks again when it is sought back.
const handedIdle = time.Hour

// handOver serves msg's file to an app that hand gives its address to, which
// plays it on its own from then on (player.HandsOver): until another file is
// handed over, or the app has asked nothing for long.
func (m *Manager) handOver(msg model.Message, start time.Duration, report func(error), hand func(source string, media player.Media) error) {
	m.wg.Go(func() {
		defer crash.Recover("chatmedia hand over", func(p *crash.Panic) { report(p) })
		ctx, cancel := context.WithCancel(m.ctx)
		defer cancel()
		stream, done, err := m.serve(ctx, msg, report)
		if err != nil {
			report(err)
			return
		}
		defer done()
		if err := hand(stream.URL(), handedMedia(msg, start)); err != nil {
			report(err)
			return
		}
		m.playMu.Lock()
		before := m.handed
		m.handed = cancel
		m.playMu.Unlock()
		if before != nil {
			before()
		}
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if stream.Idle() > handedIdle {
					return
				}
			}
		}
	})
}

// handedMedia is what an app is told of msg's file.
func handedMedia(msg model.Message, start time.Duration) player.Media {
	media := player.Media{Audio: msg.Kind == model.MessageVoice || msg.Kind == model.MessageMusic, Start: start}
	if f := msg.Media; f != nil {
		media.MIME = f.MIMEType
		media.Title = f.FileName
		if f.Title != "" {
			media.Title = strings.TrimPrefix(f.Performer+" — "+f.Title, " — ")
		}
		media.Audio = media.Audio || strings.HasPrefix(f.MIMEType, "audio/")
	}
	return media
}
