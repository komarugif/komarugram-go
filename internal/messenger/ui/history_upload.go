// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
)

// uploadRedraw is how often a file on its way draws how far it went: the
// store tells nobody of a chunk, too many of them come.
const uploadRedraw = 100 * time.Millisecond

// uploadOf is what tells of m's upload, and m's key there. A row of the
// scheduled messages has a key of its own, and the outbox's in its entry.
func (p *chatPage) uploadOf(m model.Message) (model.UploadSource, model.MessageKey, bool) {
	if p.queue == nil || m.Scheduled == nil {
		source, ok := p.source.(model.UploadSource)
		return source, m.Key, ok
	}
	key := m.Key
	key.MessageID = model.MessageID(m.Scheduled.ID)
	source, ok := p.overChat.source.(model.UploadSource)
	return source, key, ok
}

// uploading tells how far m, a file on its way to Telegram, went. A message
// that failed shows that instead: it waits for the user, moving nowhere.
func (p *chatPage) uploading(gtx layout.Context, m model.Message) (model.UploadStatus, bool) {
	if job := p.composer.fileEditOf(m); job != nil {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(uploadRedraw)})
		return model.UploadStatus{Done: job.sent.Load(), Total: job.total.Load()}, true
	}
	if !m.Sending || m.SendError != "" && p.secret == nil {
		return model.UploadStatus{}, false
	}
	source, key, ok := p.uploadOf(m)
	if !ok {
		return model.UploadStatus{}, false
	}
	status, ok := source.UploadStatus(key)
	if ok || p.secret != nil && p.secret.online && m.Media != nil {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(uploadRedraw)})
	}
	return status, ok
}

// transferring tells how far m went, a file on its way to Telegram or a timed
// one on its way from it, which comes whole before it opens.
func (p *chatPage) transferring(gtx layout.Context, m model.Message) (model.UploadStatus, bool) {
	if o := p.openingOf(m); o != nil {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(uploadRedraw)})
		return model.UploadStatus{Done: o.progress.Load(), Total: m.Media.Size}, true
	}
	return p.uploading(gtx, m)
}

// cancelTransfer stops what transferring tells of.
func (p *chatPage) cancelTransfer(m model.Message) {
	if o := p.openingOf(m); o == nil {
		p.cancelUpload(m)
	} else if o.ready != nil {
		// Once it has come its timer is being started, and it opens.
		p.secret.cancelOpening()
	}
}

// openingOf is the opening of m, a timed file of a secret chat, while it is.
func (p *chatPage) openingOf(m model.Message) *secretOpening {
	if p.secret == nil || m.Media == nil {
		return nil
	}
	if o := p.secret.opening; o != nil && o.message.Key == m.Key {
		return o
	}
	return nil
}

// transferShare is the share of a file on its way, up or down, that a ring
// draws, below 0 before its size is known.
func transferShare(done, total int64) float32 {
	if total <= 0 {
		return -1
	}
	return min(1, float32(done)/float32(total))
}

// transferText is what the plate under a ring tells of a file on its way, as
// a file's row does; nothing before its size is known.
func transferText(done, total int64) string {
	if total <= 0 {
		return ""
	}
	return sendfiles.Size(done) + " / " + sendfiles.Size(total)
}

// transferPlateAt is where a plate lies under a ring of diameter in the middle
// of a tile: gap below it, in the middle, and inside the tile, over the ring's
// edge if it must be.
func transferPlateAt(tile, plate image.Point, diameter, gap int) image.Point {
	y := min((tile.Y+diameter)/2+gap, tile.Y-plate.Y-gap)
	return image.Pt(max(0, (tile.X-plate.X)/2), max(0, y))
}

// cancelUpload takes m out of its message, or ends the message with the last
// of its files; the database is no business of a frame.
func (p *chatPage) cancelUpload(m model.Message) {
	if job := p.composer.fileEditOf(m); job != nil {
		job.stop()
		return
	}
	source, key, ok := p.uploadOf(m)
	if !ok {
		return
	}
	if p.queue != nil && m.Scheduled != nil {
		p.queue.erase(true, m.Scheduled.ID)
	}
	go func() {
		defer crash.Recover("cancel upload", nil)
		source.CancelUpload(key)
	}()
}
