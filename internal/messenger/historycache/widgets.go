// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"database/sql"
	"errors"

	"komarugram/internal/messenger/model"
)

// A widget's message keeps the height the widget settled at
// (model.Widget.Settled) in its payload, for its bubble to open at it: the
// HTML of a widget never changes, so the height kept holds for the message
// Telegram sends anew, which has none.

// keepWidgetHeight gives m, a widget's message about to be saved without
// the height its widget settled at, the height the cache kept. tx is c's,
// c.mu held.
func keepWidgetHeight(ctx context.Context, tx *sql.Tx, m *model.Message) error {
	if m.Widget == nil || m.Widget.Settled != 0 || m.Widget.HTML == "" {
		return nil
	}
	var h sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT json_extract(CAST(payload AS TEXT),'$.Widget.Settled') FROM messages WHERE chat=? AND id=? AND deleted=0`, m.Key.ChatID, m.Key.MessageID).Scan(&h)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if h.Valid && h.Int64 > 0 && h.Int64 <= model.WidgetMaxHeight {
		w := *m.Widget
		w.Settled = int(h.Int64)
		m.Widget = &w
	}
	return nil
}

// SetWidgetHeight keeps height as the one the widget of message id of chat
// settled at, within the bubble's bounds; a message that is not a widget's,
// or not kept, is left as it is.
func (c *Cache) SetWidgetHeight(ctx context.Context, chat int64, id int, height int) error {
	if height < model.WidgetMinHeight || height > model.WidgetMaxHeight {
		return errors.New("historycache: a widget's height out of bounds")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.db.ExecContext(ctx, `UPDATE messages SET payload=CAST(json_set(CAST(payload AS TEXT),'$.Widget.Settled',?) AS BLOB)
		WHERE chat=? AND id=? AND deleted=0 AND json_type(CAST(payload AS TEXT),'$.Widget') = 'object'`, height, chat, id)
	return err
}
