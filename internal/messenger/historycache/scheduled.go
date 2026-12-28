// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"komarugram/internal/messenger/model"
)

// ReplaceScheduledMessages installs a complete peer queue atomically.
// Only a full reply, including a confirmed empty queue, replaces it.
func (c *Cache) ReplaceScheduledMessages(ctx context.Context, chat int64, messages []model.ScheduledMessage) error {
	return c.writeScheduled(ctx, chat, true, messages, nil)
}

// UpdateScheduledMessages applies a change to one peer's queue. Deletions
// concern queue IDs only, even when Telegram sent a message to history.
func (c *Cache) UpdateScheduledMessages(ctx context.Context, chat int64, messages []model.ScheduledMessage, deleted []model.ScheduledID) error {
	return c.writeScheduled(ctx, chat, false, messages, deleted)
}

func (c *Cache) writeScheduled(ctx context.Context, chat int64, replace bool, messages []model.ScheduledMessage, deleted []model.ScheduledID) error {
	return c.roomy(func() error {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.inTx(ctx, func(tx *sql.Tx) error {
			if replace {
				if _, err := tx.ExecContext(ctx, `DELETE FROM scheduled_messages WHERE chat=?`, chat); err != nil {
					return err
				}
			}
			q := prepared(tx)
			for _, m := range messages {
				key := m.Message.Key
				if m.ID <= 0 || key.AccountID != c.account || key.ChatID != chat || key.MessageID != 0 {
					return errors.New("historycache: invalid scheduled message key")
				}
				b, err := json.Marshal(m)
				if err != nil {
					return err
				}
				if _, err := q.ExecContext(ctx, `INSERT INTO scheduled_messages(chat,id,payload) VALUES(?,?,?)
					ON CONFLICT(chat,id) DO UPDATE SET payload=excluded.payload`, chat, m.ID, b); err != nil {
					return err
				}
			}
			for _, id := range deleted {
				if _, err := q.ExecContext(ctx, `DELETE FROM scheduled_messages WHERE chat=? AND id=?`, chat, id); err != nil {
					return err
				}
			}
			return nil
		})
	})
}

// ScheduledMessages reads only the peer's queue. It has no history spans,
// search index, read markers or record in the journal of edits.
func (c *Cache) ScheduledMessages(ctx context.Context, chat int64) ([]model.ScheduledMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errClosed
	}
	rows, err := c.db.QueryContext(ctx, `SELECT payload FROM scheduled_messages WHERE chat=?`, chat)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var messages []model.ScheduledMessage
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		var m model.ScheduledMessage
		if err := json.Unmarshal(b, &m); err != nil {
			return nil, err
		}
		messages = append(messages, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	model.SortScheduled(messages)
	return messages, nil
}

// ScheduledChats lists the peers to check after a reconnect, including
// queues kept by an earlier session which no window has opened yet.
func (c *Cache) ScheduledChats(ctx context.Context) ([]int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errClosed
	}
	rows, err := c.db.QueryContext(ctx, `SELECT DISTINCT chat FROM scheduled_messages`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var chats []int64
	for rows.Next() {
		var chat int64
		if err := rows.Scan(&chat); err != nil {
			return nil, err
		}
		chats = append(chats, chat)
	}
	return chats, rows.Err()
}
