// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// entity is of kind over part of text, which has it once.
func entity(kind, text, part string) model.Entity {
	before, _, _ := strings.Cut(text, part)
	units := func(s string) int { return len(utf16.Encode([]rune(s))) }
	return model.Entity{Kind: kind, Offset: units(before), Length: units(part)}
}

// A spoiler is filled through, spaces and wide characters too, and what it
// covers wraps where it does uncovered.
func TestSpoilersAreFilled(t *testing.T) {
	const secret = "тайна 👨‍👩‍👧 из  нескольких слов, " + "которая не помещается в одну строку и продолжается на следующей"
	text := "начало " + secret + " конец"
	store := &oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{
		{Key: model.MessageKey{MessageID: 1}, Date: testNow, Text: text, Entities: []model.Entity{entity("spoiler", text, secret)}},
	}}
	h := newHarness(t, store, nil)
	covered := h.open("Мама")
	rows := func() []line { return h.a.chat.rows[0] }
	words := func(l line) (out string) {
		for _, s := range l {
			out += s.text
		}
		return out
	}
	was := append([]line(nil), rows()...)
	filled := 0
	for _, row := range was {
		text := words(row)
		first, last := strings.IndexRune(text, spoilerMark), strings.LastIndex(text, string(spoilerMark))
		if first < 0 {
			continue
		}
		filled++
		if rest := strings.Trim(text[first:last], string(spoilerMark)); rest != "" {
			t.Errorf("a gap %q in\n%s", rest, covered)
		}
	}
	if filled < 2 {
		t.Fatalf("%d rows are filled:\n%s", filled, covered)
	}
	h.want(covered, "начало █", "конец")
	h.wantNot(covered, "тайна", "слов")
	h.want(h.press(up, ctrlP), "тайна", "продолжается")
	if len(rows()) != len(was) {
		t.Fatalf("%d rows uncovered, %d covered", len(rows()), len(was))
	}
	for i, row := range rows() {
		if row.width() != was[i].width() {
			t.Errorf("row %d is %d wide, %d covered", i, row.width(), was[i].width())
		}
	}
}

// What is under a spoiler is told by nothing beside it: not by the address of
// a link there, nor in the list of chats and quotes, which fill it on one line.
func TestSpoilersTellNothing(t *testing.T) {
	const text = "см. тут\nи там"
	link := entity("url", text, "тут")
	link.URL = "https://secret.example/"
	entities := []model.Entity{link, entity("spoiler", text, "тут\nи")}
	if got, in := markText(text, entities, coverWords, false); len(in.links) != 0 || strings.Contains(got, "тут") {
		t.Errorf("covered it is %q with %v", got, in.links)
	}
	if got, in := markText(text, entities, uncovered, false); got != text || len(in.links) != 1 || got[in.links[0].from:in.links[0].to] != "тут" {
		t.Errorf("uncovered it is %q with %v", got, in.links)
	}
	if got := maskSpoilers(text, entities); got != "см. "+strings.Repeat(string(coveredCell), 5)+" там" {
		t.Errorf("on one line it is %q", got)
	}
}

// Block characters someone wrote are theirs: their spaces stay.
func TestBlocksOfOthersAreNoSpoilers(t *testing.T) {
	text := "██  ██ тайна " + string(coveredCell) + " " + string(coveredCell)
	m := model.Message{Text: text, Entities: []model.Entity{entity("spoiler", text, "тайна")}}
	v := &chatView{revealed: map[model.MessageID]bool{}}
	got := ""
	said, _ := v.words(m)
	for _, s := range filled(said, plain) {
		got += s.text
	}
	if want := "██  ██ █████ " + string(notCovered) + " " + string(notCovered); got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// previewStore has a spoiler in the last message of a chat.
type previewStore struct{ *mockstore.Store }

func (s previewStore) FolderDialogs() []model.Chat {
	chats := slices.Clone(model.DialogsOf(s.Store))
	for i := range chats {
		if chats[i].Title == "Мама" {
			text := "код [red] от двери"
			chats[i].Last = model.Preview{Text: text, Entities: []model.Entity{entity("spoiler", text, "от двери")}}
		}
	}
	return chats
}

// In the list of chats a spoiler is filled too, in the gray it has in the
// history, and brackets beside it are no tags.
func TestSpoilerInTheList(t *testing.T) {
	h := newHarness(t, previewStore{mockstore.New(testNow, 0)}, nil)
	h.want(h.draw(), "код [red] ████████")
	x, y := h.find("████████")
	for i, want := range []bool{false, true, true, false} {
		at := []int{x - 1, x, x + 7, x + 8}[i]
		if c, _, style, _ := h.screen.GetContent(at, y); (c == spoilerMark) != want || want && style != cover {
			t.Errorf("cell %d is %q in %v", at, c, style)
		}
	}
}

// Spoilers uncovered stay so while the chat is the open one, the list looked
// at between, and are covered again once another was opened.
func TestSpoilersAreCoveredAgain(t *testing.T) {
	const text = "вот тайна"
	store := &oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{
		{Key: model.MessageKey{MessageID: 1}, Date: testNow, Text: text, Entities: []model.Entity{entity("spoiler", text, "тайна")}},
	}}
	h := newHarness(t, store, nil)
	h.open("Мама")
	h.want(h.press(up, ctrlP), "вот тайна")
	h.press(escape, escape)
	h.want(h.open("Мама"), "вот тайна")
	h.press(escape, escape)
	h.want(h.open("Анна"), "вот █████")
	h.press(escape, escape)
	h.want(h.open("Мама"), "вот █████")
}
