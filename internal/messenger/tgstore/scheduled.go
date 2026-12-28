// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"slices"

	"komarugram/internal/messenger/model"
)

var _ model.ScheduledMessagesStore = (*Store)(nil)

// Until the send path supports explicit schedules, never turn one into
// an immediate send (or the short delay of Ghost.SendLater).
var errScheduleUnsupported = errors.New("scheduled sending is not available")

// ScheduledMessages reads the peer queue without needing a connection.
// Thread IDs are local to the session, so only filter after reading it.
func (s *Store) ScheduledMessages(ctx context.Context, chat int64) ([]model.ScheduledMessage, error) {
	c := s.history
	c.mu.Lock()
	peer, top := c.threadChat(chat)
	topic, cache := c.isTopic(chat), c.cache
	c.mu.Unlock()
	if cache == nil || peer == 0 {
		return nil, nil
	}
	messages, err := cache.ScheduledMessages(ctx, peer)
	if err != nil || top == 0 {
		return messages, err
	}
	return slices.DeleteFunc(messages, func(m model.ScheduledMessage) bool {
		return !inThread(m.Message, top, topic)
	}), nil
}
