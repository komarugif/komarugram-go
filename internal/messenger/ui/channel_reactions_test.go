// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"

	"komarugram/internal/messenger/model"
)

// Telegram's own reactions are chosen on the page, whatever the channel's level.
func TestManageStandardReactions(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	m := h.manageChannel()
	m.draft.Level = 0
	m.reactions()
	waitFor(t, "reactions", h.frame, func() bool { return m.top().job == nil })
	h.frames(2)
	h.tap("Добавить свой эмодзи")
	if len(m.stack) != 2 {
		t.Fatal("custom emoji are offered to a channel without a level")
	}
	if n := h.a.boosts.boost.need; n == nil || *n != (boostNeed{needReactions, 1}) {
		t.Fatal("no word of the level they take", n)
	}
	h.escape()
	waitFor(t, "back", h.frame, func() bool { return !h.a.boosts.shown() })
	h.frames(2)
	h.tap("Убрать все обычные")
	if m.top().valid() {
		t.Fatal("no reactions at all may be saved")
	}
	h.tap("🔥")
	h.tap("👍")
	h.tap("🔥")
	m.top().apply()
	waitFor(t, "saved", h.frame, func() bool { return len(m.stack) == 1 })
	got := m.draft.Reactions
	if got.All || len(got.Selected) != 1 || got.Selected[0] != (model.Reaction{Emoji: "👍"}) {
		t.Fatal(got.Selected)
	}
	m.reactions()
	waitFor(t, "read again", h.frame, func() bool { return m.top().job == nil })
	h.frames(2)
	h.tap("Включить все обычные")
	m.top().apply()
	waitFor(t, "saved all", h.frame, func() bool { return len(m.stack) == 1 })
	if !m.draft.Reactions.All {
		t.Fatal("all of them are not the setting for all")
	}
}
