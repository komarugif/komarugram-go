// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"komarugram/internal/messenger/model"
)

// deletedKept marks a message Telegram deleted that the cache keeps, as
// AyuGram's saved deleted messages: it stays in the history, and its
// payload says Deleted. 1 is a tombstone, which keeps nothing.
const deletedKept = 2

// SetKeep chooses whether messages Telegram deletes are kept, marked
// deleted, and whether what others' messages were before an edit is. The
// media an edit replaced are protected as those of deleted messages are: by
// deleted.
func (c *Cache) SetKeep(deleted, edits bool) {
	c.keepDeleted.Store(deleted)
	c.keepEdits.Store(edits)
}

// KeepsDeleted reports whether messages Telegram deletes are kept.
func (c *Cache) KeepsDeleted() bool {
	return c.keepDeleted.Load()
}

func (c *Cache) markDeletedOnce(ctx context.Context, chat int64, ids []int, skip func(chat int64) bool) ([]model.Message, error) {
	if !c.keepDeleted.Load() {
		return nil, c.delete(ctx, chat, ids)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var kept []model.Message
	for _, id := range ids {
		chats := []int64{chat}
		if chat == 0 {
			chats, err = chatsOf(ctx, tx, id)
			if err != nil {
				return nil, err
			}
		}
		for _, one := range chats {
			if skip != nil && skip(one) {
				if _, err = tx.ExecContext(ctx, `UPDATE messages SET payload=NULL,deleted=1 WHERE chat=? AND id=?`, one, id); err != nil {
					return nil, err
				}
				if _, err = tx.ExecContext(ctx, `DELETE FROM media_refs WHERE chat=? AND message=? AND source IN (0,2)`, one, id); err != nil {
					return nil, err
				}
				continue
			}
			m, ok, err := markDeleted(ctx, tx, one, id)
			if err != nil {
				return nil, err
			}
			if ok {
				kept = append(kept, m)
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if len(kept) > 0 {
		// Their media may not download again: they are protected now.
		if err = c.loadProtectedLocked(); err != nil {
			return kept, err
		}
	}
	return kept, nil
}

// chatsOf are the chats, channels aside, that have a message of id.
func chatsOf(ctx context.Context, tx *sql.Tx, id int) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT chat FROM messages WHERE id=? AND chat > -1000000000000 AND deleted!=1`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var chat int64
		if err = rows.Scan(&chat); err != nil {
			return nil, err
		}
		out = append(out, chat)
	}
	return out, rows.Err()
}

// markDeleted marks message id of chat deleted, if the cache has it.
func markDeleted(ctx context.Context, tx *sql.Tx, chat int64, id int) (model.Message, bool, error) {
	var b []byte
	err := tx.QueryRowContext(ctx, `SELECT payload FROM messages WHERE chat=? AND id=? AND deleted!=1 AND payload IS NOT NULL`, chat, id).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Message{}, false, nil
	}
	if err != nil {
		return model.Message{}, false, err
	}
	var m model.Message
	if err = json.Unmarshal(b, &m); err != nil {
		return model.Message{}, false, err
	}
	if m.Deleted {
		return m, true, nil
	}
	m.Deleted = true
	m.ContentRevision = model.Revision(m)
	if b, err = json.Marshal(m); err != nil {
		return model.Message{}, false, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE messages SET payload=?,deleted=? WHERE chat=? AND id=?`, b, deletedKept, chat, id); err != nil {
		return model.Message{}, false, err
	}
	return m, true, refMessageTx(ctx, tx, &m, refMessage, true)
}

// keepEdit keeps the message m replaces when m is an edit that changed it
// (model.Message.ReplacedBy), as its version before the edit. The media of
// the version are protected when protect is set.
// It tells whether it protected any.
func keepEdit(ctx context.Context, tx querier, m model.Message, protect bool) (bool, error) {
	var b []byte
	err := tx.QueryRowContext(ctx, `SELECT payload FROM messages WHERE chat=? AND id=? AND deleted=0 AND payload IS NOT NULL`, m.Key.ChatID, m.Key.MessageID).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var old model.Message
	if err = json.Unmarshal(b, &old); err != nil {
		return false, err
	}
	if !old.ReplacedBy(m) {
		return false, nil
	}
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO edits(chat,id,at,payload,replaced) VALUES(?,?,?,?,?)`, m.Key.ChatID, m.Key.MessageID, old.VersionTime().Unix(), b, m.VersionTime().Unix())
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	return protect, refMessageTx(ctx, tx, &old, refEdit, protect)
}

// Edits are the versions message id of chat had before its edits, oldest
// first.
func (c *Cache) Edits(ctx context.Context, chat int64, id int) ([]model.Message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rows, err := c.db.QueryContext(ctx, `SELECT payload FROM edits WHERE chat=? AND id=? ORDER BY at`, chat, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Message
	for rows.Next() {
		var b []byte
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		var m model.Message
		if err = json.Unmarshal(b, &m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
