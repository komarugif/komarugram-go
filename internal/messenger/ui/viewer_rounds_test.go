// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"fmt"
	"testing"

	"gioui.org/io/key"

	"komarugram/internal/messenger/model"
)

// Each pair is a page, including pairs made up entirely of voice notes.
type voicePages struct{ model.SharedMediaSource }

func voiceItem(id model.MessageID) model.Message {
	m := model.Message{Key: model.MessageKey{ChatID: 1, MessageID: id}, Kind: model.MessageVoice,
		Media: &model.MessageMedia{ID: fmt.Sprint(id), Width: 240, Height: 240}}
	switch id {
	case 1, 5, 8, 11:
		m.Kind = model.MessageRound
	}
	return m
}

func (voicePages) SharedMedia(ctx context.Context, chat int64, kind model.SharedKind, before model.MessageID, limit int) (model.SharedPage, error) {
	if kind != model.SharedVoice || chat != 1 {
		return model.SharedPage{}, fmt.Errorf("unexpected section %d/%s", chat, kind)
	}
	if before == 0 {
		before = 15
	}
	page := model.SharedPage{Total: 14}
	for i := before - 1; i > 0 && len(page.Messages) < 2; i-- {
		page.Messages = append(page.Messages, voiceItem(i))
		page.Next, page.More = i, i > 1
	}
	return page, ctx.Err()
}

func TestViewerRoundVoicePages(t *testing.T) {
	h := newViewerHarness(t)
	v := h.viewer
	v.shared = voicePages{}
	m := voiceItem(8)
	v.OpenRounds(m, []model.Message{voiceItem(7), m, voiceItem(9)})
	h.until("both ends of the voice section", func() bool {
		_, _, exhausted, _, _ := v.snapshot()
		return exhausted[0] && exhausted[1]
	})
	h.frame()
	items, _, _, _, _ := v.snapshot()
	if v.rounds == nil || v.inline != nil || len(items) != 4 || v.current != 8 || v.rounds.position != 2 {
		t.Fatalf("got %d items with current %d", len(items), v.current)
	}
	if n, total, ok := v.place(items, v.currentIndex(items)); !ok || n != 3 || total != 4 {
		t.Fatalf("round position %d/%d, known %t", n, total, ok)
	}
	for _, step := range []struct {
		key  key.Name
		want model.MessageID
	}{{key.NameLeftArrow, 5}, {key.NameLeftArrow, 1}, {key.NameRightArrow, 5}, {key.NameEnd, 11}} {
		h.key(step.key)
		if v.current != step.want {
			t.Fatalf("got %d after %s, want %d", v.current, step.key, step.want)
		}
	}
}
