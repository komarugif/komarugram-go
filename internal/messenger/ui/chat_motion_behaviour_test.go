// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"

	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// Each switch of the settings turns its own animation off, and leaves the
// others: what it moves is there at once.
func TestAnimationSwitches(t *testing.T) {
	for _, c := range []struct {
		name   string
		kind   wdk.AnimationKind
		start  func(h *columnHarness)
		moving func(h *columnHarness) bool
	}{
		{"header", wdk.AnimationHeaderButtons, func(h *columnHarness) {
			p := h.a.history
			p.selection.setRow(p.messages[len(p.messages)-1].Key.MessageID, true)
		}, func(h *columnHarness) bool {
			shown := h.a.history.actions.bar.shown(layout.Context{Now: h.now, Values: map[string]any{}, Ops: new(op.Ops)}, h.a.selected, true)
			return shown < 1
		}},
		{"message_send", wdk.AnimationMessageSend, func(h *columnHarness) {
			p := h.a.history
			before := len(p.messages)
			p.composer.submit(h.a.selected, model.OutgoingMessage{Text: "hello"})
			waitFor(t, "the message", h.frame, func() bool { return len(p.messages) > before })
		}, func(h *columnHarness) bool { return len(h.a.history.flights) > 0 }},
		{"message_content", wdk.AnimationMessageContent, func(h *columnHarness) {
			poll, _ := h.a.store.(*mockstore.Store).Landmark("poll")
			h.a.OpenMessage(poll.ChatID, poll.MessageID)
			p := h.a.history
			waitFor(t, "the poll", h.frame, func() bool { return p.polls[poll.MessageID] != nil })
			h.frames(5)
			p.polls[poll.MessageID].authorResults = p.polls[poll.MessageID].revealed == 0
		}, func(h *columnHarness) bool {
			for _, st := range h.a.history.polls {
				if st.revealed > 0 && st.revealed < 1 {
					return true
				}
			}
			return false
		}},
		{"message_delete", wdk.AnimationMessageDelete, func(h *columnHarness) {
			p := h.a.history
			before, last := len(p.messages), p.messages[len(p.messages)-1]
			if err := h.a.store.(model.MessageDeleter).DeleteMessages(t.Context(), h.a.selected, []model.MessageID{last.Key.MessageID}, true); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "the message to go", h.frame, func() bool { return len(p.messages) < before })
		}, func(h *columnHarness) bool { return len(h.a.history.leavings) > 0 }},
	} {
		for _, off := range []bool{false, true} {
			h := newColumnHarness(t, image.Pt(1000, 700))
			h.a.open(chatPick{ID: mockstore.LandmarkChat})
			h.animated = true
			if off {
				h.disabled = c.kind
			} else {
				h.disabled = ^c.kind
			}
			h.frames(20)
			c.start(h)
			h.frames(3)
			if moving := c.moving(h); moving == off {
				t.Errorf("%s, off %t: it moves: %t", c.name, off, moving)
			}
			h.frames(240)
			if c.moving(h) {
				t.Errorf("%s, off %t: it has no end", c.name, off)
			}
		}
	}
}
