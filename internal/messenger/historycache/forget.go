// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"database/sql"
	"math"
)

// ForgetChat takes the messages of chat up to upTo out of the cache, all of
// them: those kept deleted and the versions before edits too, as the account
// cleared its history, or deleted the chat. Clearing the cache itself, which
// keeps those, is RunMessages.
//
// The history is cut first, then its messages go in batches, between which
// others have the cache: stopped halfway, what is left is of no history.
func (c *Cache) ForgetChat(ctx context.Context, chat int64, upTo int) error {
	if err := c.roomy(func() error { return c.cutChat(ctx, chat, upTo) }); err != nil {
		return err
	}
	for more := true; more; {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.roomy(func() (e error) { more, e = c.forgetBatch(ctx, chat, upTo); return }); err != nil {
			return err
		}
	}
	return c.forgetRows(ctx, chat, upTo)
}

// cutChat leaves the messages of chat up to upTo out of every span.
func (c *Cache) cutChat(ctx context.Context, chat int64, upTo int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	err := c.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := cutHistory(ctx, tx, chat, math.MinInt, upTo); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM kv WHERE key=?`, ArchivedKey(chat))
		return err
	})
	if err != nil {
		return err
	}
	if c.cuts == nil {
		c.cuts = map[int64]cuts{}
	}
	now := c.cuts[chat]
	now.any++
	now.tail++
	c.cuts[chat] = now
	return nil
}

// forgetBatch deletes the oldest messages of chat up to upTo with all that is
// kept of them, and after the last of them what has no message left; more is
// false then.
func (c *Cache) forgetBatch(ctx context.Context, chat int64, upTo int) (more bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	err = c.inTx(ctx, func(tx *sql.Tx) error {
		var n int64
		var last sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT count(*),max(id) FROM (SELECT id FROM messages WHERE chat=? AND id<=? ORDER BY id LIMIT ?)`, chat, upTo, clearBatch).Scan(&n, &last); err != nil {
			return err
		}
		more = n == clearBatch
		until := int64(upTo)
		if more {
			until = last.Int64
		}
		for _, q := range []string{
			`DELETE FROM media_refs WHERE source<>3 AND chat=? AND message<=?`,
			`DELETE FROM edits WHERE chat=? AND id<=?`,
			`DELETE FROM messages WHERE chat=? AND id<=?`,
		} {
			if _, err := tx.ExecContext(ctx, q, chat, until); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || more {
		return more, err
	}
	return false, c.loadProtectedLocked()
}

// inTx runs do in a transaction, kept when it returns no error. The caller
// holds mu.
func (c *Cache) inTx(ctx context.Context, do func(*sql.Tx) error) error {
	if c.closed {
		return errClosed
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = do(tx); err != nil {
		return err
	}
	return tx.Commit()
}
