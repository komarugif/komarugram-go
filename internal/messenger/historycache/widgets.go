// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"komarugram/internal/messenger/model"
)

// A widget's message keeps the height the widget settled at
// (model.Widget.Settled) in its payload, for its bubble to open at it, and
// the widget's localStorage (model.Widget.LocalStorage): the HTML of a
// widget never changes, so what is kept holds for the message Telegram
// sends anew, which has neither. Both go with the message: a message
// deleted has its payload dropped, and so does a chat's history or the
// cache cleared.

// maxWidgetStorage bounds a widget's localStorage as the cache keeps it:
// the SDK's quota is 4096 bytes of keys and values; their JSON may be some
// six times as long, escaped.
const maxWidgetStorage = 32 << 10

// keepWidgetHeight gives m, a widget's message about to be saved without
// the height its widget settled at or its localStorage, those the cache
// kept. tx is c's, c.mu held.
func keepWidgetHeight(ctx context.Context, tx *sql.Tx, m *model.Message) error {
	if m.Widget == nil || m.Widget.HTML == "" || m.Widget.Settled != 0 && m.Widget.LocalStorage != nil {
		return nil
	}
	var h sql.NullInt64
	var local sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT json_extract(CAST(payload AS TEXT),'$.Widget.Settled'), json_extract(CAST(payload AS TEXT),'$.Widget.LocalStorage') FROM messages WHERE chat=? AND id=? AND deleted=0`, m.Key.ChatID, m.Key.MessageID).Scan(&h, &local)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	w := *m.Widget
	if w.Settled == 0 && h.Valid && h.Int64 > 0 && h.Int64 <= model.WidgetMaxHeight {
		w.Settled = int(h.Int64)
	}
	if w.LocalStorage == nil && local.Valid && len(local.String) <= maxWidgetStorage {
		var values map[string]string
		if json.Unmarshal([]byte(local.String), &values) == nil && len(values) > 0 {
			w.LocalStorage = values
		}
	}
	m.Widget = &w
	return nil
}

// SetWidgetStorage keeps values as the localStorage of the widget of
// message id of chat; empty clears it. A message that is not a widget's, or
// not kept, is left as it is.
func (c *Cache) SetWidgetStorage(ctx context.Context, chat int64, id int, values map[string]string) error {
	size := 0
	for k, v := range values {
		size += len(k) + len(v)
		if !utf8.ValidString(k) || !utf8.ValidString(v) {
			// A lone surrogate, as WTF-8: JSON would not keep it as it is.
			return errors.New("historycache: a widget's storage that is not UTF-8")
		}
	}
	if size > maxWidgetStorage {
		return errors.New("historycache: a widget's storage over its quota")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(values) == 0 {
		_, err := c.db.ExecContext(ctx, `UPDATE messages SET payload=CAST(json_remove(CAST(payload AS TEXT),'$.Widget.LocalStorage') AS BLOB)
			WHERE chat=? AND id=? AND deleted=0 AND json_type(CAST(payload AS TEXT),'$.Widget') = 'object'`, chat, id)
		return err
	}
	b, err := json.Marshal(values)
	if err != nil {
		return err
	}
	_, err = c.db.ExecContext(ctx, `UPDATE messages SET payload=CAST(json_set(CAST(payload AS TEXT),'$.Widget.LocalStorage',json(?)) AS BLOB)
		WHERE chat=? AND id=? AND deleted=0 AND json_type(CAST(payload AS TEXT),'$.Widget') = 'object'`, string(b), chat, id)
	return err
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
