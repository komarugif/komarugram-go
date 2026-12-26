// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"bytes"
	"encoding/json"
	"slices"
	"time"
)

// versionBase is above the ids of the photos of profiles and of the
// messages on their way, and below those of stories, so that the versions
// of a message are told from all of them.
const versionBase MessageID = -1 << 29

// lastEdit is when Telegram says the message was edited last, whether it
// asks to show that or not; zero for never.
func (m Message) lastEdit() time.Time {
	if m.EditedAt.After(m.HiddenEditAt) {
		return m.EditedAt
	}
	return m.HiddenEditAt
}

// VersionTime is since when the message is as m has it: its last edit, or
// when it was sent.
func (m Message) VersionTime() time.Time {
	if at := m.lastEdit(); !at.IsZero() {
		return at
	}
	return m.Date
}

// Original is m, a version of a message, under the key of that message, for
// what is asked of Telegram about it; any other message is as it is.
func (m Message) Original() Message {
	if m.VersionOf != 0 {
		m.Key.MessageID, m.VersionOf = m.VersionOf, 0
	}
	return m
}

// ReplacedBy tells whether next, the same message as Telegram has it later,
// is an edit that changed what m says: its text or the formatting of it,
// its media, its article, poll, checklist, place, link preview or buttons.
//
// Telegram stamps a message as edited for much that is no edit of it too: a
// reaction, a vote, a task done, a live location that moved. Most of those
// come with an edit it asks not to show, for which what changes on its own,
// the buttons a bot counts votes on and the previews, is not compared.
func (m Message) ReplacedBy(next Message) bool {
	if !next.lastEdit().After(m.lastEdit()) {
		return false
	}
	if m.Text != next.Text || !sameEntities(m.Entities, next.Entities) {
		return true
	}
	if m.Kind != next.Kind || !sameObject(m.Media, next.Media) || m.MediaSpoiler != next.MediaSpoiler {
		return true
	}
	if !sameTasks(m.Todo, next.Todo) || !samePlace(m.Place, next.Place) {
		return true
	}
	if next.EditedAt.IsZero() {
		return false
	}
	return !sameArticle(m.Rich, next.Rich) || !samePoll(m.Poll, next.Poll) || !samePreview(m.WebPage, next.WebPage) || !sameJSON(m.Buttons, next.Buttons)
}

func sameJSON(a, b any) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX != nil || errY != nil || bytes.Equal(x, y)
}

func sameEntities(a, b []Entity) bool {
	return len(a) == 0 && len(b) == 0 || len(a) == len(b) && sameJSON(a, b)
}

func sameObject(a, b *MessageMedia) bool {
	if a == nil || b == nil {
		return a == b
	}
	return MediaObject(a.ID) == MediaObject(b.ID)
}

// sameArticle takes an article cut short as the same as any: how much of it
// Telegram sends is not an edit, and its summary is the message's text.
func sameArticle(a, b *RichPage) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Part || b.Part || sameJSON(a.Blocks, b.Blocks)
}

func samePoll(a, b *Poll) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Question == b.Question && a.Closed == b.Closed && slices.EqualFunc(a.Answers, b.Answers, func(a, b PollAnswer) bool { return a.Text == b.Text })
}

func sameTasks(a, b *Todo) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Title == b.Title && slices.EqualFunc(a.Items, b.Items, func(a, b TodoItem) bool { return a.ID == b.ID && a.Text == b.Text })
}

func samePlace(a, b *Place) bool {
	if a == nil || b == nil {
		return a == b
	}
	// A live location moves all along: a version for each step is a track.
	return a.Live != 0 && b.Live != 0 || *a == *b
}

func samePreview(a, b *WebPreview) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.URL == b.URL
}

// Versions is the history of the edits of m, as messages of a chat, oldest
// first, m as it is now the last: kept are the versions its edits replaced
// (KeepStore.MessageEdits). An album is an album in each version, its other
// parts as they were at the time.
//
// Each has an id of its own, VersionOf the message it is a version of, and
// for its date when it became so; what others did with the message, as
// reactions and comments, is left out.
func Versions(m Message, kept []Message) []Message {
	parts := m.Attachments
	if len(parts) < 2 {
		parts = []Message{m}
	}
	type change struct {
		at   time.Time
		part int
		msg  Message
	}
	var changes []change
	shown := make([]Message, len(parts))
	var start time.Time
	for i, part := range parts {
		var all []Message
		for _, v := range kept {
			if v.Key.MessageID == part.Key.MessageID {
				all = append(all, v)
			}
		}
		slices.SortStableFunc(all, func(a, b Message) int { return a.VersionTime().Compare(b.VersionTime()) })
		all = append(all, part)
		shown[i] = all[0]
		if at := firstTime(all[0]); at.After(start) {
			start = at
		}
		for _, v := range all[1:] {
			changes = append(changes, change{v.VersionTime(), i, v})
		}
	}
	slices.SortStableFunc(changes, func(a, b change) int { return a.at.Compare(b.at) })
	var out []Message
	add := func(at time.Time) {
		group := int64(0)
		if len(parts) > 1 {
			group = int64(len(out) + 1)
		}
		for _, v := range shown {
			v.VersionOf = v.Key.MessageID
			v.Key.MessageID = versionBase + MessageID(len(out))
			v.GroupedID, v.Date, v.Attachments = group, at, nil
			v.Reactions, v.ReactionsListed = nil, false
			v.Comments, v.CommentsOpen, v.Commenters = 0, false, nil
			v.Views, v.Forwards = 0, 0
			v.MediaUnread, v.Keyboard, v.KeyboardHide = false, nil, false
			v.ContentRevision = Revision(v)
			out = append(out, v)
		}
	}
	add(start)
	for i := 0; i < len(changes); {
		at, changed := changes[i].at, map[int]bool{}
		// The parts of an album edited at once are one version of it.
		for ; i < len(changes) && changes[i].at.Equal(at) && !changed[changes[i].part]; i++ {
			shown[changes[i].part] = changes[i].msg
			changed[changes[i].part] = true
		}
		add(at)
	}
	return out
}

// firstTime is VersionTime of the oldest version there is: one with an edit
// Telegram hides, as of a reaction that came before any edit of the text,
// is still as it was sent.
func firstTime(m Message) time.Time {
	if m.EditedAt.IsZero() {
		return m.Date
	}
	return m.VersionTime()
}

// VersionCount is how many versions messages, as Versions gives them, are:
// an album is one.
func VersionCount(messages []Message) int {
	n := 0
	for i, m := range messages {
		if i == 0 || m.GroupedID == 0 || m.GroupedID != messages[i-1].GroupedID {
			n++
		}
	}
	return n
}
