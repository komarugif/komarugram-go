// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"slices"
	"testing"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// What a spoiler covers is not said, neither of a message shown nor of one
// that has just come.
func TestReaderSpoilers(t *testing.T) {
	entities := []model.Entity{{Kind: model.EntitySpoiler, Offset: 5, Length: 6}}
	h := newInteractionHarness(t, model.TextRuns("safe secret", entities))
	if s := semanticsOf(&h.router); len(s.labeled("safe [•••]")) != 1 || len(s.labeled("safe secret")) != 0 {
		t.Errorf("a covered message reads\n%s", s)
	}
	h.row.revealed = true
	h.frame()
	if s := semanticsOf(&h.router); len(s.labeled("safe secret")) != 1 {
		t.Errorf("a revealed message reads\n%s", s)
	}

	message := func(id model.MessageID, text string) model.Message {
		return model.Message{Key: model.MessageKey{MessageID: id}, SenderName: "Ann", Text: text}
	}
	old, own, came := message(1, "old"), message(2, "own"), message(3, "safe secret")
	own.Outgoing, came.Entities = true, entities
	got := new(chatPage).arrivals([]model.Message{old, own, came}, 1, localization.For("en"))
	if want := []string{"Ann: safe [•••]"}; !slices.Equal(got, want) {
		t.Errorf("said %q, not %q", got, want)
	}
}
