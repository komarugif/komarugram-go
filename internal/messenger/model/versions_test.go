// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"testing"
	"time"
)

func at(s int64) time.Time { return time.Unix(s, 0) }

// An edit of anything a message says makes a version of it; what Telegram
// stamps as an edit without one, or tells late, does not.
func TestReplacedBy(t *testing.T) {
	old := Message{Text: "text", Date: at(100), Kind: MessagePhoto, Media: &MessageMedia{ID: "photo/1/x"},
		Buttons: [][]MessageButton{{{Text: "1", Kind: "callback"}}},
		Poll:    &Poll{Question: "q", Answers: []PollAnswer{{Text: "a"}}},
		Todo:    &Todo{Title: "t", Items: []TodoItem{{ID: 1, Text: "task"}}},
		Place:   &Place{Lat: 1, Live: time.Hour}, WebPage: &WebPreview{URL: "https://a"}}
	for name, test := range map[string]struct {
		edit         func(*Message)
		shown, quiet bool
	}{
		"nothing":       {func(m *Message) {}, false, false},
		"text":          {func(m *Message) { m.Text = "other" }, true, true},
		"text removed":  {func(m *Message) { m.Text = "" }, true, true},
		"formatting":    {func(m *Message) { m.Entities = []Entity{{Kind: EntityBold, Length: 4}} }, true, true},
		"media":         {func(m *Message) { m.Media = &MessageMedia{ID: "photo/2/x"} }, true, true},
		"media removed": {func(m *Message) { m.Media = nil }, true, true},
		"size of media": {func(m *Message) { m.Media = &MessageMedia{ID: "photo/1/y"} }, false, false},
		"spoiler":       {func(m *Message) { m.MediaSpoiler = true }, true, true},
		"task added":    {func(m *Message) { m.Todo = &Todo{Title: "t", Items: append(m.Todo.Items, TodoItem{ID: 2})} }, true, true},
		"task done": {func(m *Message) {
			m.Todo = &Todo{Title: "t", Items: []TodoItem{{ID: 1, Text: "task", Completed: at(1)}}}
		}, false, false},
		"live location": {func(m *Message) { m.Place = &Place{Lat: 2, Live: time.Hour} }, false, false},
		"buttons":       {func(m *Message) { m.Buttons = [][]MessageButton{{{Text: "2", Kind: "callback"}}} }, true, false},
		"poll closed":   {func(m *Message) { m.Poll = &Poll{Question: "q", Answers: m.Poll.Answers, Closed: true} }, true, false},
		"votes":         {func(m *Message) { m.Poll = &Poll{Question: "q", Answers: []PollAnswer{{Text: "a", Voters: 3}}} }, false, false},
		"preview":       {func(m *Message) { m.WebPage = nil }, true, false},
		"reactions":     {func(m *Message) { m.Reactions = []Reaction{{Emoji: "❤", Count: 1}} }, false, false},
	} {
		next := old
		test.edit(&next)
		if old.ReplacedBy(next) {
			t.Errorf("%s: an edit without a date is one", name)
		}
		next.EditedAt = at(200)
		if got := old.ReplacedBy(next); got != test.shown {
			t.Errorf("%s: an edit shown is %v", name, got)
		}
		// Told late, after a newer edit.
		newer := old
		newer.EditedAt = at(300)
		if newer.ReplacedBy(next) {
			t.Errorf("%s: an edit from before replaces a newer one", name)
		}
		next.EditedAt, next.HiddenEditAt = time.Time{}, at(200)
		if got := old.ReplacedBy(next); got != test.quiet {
			t.Errorf("%s: an edit hidden is %v", name, got)
		}
	}
}

// The versions of a message are messages of their own, oldest first, at the
// times they came.
func TestVersions(t *testing.T) {
	m := Message{Key: MessageKey{ChatID: 1, MessageID: 5}, Text: "third", Date: at(100), EditedAt: at(300), Reactions: []Reaction{{Emoji: "❤", Count: 1}}, Comments: 2, CommentsOpen: true}
	first, second := m, m
	// A reaction came before the first edit: the text is as it was sent.
	first.Text, first.EditedAt, first.HiddenEditAt = "first", time.Time{}, at(150)
	second.Text, second.EditedAt = "second", at(200)
	got := Versions(m, []Message{second, first})
	if len(got) != 3 || VersionCount(got) != 3 {
		t.Fatalf("%d versions: %+v", len(got), got)
	}
	for i, want := range []struct {
		text string
		at   int64
	}{{"first", 100}, {"second", 200}, {"third", 300}} {
		v := got[i]
		if v.Text != want.text || !v.Date.Equal(at(want.at)) || v.VersionOf != 5 || !v.Local() || v.Key.MessageID >= 0 || IsProfilePhoto(v.Key.MessageID) || v.Reactions != nil || v.CommentsOpen {
			t.Errorf("version %d: %+v", i, v)
		}
		if i > 0 && v.Key.MessageID <= got[i-1].Key.MessageID {
			t.Errorf("version %d comes before the one it follows", i)
		}
		if o := v.Original(); o.Key != m.Key || o.Local() {
			t.Errorf("version %d is of %+v", i, o.Key)
		}
	}
	if got := Versions(m, nil); len(got) != 1 || got[0].Text != "third" {
		t.Errorf("without versions: %+v", got)
	}
}

// Each version of an album is the whole album, with its other parts as they
// were then; parts edited at once are one version.
func TestAlbumVersions(t *testing.T) {
	part := func(id int, text string, edited int64) Message {
		m := Message{Key: MessageKey{ChatID: 1, MessageID: MessageID(id)}, Text: text, Date: at(100), GroupedID: 7, Media: &MessageMedia{ID: "photo"}, ContentRevision: 1}
		if edited != 0 {
			m.EditedAt = at(edited)
		}
		return m
	}
	album := GroupAlbums([]Message{part(5, "a3", 400), part(6, "b2", 300)})[0]
	got := Versions(album, []Message{part(5, "a1", 0), part(5, "a2", 300), part(6, "b1", 0)})
	albums := GroupAlbums(got)
	if len(got) != 6 || len(albums) != 3 || VersionCount(got) != 3 {
		t.Fatalf("%d messages in %d albums, %d versions", len(got), len(albums), VersionCount(got))
	}
	for i, want := range [][2]string{{"a1", "b1"}, {"a2", "b2"}, {"a3", "b2"}} {
		parts := albums[i].Attachments
		if len(parts) != 2 || parts[0].Text != want[0] || parts[1].Text != want[1] {
			t.Errorf("version %d: %+v", i, parts)
		}
	}
}
