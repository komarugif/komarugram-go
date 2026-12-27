// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"testing"

	"komarugram/internal/messenger/filters"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// The history leaves out what the filter hides, and the chat's menu shows
// it again.
func TestHistoryFiltered(t *testing.T) {
	h := newMenuHarness(t, func(_ *menuStore, messages []model.Message) {
		messages[4].Text = "buy now, promo"
		messages[6].Text = "PROMO again"
	})
	p := h.page
	p.filter = filters.Compile(preferences.Filters{Enabled: true, InChats: true, Patterns: []preferences.FilterPattern{{Text: "promo", CaseInsensitive: true}}})
	h.frames(2)
	if len(p.messages) != 18 || p.filtered != 2 {
		t.Fatalf("%d messages shown, %d filtered", len(p.messages), p.filtered)
	}
	actions := p.chatMenuActions()
	found := false
	for _, a := range actions {
		found = found || a == chatMenuFiltered
	}
	if !found {
		t.Fatal("the chat's menu does not offer the filtered messages")
	}
	p.showFiltered = map[int64]bool{1: true}
	p.revision = 0
	h.frames(2)
	if len(p.messages) != 20 {
		t.Fatalf("%d messages shown with the filtered ones", len(p.messages))
	}
}
