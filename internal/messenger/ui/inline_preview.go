// SPDX-License-Identifier: Unlicense OR MIT

package ui

import "komarugram/internal/messenger/model"

// Rows only ever append within one query. The first row identifies that
// query even if the user later types the same text in the same chat.
type inlinePreview struct {
	composer    *messageComposer
	first       *inlineRow
	opened      model.Message
	loaded      int
	requestedAt model.MessageID
}

func (b *inlinePanel) previewMessage(i int) (model.Message, bool) {
	row := b.rows[i]
	media := row.mediaResult()
	if row.disabled() || !media && row.preview == nil {
		return model.Message{}, false
	}
	r := row.result
	// Use row numbers in a gallery with no chat id. Two results may
	// share a file but send different messages, even on different pages.
	m := model.Message{
		Key:        model.MessageKey{MessageID: model.MessageID(i + 1)},
		SenderName: "@" + b.bot.Username,
		Kind:       r.ContentKind, Media: r.Content,
	}
	if m.Media == nil || !media {
		// A link or a web video may have only a poster.
		m.Kind, m.Media = model.MessagePhoto, r.Thumb
	}
	// Only the preview plays a round message as a regular video.
	if m.Kind == model.MessageRound {
		m.Kind = model.MessageVideo
	}
	return m, galleryInline.holds(m)
}

func (g *inlinePreview) active() bool {
	b := &g.composer.inline
	return g.composer.chat == b.chat && len(b.rows) > 0 && b.rows[0] == g.first
}

func (g *inlinePreview) appendResults(items []model.Message) []model.Message {
	b := &g.composer.inline
	for ; g.loaded < len(b.rows); g.loaded++ {
		if m, ok := b.previewMessage(g.loaded); ok {
			items = append(items, m)
		}
	}
	return items
}

func (v *mediaViewer) openInline(g *inlinePreview) {
	b := &g.composer.inline
	v.openList(b.chat, g.opened, mediaList{gallery: galleryInline, items: g.appendResults(nil), ended: [2]bool{true, b.next == ""}})
	v.inline = g
}

// The panel owns the request and its offset. Pick up its new results
// before handling the viewer's navigation, including a page already in flight.
func (g *inlinePreview) update(v *mediaViewer) {
	if !g.active() {
		v.Close()
		return
	}
	b := &g.composer.inline
	if g.loaded == len(b.rows) && v.ended[1] == (b.next == "") {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.items = g.appendResults(v.items)
	v.ended[1] = b.next == ""
}

func (g *inlinePreview) prefetch(id model.MessageID) {
	// A page may contain no previews. Don't keep asking while the
	// viewer is still on the same result.
	if g.requestedAt != id {
		g.requestedAt = id
		g.composer.nextInlinePage()
	}
}

func (g *inlinePreview) send(id model.MessageID) {
	if g.active() {
		g.composer.sendInline(int(id) - 1)
	}
}
