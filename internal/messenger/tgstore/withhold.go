// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"slices"
	"time"

	"komarugram/internal/messenger/model"
)

// What the user deleted and may still undo is left out of the lists and the
// histories and asked of Telegram later, as Telegram Desktop does it
// (data_pending_messages.cpp, Entry::setPendingRemoval). It is not kept: a
// client that quits meanwhile has deleted nothing.

var _ model.Withholder = (*Store)(nil)

// WithholdRemoval implements model.Withholder.
func (s *Store) WithholdRemoval(plan model.RemovalPlan) (model.RemovalPlan, func()) {
	if !plan.Clear {
		return plan, s.withholding(s.history.withheld.Chat(plan.ChatID))
	}
	plan.UpTo = model.MessageID(s.newest(plan.ChatID))
	return plan, s.withholding(s.history.withheld.Through(plan.ChatID, plan.UpTo))
}

// WithholdMessages implements model.Withholder.
func (s *Store) WithholdMessages(chat int64, ids []model.MessageID) func() {
	return s.withholding(s.history.withheld.Messages(s.realChat(chat), ids))
}

// WithholdFolder implements model.FolderWithholder.
func (s *Store) WithholdFolder(folder int64) func() {
	return s.withholding(s.history.withheld.Folder(folder))
}

// withholding tells of a change of what is withheld, and of release's.
func (s *Store) withholding(release func()) func() {
	s.changed()
	return func() {
		release()
		s.changed()
	}
}

// withhold takes what is withheld from h, a copy of a history or a thread's.
// The caller holds c.mu.
func (c *conversation) withhold(chat int64, h *model.History) {
	if real, _ := c.threadChat(chat); real != 0 {
		chat = real
	}
	c.withheld.History(chat, h)
}

// lastNotWithheld is the preview of the newest message of chat left, where
// its history has it: elsewhere the list keeps the one it shows until the
// deletion is done.
func (s *Store) lastNotWithheld(chat int64) (model.Preview, time.Time, bool) {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	h := c.histories[chat]
	if h == nil || h.HasNewer {
		return model.Preview{}, time.Time{}, false
	}
	// From the end: an album is no longer than ten.
	var left []model.Message
	for i := len(h.Messages) - 1; i >= 0 && len(left) < 10; i-- {
		if m := h.Messages[i]; !m.Deleted && !c.withheld.Hides(m.Key) {
			left = append(left, m)
		}
	}
	slices.Reverse(left)
	last := lastAlbum(left)
	if len(last) == 0 {
		return model.Preview{}, time.Time{}, !h.HasOlder
	}
	peer := c.peers[chat]
	group := peer.Kind == "chat" || peer.Kind == "channel" && !peer.Rights.Broadcast
	return albumPreview(last, group), last[len(last)-1].Date, true
}
