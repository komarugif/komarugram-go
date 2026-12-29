// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// reactStore changes the reactions to its messages, or refuses with err.
type reactStore struct {
	*oneStore
	err     error
	toggled []model.Reaction
}

func (s *reactStore) ToggleReaction(m model.Message, r model.Reaction, report func(error)) {
	s.toggled = append(s.toggled, r)
	if s.err != nil {
		report(s.err)
		return
	}
	s.messages = slices.Clone(s.messages)
	for i := range s.messages {
		if s.messages[i].Key == m.Key {
			s.messages[i].Reactions = model.ToggleReaction(s.messages[i].Reactions, r, 1)
		}
	}
}

func newReactHarness(t *testing.T, set func(*Options), messages ...model.Message) (*harness, *reactStore) {
	for i := range messages {
		messages[i].Key.MessageID, messages[i].Date = model.MessageID(i+1), testNow
	}
	store := &reactStore{oneStore: &oneStore{Store: mockstore.New(testNow, 0), messages: messages}}
	h := newHarness(t, store, set)
	h.open("Мама")
	return h, store
}

// reversed is what of the history is drawn as chosen.
func (h *harness) reversed() (out string) {
	for i := range h.a.chat.messages {
		for _, row := range h.a.chat.block(i) {
			for _, s := range row {
				if _, _, attrs := s.style.Decompose(); attrs&tcell.AttrReverse != 0 {
					out += s.text
				}
			}
		}
	}
	return out
}

// Reactions are gone through after the links; Enter puts one and takes it back,
// and one that was the account's alone may be put again.
func TestReactions(t *testing.T) {
	const text = "пост https://go.dev"
	h, store := newReactHarness(t, nil, model.Message{Text: text, Entities: []model.Entity{linkTo(text, "https://go.dev", "")},
		Reactions: []model.Reaction{{Paid: true, Count: 9}, {Emoji: "🎉", Count: 1, Chosen: true}, {Emoji: "🔥", Count: 5}}})
	// The account's own goes by the votes of others.
	h.want(h.draw(), "⭐ 9  🔥 5  🎉 1")
	h.want(h.press(up), "Enter откроет: https://go.dev")
	h.want(h.press(right), "Enter поставит реакцию: 🔥")
	if got := h.reversed(); got != "🔥 5" {
		t.Errorf("%q is chosen", got)
	}
	h.want(h.press(enter), "🔥 6", "Enter уберёт реакцию: 🔥")
	h.wantNot(h.draw(), "🎉")
	h.want(h.press(enter), "🔥 5", "Enter поставит реакцию: 🔥")

	// The frame that shows it tells what Enter does now.
	m, r, _ := h.a.chat.chosenReaction()
	h.a.react(m, r)
	h.want(h.draw(), "🔥 6", "Enter уберёт реакцию: 🔥")
	store.messages[0].Reactions = []model.Reaction{{Emoji: "🔥", Count: 1, Chosen: true}}
	h.want(h.press(enter), "🔥 0", "Enter поставит реакцию: 🔥")
	h.want(h.press(enter), "🔥 1")
	h.press(enter)
	h.wantNot(h.press(left), "🔥")
	// Enter sends what is written, whatever is chosen.
	store.messages[0].Reactions = []model.Reaction{{Emoji: "🔥", Count: 1}}
	n := len(store.toggled)
	h.draw()
	h.want(h.press(right, "ф"), "Реакция: 🔥")
	h.press(enter)
	if len(store.toggled) != n {
		t.Error("it reacted in place of sending")
	}
}

// Coming to a message chooses no reaction: an Enter would send it.
func TestReactionsAreNotChosenByThemselves(t *testing.T) {
	h, store := newReactHarness(t, nil,
		model.Message{Text: "раз", Reactions: []model.Reaction{{Emoji: "👍", Count: 1}}},
		model.Message{Text: "два", Reactions: []model.Reaction{{Emoji: "👍", Count: 2}}})
	h.want(h.press(up), "реакция")
	h.press(enter)
	h.press(up, enter)
	if len(store.toggled) != 0 {
		t.Fatalf("it reacted with %v", store.toggled)
	}
	h.want(h.press(right, enter), "Enter уберёт реакцию: 👍")
	if m := store.messages[0]; m.Reactions[0].Count != 2 {
		t.Errorf("the first has %v", m.Reactions)
	}
}

// Where the account cannot react there is nothing to choose; a refusal is told.
func TestReactionsRefused(t *testing.T) {
	thumb := []model.Reaction{{Emoji: "👍", Count: 1}}
	h, _ := newReactHarness(t, nil, model.Message{Text: "раз", Deleted: true, Reactions: thumb})
	h.wantNot(h.press(up, right), "Enter поставит")

	h, store := newReactHarness(t, nil, model.Message{Text: "раз", Reactions: thumb})
	store.err = errors.New("REACTION_INVALID")
	h.press(up, right, enter)
	h.settle()
	h.want(h.draw(), "Реакция не изменилась: REACTION_INVALID")

	h, store = newReactHarness(t, func(o *Options) { o.ReadOnly = true }, model.Message{Text: "раз", Reactions: thumb})
	h.want(h.press(up, right, enter), "реакции не ставятся")
	if len(store.toggled) != 0 {
		t.Error("it reacted in the read-only mode")
	}
}

// Those that do not fit go on in the next row whole, and a click on one there
// puts it.
func TestReactionsWrapAndClick(t *testing.T) {
	var many []model.Reaction
	for i, e := range strings.Fields("👍 🔥 🥰 👏 😁 🤔 🤯 😱 🤬 😢 🎉 🤩 🤮 💩 🙏 👌 🤡 🥱 🥴 😍") {
		many = append(many, model.Reaction{Emoji: e, Count: 5000 - i})
	}
	h, store := newReactHarness(t, nil, model.Message{Text: "раз", Reactions: many})
	h.draw()
	v := h.a.chat
	rows := v.areas[0]
	last := rows[len(rows)-1]
	if len(rows) != len(many) || last.at.Min.Y == rows[0].at.Min.Y {
		t.Fatalf("%d reactions, the last at %v", len(rows), last.at)
	}
	for _, area := range rows {
		if area.at.Max.X > v.w || area.at.Dx() != 7 {
			t.Errorf("%s is at %v of %d", area.place.reaction.Emoji, area.at, v.w)
		}
	}
	seen := v.visible()
	h.a.clickMessage(v, last.at.Min.X+1, seen[0].start+last.at.Min.Y)
	if len(store.toggled) != 1 || store.toggled[0].Emoji != "😍" {
		t.Errorf("a click reacted with %v", store.toggled)
	}
	h.want(h.draw(), "😍 4982")
}

// An album's are its first message's, after all its parts.
func TestAlbumReactions(t *testing.T) {
	photo := func(id string) model.Message {
		return model.Message{Kind: model.MessagePhoto, GroupedID: 7, Media: &model.MessageMedia{ID: id, Width: 10, Height: 10}}
	}
	one, two := photo("a"), photo("b")
	one.Reactions = []model.Reaction{{Emoji: "👍", Count: 1}}
	h, store := newReactHarness(t, nil, one, two)
	h.press(up)
	h.want(h.press(right), "Enter поставит реакцию: 👍")
	if got := h.reversed(); got != "👍 1" {
		t.Errorf("%q is chosen", got)
	}
	h.want(h.press(enter), "👍 2")
	if len(store.toggled) != 1 {
		t.Errorf("toggled %v", store.toggled)
	}
}
