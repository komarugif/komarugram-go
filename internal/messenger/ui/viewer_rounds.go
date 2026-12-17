// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"

	"komarugram/internal/messenger/model"
)

func (v *mediaViewer) OpenRounds(m model.Message, known []model.Message) {
	if m.Kind != model.MessageRound || m.Media == nil {
		return
	}
	chat := m.Key.ChatID
	// A floating player can outlive the history window it came from.
	// In that case page around it, not around an unrelated window.
	if !queued(known, m.Key) {
		known = nil
	}
	m.Kind = model.MessageVideo
	v.openList(chat, m, mediaList{gallery: galleryRounds, items: roundPreviews(nil, chat, known)})
}

// Only the viewer copies are ordinary videos. Chat playback and the
// voice index still see video messages.
func roundPreviews(out []model.Message, chat int64, messages []model.Message) []model.Message {
	for _, m := range messages {
		if m.Kind == model.MessageRound && m.Media != nil && m.Key.ChatID == chat && !m.Deleted && m.StoryOf == nil {
			m.Kind = model.MessageVideo
			out = append(out, m)
		}
	}
	return out
}

func (v *mediaViewer) roundPage(ctx context.Context, chat int64, anchor model.MessageID, dir int) (model.GalleryPage, model.MessageID, error) {
	if src, ok := v.source.(model.RoundGallery); ok {
		page, err := src.ChatRounds(ctx, chat, anchor, dir, viewerPage)
		page.Messages = roundPreviews(nil, chat, page.Messages)
		return page, 0, err
	}
	// Stores with only the combined voice section page backwards.
	// Read newer results from the latest down to the loaded edge. On
	// the older side keep the raw cursor, even across audio-only pages.
	before := anchor
	if dir > 0 {
		before = 0
	}
	var page model.GalleryPage
	for {
		if err := ctx.Err(); err != nil {
			return page, 0, err
		}
		raw, err := v.shared.SharedMedia(ctx, chat, model.SharedVoice, before, viewerPage)
		if err != nil {
			return page, 0, err
		}
		for _, m := range raw.Messages {
			if dir > 0 && m.Key.MessageID > anchor || dir < 0 && m.Key.MessageID < anchor {
				page.Messages = roundPreviews(page.Messages, chat, []model.Message{m})
			}
		}
		// The section's total includes audio. Only the two ends of the
		// filtered gallery tell us how many circles there are.
		if !raw.More || raw.Next <= 0 || before != 0 && raw.Next >= before || dir > 0 && raw.Next <= anchor {
			return page, 0, nil
		}
		before = raw.Next
		if dir < 0 && len(page.Messages) > 0 {
			page.More = true
			return page, before, nil
		}
	}
}
