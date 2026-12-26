// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"

	"komarugram/internal/messenger/model"
)

// demoMarks are the messages of the demo's chats with unread mentions and
// reactions, by chat.
func demoMarks() map[int64][model.UnreadMarks][]model.MessageID {
	return map[int64][model.UnreadMarks][]model.MessageID{
		// The team's group names the account twice; Anna's reaction is to an
		// old message.
		3: {{150, 260}, {200}},
		2: {nil, {120}},
	}
}

// markDemo gives the chats of demoMarks their counts, which the list shows.
func (s *Store) markDemo() {
	s.marked = demoMarks()
	for i := range s.chats {
		if m, ok := s.marked[s.chats[i].ID]; ok {
			s.chats[i].UnreadMentions, s.chats[i].UnreadReactions = len(m[model.UnreadMentions]), len(m[model.UnreadReactions])
		}
	}
}

// Marked implements model.UnreadMarker.
func (s *Store) Marked(chat int64, kind model.UnreadMark) (int, []model.MessageID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := s.marked[chat][kind]
	return len(ids), ids
}

// SeeMarked implements model.UnreadMarker.
func (s *Store) SeeMarked(chat int64, kind model.UnreadMark, seen []model.MessageID) {
	s.keepMarked(chat, kind, func(id model.MessageID) bool { return !slices.Contains(seen, id) })
}

// ReadMarked implements model.UnreadMarker.
func (s *Store) ReadMarked(ctx context.Context, chat int64, kind model.UnreadMark) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.keepMarked(chat, kind, func(model.MessageID) bool { return false })
	return nil
}

func (s *Store) keepMarked(chat int64, kind model.UnreadMark, keep func(model.MessageID) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.marked[chat]
	var left []model.MessageID
	for _, id := range m[kind] {
		if keep(id) {
			left = append(left, id)
		}
	}
	if len(left) == len(m[kind]) {
		return
	}
	m[kind] = left
	s.marked[chat] = m
	chats := slices.Clone(s.chats)
	for i := range chats {
		if chats[i].ID == chat {
			chats[i].SetMarks(kind, len(left))
		}
	}
	s.chats = chats
}

var _ model.UnreadMarker = (*Store)(nil)
