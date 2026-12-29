// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"fmt"
	"slices"
	"time"

	"komarugram/internal/messenger/model"
)

var _ model.ScheduledMessagesStore = (*Store)(nil)

func (s *Store) ScheduledRevision() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scheduledRevision
}

// A scheduled file must not take the media ID of the next history message.
func sentMediaID(chat int64, id model.MessageID, out model.OutgoingMessage) string {
	if !out.Schedule.IsZero() {
		return fmt.Sprintf("demo/scheduled/%d/%d/%d", chat, out.RandomID, id)
	}
	return fmt.Sprintf("demo/sent/%d/%d", chat, id)
}

// schedule puts a batch in its peer's queue, leaving the history, the
// chat preview and the demo bot alone. The caller holds s.mu.
func (s *Store) schedule(chat int64, when model.Schedule, messages []model.Message) {
	if s.scheduled == nil {
		s.scheduled = make(map[int64][]model.ScheduledMessage)
		s.scheduledLast = make(map[int64]model.ScheduledID)
	}
	queue := s.scheduled[chat]
	for _, m := range messages {
		s.scheduledLast[chat]++
		m.Key.MessageID = 0
		m.Date = when.At
		queue = append(queue, model.ScheduledMessage{
			ID: s.scheduledLast[chat], Schedule: when, Message: m,
		})
	}
	s.scheduledRevision++
	s.scheduled[chat] = queue
}

func (s *Store) ScheduledMessages(ctx context.Context, chat int64) ([]model.ScheduledMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	queue := slices.Clone(s.scheduled[chat])
	s.mu.Unlock()
	model.SortScheduled(queue)
	return queue, nil
}

// The demo has no other device to sync with.
func (s *Store) RefreshScheduledMessages(ctx context.Context, chat int64, ids ...model.ScheduledID) error {
	return ctx.Err()
}

func (s *Store) EditScheduledMessage(ctx context.Context, chat int64, id model.ScheduledID, edit model.ScheduledEdit) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := edit.Schedule.Validate(1); err != nil {
		return err
	}
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, item := range s.scheduled[chat] {
		if item.ID != id {
			continue
		}
		if edit.Text != nil {
			if err := model.CheckEdit(item.Message, *edit.Text); err != nil {
				return err
			}
			item.Message.Text = *edit.Text
			item.Message.Entities = slices.Clone(edit.Entities)
		}
		if !edit.Schedule.IsZero() {
			item.Schedule = edit.Schedule
			item.Message.Date = edit.Schedule.At
		}
		item.Message.EditedAt = time.Now()
		item.Message.ContentRevision++
		s.scheduledRevision++
		s.scheduled[chat][i] = item
		if group := item.Message.GroupedID; group != 0 && !edit.Schedule.IsZero() {
			for j := range s.scheduled[chat] {
				if part := &s.scheduled[chat][j]; part.Message.GroupedID == group {
					part.Schedule, part.Message.Date = edit.Schedule, edit.Schedule.At
				}
			}
		}
		return nil
	}
	return model.ErrEditForbidden
}

func (s *Store) DeleteScheduledMessages(ctx context.Context, chat int64, ids []model.ScheduledID) error {
	return s.finishScheduled(ctx, chat, ids, false)
}

func (s *Store) SendScheduledMessages(ctx context.Context, chat int64, ids []model.ScheduledID) error {
	return s.finishScheduled(ctx, chat, ids, true)
}

func (s *Store) finishScheduled(ctx context.Context, chat int64, ids []model.ScheduledID, send bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	queue := s.scheduled[chat]
	wanted, err := model.ScheduledSelection(queue, ids)
	if err != nil {
		return err
	}
	if send {
		h := s.histories[chat]
		h.Messages = slices.Clone(h.Messages)
		next := model.MessageID(1)
		if n := len(h.Messages); n != 0 {
			next = h.Messages[n-1].Key.MessageID + 1
		}
		model.SortScheduled(queue)
		now := time.Now()
		for _, item := range queue {
			if !wanted[item.ID] {
				continue
			}
			m := item.Message
			m.Key.MessageID, m.Date = next, now
			h.Messages = append(h.Messages, m)
			next++
		}
		h.Revision++
		s.histories[chat] = h
		s.setLast(chat, h.Messages)
	}
	s.scheduledRevision++
	s.scheduled[chat] = slices.DeleteFunc(queue, func(m model.ScheduledMessage) bool { return wanted[m.ID] })
	return nil
}
