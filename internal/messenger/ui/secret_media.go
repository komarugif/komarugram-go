// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"image"
	"io"
	"math"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"gio-mw/token"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

// The private transcript uses the spoiler cover for attachments that must
// be opened explicitly. Ordinary spoilers retain their reveal gesture.
func timedSecretMedia(m model.Message) bool {
	return m.MediaSpoiler && model.IsSecretDialog(m.Key.ChatID)
}

// Only an explicit user action can open timed media. Keep its continuation
// on the UI goroutine while the worker fetches and commits the receipt.
type secretOpening struct {
	progress atomic.Int64
	stop     surface
	message  model.Message
	random   int64
	ready    <-chan error
	cancel   context.CancelFunc
	show     func()
	travel   func(layout.Context, *mediaViewer)
}

func (p *secretPage) cancelOpening() {
	if o := p.opening; o != nil {
		o.cancel()
		p.opening = nil
	}
}

func (p *secretPage) requestOpen(m model.Message, show func()) {
	if !m.MediaSpoiler || m.Outgoing {
		show()
		return
	}
	for _, row := range p.messages {
		if model.MessageID(row.LocalID) != m.Key.MessageID {
			continue
		}
		if row.Opened || row.Expires > 0 {
			// Includes timers already running when upgrading the client.
			show()
		} else if p.online && p.opening == nil && row.Read && row.TimedMedia() {
			// Wait for the file without blocking the conversation. Recheck
			// visibility on the UI goroutine before committing a receipt.
			ctx, cancel := context.WithCancel(context.Background())
			ready := make(chan error, 1)
			p.opening = &secretOpening{message: m, random: row.RandomID, show: show, ready: ready, cancel: cancel}
			opening := p.opening
			data, invalidate := p.data, p.invalidate
			go func() {
				defer invalidate()
				defer cancel()
				defer crash.Recover("load private attachment", func(e *crash.Panic) { ready <- e })
				r, n, closeStream, err := data.MediaStream(ctx, m)
				if err == nil {
					_, err = io.Copy(opening, io.NewSectionReader(r, 0, n))
					closeStream()
				}
				ready <- err
			}()
		}
		return
	}
}

func (p *secretPage) updateOpening(a *App, gtx layout.Context) {
	o := p.opening
	if o == nil {
		return
	}
	if !p.inChat() || a.outOfSight || o.message.Key.ChatID != p.chat.ID || p.busy(a) {
		p.cancelOpening()
		return
	}
	if p.results != nil {
		return
	}
	for _, row := range p.messages {
		if row.RandomID != o.random || model.MessageID(row.LocalID) != o.message.Key.MessageID {
			continue
		}
		if o.ready != nil && p.online && !row.Opened {
			select {
			case err := <-o.ready:
				if err != nil {
					p.problem = "failed"
					p.cancelOpening()
					return
				}
				o.ready = nil
			default:
				return
			}
			p.begin(secretchat.List, secretchat.Operation{Kind: secretchat.OpenContent, RandomID: row.RandomID})
			return
		}
		p.cancelOpening()
		if row.Opened && row.Expires > gtx.Now.Unix() {
			p.prepare(a, gtx, a.catalog())
			o.show()
			if o.travel != nil && p.viewer != nil && p.viewer.open {
				o.travel(gtx, p.viewer)
			}
		}
		return
	}
	p.cancelOpening()
}

// Keep timed items out of both the strip and its prefetch queue. Open
// each on its own, including album members.
func (p *secretPage) showMedia(a *App, m model.Message, at time.Duration, alone bool) {
	p.requestOpen(m, func() {
		v := p.mediaViewer(a)
		var known []model.Message
		if !m.MediaSpoiler && !alone {
			known = slices.DeleteFunc(p.page.viewerItems(), timedSecretMedia)
		}
		switch {
		case m.Kind == model.MessageVideo:
			v.OpenVideo(p.chat.ID, m, known, at)
		case m.Kind == model.MessageGIF:
			v.OpenGIF(p.chat.ID, m, known)
		case alone:
			v.OpenAlone(p.chat.ID, m)
		default:
			v.Open(p.chat.ID, m, known)
		}
	})
}

type secretCountdown struct {
	until time.Time
	ttl   int
}

func (t secretCountdown) badge(gtx layout.Context, d int) layout.Dimensions {
	left := t.until.Sub(gtx.Now)
	if left <= 0 {
		return layout.Dimensions{}
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second / 10)})
	size := image.Pt(d, d)
	fillRounded(gtx, token.NewMatColorFromHexRGBA(0x000000a0), size, d/2)
	ring(gtx, d, min(1, float32(left.Seconds()/float64(t.ttl))), false, 0)
	gtx.Constraints = layout.Exact(size)
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		text := strconv.Itoa(int(math.Ceil(left.Seconds())))
		return label(gtx, text, token.TypestyleLabelLarge, token.NewMatColorFromHexRGB(0xffffff), 1)
	})
}

// Show the remaining lifetime even while the viewer controls are hidden.
func (p *secretPage) viewerTimer(gtx layout.Context) {
	if timer, ok := p.data.timers[p.viewer.current]; ok {
		layout.NE.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: viewerBar + 4, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return timer.badge(gtx, gtx.Dp(44))
			})
		})
	}
}

func (p *chatPage) recordingTime(gtx layout.Context, m model.Message, text string, l localization.Catalog) string {
	if m.TimedMedia() {
		if s, ok := p.source.(model.MediaTimers); ok {
			if until, active := s.MediaDeadline(m.Key); active && !until.IsZero() {
				left := max(1, int(math.Ceil(until.Sub(gtx.Now).Seconds())))
				gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second)})
				return text + " · " + attachmentDuration(l, left)
			}
		}
		return text + " · " + attachmentDuration(l, m.MediaTTL)
	}
	if p.secret != nil && timedSecretMedia(m) {
		if timer, ok := p.secret.data.timers[m.Key.MessageID]; ok {
			left := int(math.Ceil(timer.until.Sub(gtx.Now).Seconds()))
			if left > 0 {
				gtx.Execute(op.InvalidateCmd{At: timer.until.Add(-time.Duration(left-1) * time.Second)})
				return text + " · " + secretDuration(l, left)
			}
		}
	}
	return text
}

func (s *secretConversation) MediaStream(ctx context.Context, m model.Message) (io.ReaderAt, int64, func(), error) {
	if m.Key.ChatID != s.id || m.Media == nil {
		return nil, 0, nil, secretchat.ErrOperation
	}
	if store, ok := s.store.(interface {
		SecretStream(context.Context, model.Message) (io.ReaderAt, int64, func(), error)
	}); ok && m.Media.Size > secretchat.PartSize && m.Kind != model.MessageSticker {
		return store.SecretStream(ctx, m)
	}
	b, err := s.Media(ctx, m)
	if err != nil {
		return nil, 0, nil, err
	}
	return bytes.NewReader(b), int64(len(b)), func() { clear(b) }, nil
}

type secretUploads interface {
	SecretUploadStatus(model.MessageKey) (model.UploadStatus, bool)
	CancelSecretUpload(model.MessageKey)
}

func (s *secretConversation) UploadStatus(key model.MessageKey) (model.UploadStatus, bool) {
	if store, ok := s.store.(secretUploads); ok && key.ChatID == s.id {
		return store.SecretUploadStatus(key)
	}
	return model.UploadStatus{}, false
}

func (s *secretConversation) CancelUpload(key model.MessageKey) {
	if store, ok := s.store.(secretUploads); ok && key.ChatID == s.id {
		store.CancelSecretUpload(key)
	}
}

func (o *secretOpening) Write(b []byte) (int, error) {
	o.progress.Add(int64(len(b)))
	return len(b), nil
}
