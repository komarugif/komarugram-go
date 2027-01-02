// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"slices"
	"testing"
	"time"
)

func TestWithholding(t *testing.T) {
	var w Withholding
	at := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	chats := []Chat{
		{ID: 1, Last: Preview{ID: 5, Text: "five"}, LastTime: at, Unread: 3},
		{ID: 2, Last: Preview{ID: 9, Text: "nine"}, LastTime: at.Add(-time.Hour)},
	}
	last := func(int64) (Preview, time.Time, bool) {
		return Preview{ID: 7, Text: "seven"}, at.Add(-2 * time.Hour), true
	}
	history := func(chat int64) History {
		h := History{Revision: 10, HasOlder: true}
		for id := MessageID(3); id <= 6; id++ {
			h.Messages = append(h.Messages, Message{Key: MessageKey{ChatID: chat, MessageID: id}})
		}
		w.History(chat, &h)
		return h
	}
	ids := func(h History) (out []MessageID) {
		for _, m := range h.Messages {
			out = append(out, m.Key.MessageID)
		}
		return out
	}
	if got := w.Chats(chats, last); &got[0] != &chats[0] {
		t.Fatal("a list nothing is left out of was copied")
	}

	gone := w.Chat(1)
	got := w.Chats(chats, last)
	if len(got) != 1 || got[0].ID != 2 || &w.Chats(chats, last)[0] != &got[0] {
		t.Fatalf("the chat deleted is listed, or the list is made anew: %+v", got)
	}
	gone()
	gone()
	if len(w.Chats(chats, last)) != 2 {
		t.Fatal("the chat is not back")
	}

	// A clearing leaves what came after it.
	before := w.Revision(10)
	back := w.Through(1, 5)
	if h := history(1); !slices.Equal(ids(h), []MessageID{6}) || h.HasOlder || h.Revision <= before {
		t.Fatalf("cleared: %+v", h)
	}
	if c := w.Chats(chats, last)[0]; !c.Last.IsZero() || c.Unread != 0 || c.LastTime != at {
		t.Fatalf("cleared, the list has %+v", c)
	}
	if h := history(2); len(h.Messages) != 4 || !h.HasOlder {
		t.Fatal("another chat was cleared")
	}
	back()

	back = w.Messages(2, []MessageID{4, 9})
	if h := history(2); !slices.Equal(ids(h), []MessageID{3, 5, 6}) || !h.HasOlder || !w.Hides(MessageKey{ChatID: 2, MessageID: 4}) || w.Hides(MessageKey{ChatID: 1, MessageID: 4}) {
		t.Fatalf("messages deleted: %+v", h)
	}
	if c := w.Chats(chats, last)[1]; c.Last.Text != "seven" {
		t.Fatalf("the list still has %+v", c.Last)
	}
	back()
	if h := history(2); len(h.Messages) != 4 || chats[1].Last.Text != "nine" || w.Chats(chats, last)[1].Last.Text != "nine" {
		t.Fatal("the messages are not back")
	}
}

func TestPinsRestored(t *testing.T) {
	for _, tc := range []struct {
		pinned, before, back, want []int64
		limit                      int
	}{
		{[]int64{1, 3}, []int64{1, 2, 3}, []int64{2}, []int64{1, 2, 3}, 0},
		{nil, []int64{1, 2, 3}, []int64{3, 1}, []int64{1, 3}, 0},
		// Never pinned, pinned again already, and past the limit.
		{[]int64{1}, []int64{1}, []int64{5}, []int64{1}, 0},
		{[]int64{2, 1}, []int64{1, 2}, []int64{2}, []int64{2, 1}, 0},
		{[]int64{4, 5}, []int64{1, 4}, []int64{1}, []int64{4, 5}, 2},
		// One pinned meanwhile keeps the top only where nothing was above.
		{[]int64{9, 1}, []int64{1, 2}, []int64{2}, []int64{9, 2, 1}, 0},
	} {
		if got := PinsRestored(tc.pinned, tc.before, tc.back, tc.limit); !slices.Equal(got, tc.want) {
			t.Errorf("PinsRestored(%v, %v, %v, %d) = %v, want %v", tc.pinned, tc.before, tc.back, tc.limit, got, tc.want)
		}
	}
}
