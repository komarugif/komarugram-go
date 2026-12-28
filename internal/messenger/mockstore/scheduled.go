// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"fmt"
	"slices"

	"komarugram/internal/messenger/model"
)

var _ model.ScheduledMessagesStore = (*Store)(nil)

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
	}
	queue := s.scheduled[chat]
	for _, m := range messages {
		m.Key.MessageID = 0
		m.Date = when.At
		queue = append(queue, model.ScheduledMessage{
			ID: model.ScheduledID(len(queue) + 1), Schedule: when, Message: m,
		})
	}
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
