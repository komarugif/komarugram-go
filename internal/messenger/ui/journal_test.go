// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"testing"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

func (h *columnHarness) accountEvents() {
	h.a.changeVisibility(func(v *preferences.Visibility) { v.Journal.Sidebar = true })
	h.a.section = section{kind: sectionJournal}
	waitFor(h.t, "account events", h.frame, func() bool { return h.a.journal != nil && h.a.journal.result == nil })
}

func TestJournalSidebar(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	shown := func() bool {
		return slices.ContainsFunc(h.a.navigationSlots(), func(e drawerEntry) bool { return navigationID(e) == "journal" })
	}
	if shown() {
		t.Fatal("journal visible by default")
	}
	h.accountEvents()
	if !shown() {
		t.Fatal("missing journal")
	}
	j := h.a.journal
	count := len(j.events)
	if count < 5 {
		t.Fatal(count)
	}
	h.tap("В сети")
	waitFor(t, "online", h.frame, func() bool { return j.result == nil })
	for _, e := range j.events {
		if e.Kind != model.JournalOnline {
			t.Fatal(e)
		}
	}
	h.tap("Упоминания")
	waitFor(t, "both filters", h.frame, func() bool { return j.result == nil })
	if !slices.ContainsFunc(j.events, func(e model.JournalEvent) bool { return e.Kind == model.JournalMention }) {
		t.Fatal("no mention")
	}
	h.tap("В сети")
	h.tap("Упоминания")
	waitFor(t, "all events again", h.frame, func() bool { return len(j.events) == count })
	h.a.changeVisibility(func(v *preferences.Visibility) { v.Journal.Sidebar = false })
	h.frame()
	if shown() || h.a.section.kind != sectionAll {
		t.Fatal("journal stayed visible")
	}
}
