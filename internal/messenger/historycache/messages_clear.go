// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"time"

	"komarugram/internal/messenger/model"
)

// Messages are cleared on the user's request (docs/DATA_AND_STORAGE.md,
// "Clearing messages"): those Telegram has too. A batch goes with the spans
// and the verified ranges over it, in one transaction, the oldest first, so
// that wherever it stops, what is left of a chat's history says of itself no
// more than is there.

// ErrCut is a span or a verified range refused: messages of the chat were
// cleared since its Mark was taken, perhaps those it is of.
var ErrCut = errors.New("historycache: messages cleared meanwhile")

// clearBatch is how many messages go in a transaction: the cache is held for
// one, and the history has it between them.
const clearBatch = 500

// cuts counts the times messages of a chat were cleared, and those its newest
// span went whole.
type cuts struct{ any, tail uint64 }

// Mark is a moment of a chat's cache. A span is added for messages saved after
// it with AddSpanSince: one cleared between the two would leave a hole the
// span tells nothing of.
type Mark struct {
	chat int64
	cuts cuts
	// tail refuses only what the newest span went before.
	tail bool
}

// MarkOf is chat's cache now.
func (c *Cache) MarkOf(chat int64) Mark {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Mark{chat: chat, cuts: c.cuts[chat]}
}

// Tail is m for what is added to the newest span as it was at m, which older
// messages cleared since do not concern.
func (m Mark) Tail() Mark {
	m.tail = true
	return m
}

// heldLocked tells whether nothing was cleared since m. The caller holds mu.
func (c *Cache) heldLocked(m Mark) bool {
	now := c.cuts[m.chat]
	return now.tail == m.cuts.tail && (m.tail || now.any == m.cuts.any)
}

// ClearedMessages is a plan of clearing: up to which message of each chat.
type ClearedMessages struct {
	account string
	db      os.FileInfo
	upTo    map[int64]int
}

// PlanMessages plans clearing the messages of chats, all of them when nil,
// older than before, or all when it is zero, and adds to total what that is.
func (c *Cache) PlanMessages(ctx context.Context, chats map[int64]bool, before time.Time, total *model.MessagesPlan) (*ClearedMessages, error) {
	c.mu.Lock()
	closed, path := c.closed, c.databaseFile()
	c.mu.Unlock()
	if closed {
		return nil, errClosed
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	reach, err := c.reachable(ctx)
	if err != nil {
		return nil, err
	}
	plan := &ClearedMessages{account: c.account, db: info, upTo: map[int64]int{}}
	for chat := int64(math.MinInt64); ; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var next sql.NullInt64
		if err := c.query(ctx, `SELECT min(chat) FROM messages WHERE chat>?`, []any{chat}, &next); err != nil {
			return nil, err
		}
		if !next.Valid {
			return plan, nil
		}
		chat = next.Int64
		if chats != nil && !chats[chat] {
			continue
		}
		if err := c.planChat(ctx, chat, before, reach[chat], plan, total); err != nil {
			return nil, err
		}
	}
}

// query reads one row, the cache taken for it alone.
func (c *Cache) query(ctx context.Context, q string, args []any, out ...any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.db.QueryRowContext(ctx, q, args...).Scan(out...)
}

// ordinary selects the messages of a chat Telegram has: not those it deleted,
// nor what has no id of its.
const ordinary = `chat=? AND id>0 AND deleted=0 AND payload IS NOT NULL`

func (c *Cache) planChat(ctx context.Context, chat int64, before time.Time, reachable bool, plan *ClearedMessages, total *model.MessagesPlan) error {
	var kept, n, size int64
	upTo := math.MaxInt
	if !before.IsZero() {
		first, err := c.firstSince(ctx, chat, before)
		if err != nil {
			return err
		}
		upTo = first - 1
	}
	if err := c.query(ctx, `SELECT count(*) FROM messages WHERE chat=? AND deleted=? AND id<=?`, []any{chat, deletedKept, upTo}, &kept); err != nil {
		return err
	}
	var last sql.NullInt64
	if err := c.query(ctx, `SELECT count(*),coalesce(sum(length(payload)),0),max(id) FROM messages WHERE `+ordinary+` AND id<=?`, []any{chat, upTo}, &n, &size, &last); err != nil {
		return err
	}
	total.Kept += kept
	switch {
	case n == 0:
	case !reachable:
		total.Gone += n
	default:
		total.Clear.Count += n
		total.Clear.Bytes += size
		if before.IsZero() {
			// The whole history goes, with the messages kept at its end and
			// what its spans say past them.
			if err := c.query(ctx, `SELECT max((SELECT max(id) FROM messages WHERE chat=?1),(SELECT coalesce(max(high),0) FROM spans WHERE chat=?1))`, []any{chat}, &last); err != nil {
				return err
			}
		}
		plan.upTo[chat] = int(last.Int64)
	}
	return nil
}

// firstSince is the first message of chat not older than at, or past all of
// them. Ids grow with time, so a few are looked at rather than all read.
func (c *Cache) firstSince(ctx context.Context, chat int64, at time.Time) (int, error) {
	low, high := 1, math.MaxInt
	var last sql.NullInt64
	if err := c.query(ctx, `SELECT max(id) FROM messages WHERE `+ordinary, []any{chat}, &last); err != nil || !last.Valid {
		return high, err
	}
	high = int(last.Int64) + 1
	for low < high {
		// The first message from the middle on tells for all between.
		mid := low + (high-low)/2
		var id int
		var b []byte
		err := c.query(ctx, `SELECT id,payload FROM messages WHERE `+ordinary+` AND id>=? ORDER BY id LIMIT 1`, []any{chat, mid}, &id, &b)
		if err != nil {
			return 0, err
		}
		var m struct{ Date time.Time }
		if err := json.Unmarshal(b, &m); err != nil {
			return 0, err
		}
		if m.Date.Before(at) {
			low = id + 1
		} else {
			high = mid
		}
	}
	return low, nil
}

// reachable are the chats whose messages Telegram gives the account again: the
// private ones, the groups it knows, the channels and supergroups it is in or
// that are public. One it was put out of, or that is gone, gives none, nor does
// one the cache knows nothing of.
func (c *Cache) reachable(ctx context.Context) (map[int64]bool, error) {
	var peers map[int64]struct {
		Kind, Username string
		Rights         struct{ Known, Left bool }
	}
	// Those changed since are read into the same map, over the others.
	for _, key := range []string{PeersKey, NewPeersKey} {
		if _, err := c.Get(ctx, key, &peers); err != nil {
			return nil, err
		}
	}
	out := make(map[int64]bool, len(peers))
	for id, p := range peers {
		switch p.Kind {
		case "user":
			out[id] = true
		case "chat":
			out[id] = p.Rights.Known
		case "channel":
			out[id] = p.Rights.Known && (!p.Rights.Left || p.Username != "")
		}
	}
	return out, nil
}

// RunMessages clears what plan says, telling progress how many have gone, and
// cleared of each chat as it is done. What is saved meanwhile, past the last
// message planned or read again from Telegram, stays.
func (c *Cache) RunMessages(ctx context.Context, plan *ClearedMessages, allocated Allocation, progress func(int64), cleared func(chat int64), result *model.CleanupResult) (err error) {
	c.mu.Lock()
	closed, account, path := c.closed, c.account, c.databaseFile()
	c.mu.Unlock()
	info, err := os.Stat(path)
	if closed || account != plan.account || err != nil || !os.SameFile(info, plan.db) {
		return ErrBusy
	}
	before, _ := allocated(path, info)
	start := result.Removed.Count
	defer func() {
		if result.Removed.Count == start {
			return
		}
		c.mergeText(ctx)
		c.compact()
		if st, e := os.Stat(path); e == nil {
			after, _ := allocated(path, st)
			result.Freed += before - after
		} else {
			result.Partial = true
		}
	}()
	for chat, upTo := range plan.upTo {
		for from := 0; ; {
			if err := ctx.Err(); err != nil {
				return err
			}
			var batch batch
			if err := c.roomy(func() (e error) { batch, e = c.clearBatch(ctx, chat, from, upTo); return }); err != nil {
				return err
			}
			result.Removed.Count += batch.count
			result.Removed.Bytes += batch.size
			if progress != nil {
				progress(result.Removed.Count)
			}
			if batch.count < clearBatch {
				break
			}
			from = batch.last
		}
		if err := c.forgetRows(ctx, chat, upTo); err != nil {
			return err
		}
		if cleared != nil {
			cleared(chat)
		}
	}
	return nil
}

// mergeText merges the parts of the index of the text, which keeps what is
// deleted from it until they are: some pages at a time, the cache let go
// between them.
func (c *Cache) mergeText(ctx context.Context) {
	for pages := -textMerge; ctx.Err() == nil; pages = textMerge {
		if !func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.closed {
				return false
			}
			var before, after int64
			if c.db.QueryRowContext(ctx, `SELECT total_changes()`).Scan(&before) != nil {
				return false
			}
			if _, err := c.db.ExecContext(ctx, `INSERT INTO message_text(message_text,rank) VALUES('merge',?)`, pages); err != nil {
				return false
			}
			// The insert itself is a change: more of them is work done.
			return c.db.QueryRowContext(ctx, `SELECT total_changes()`).Scan(&after) == nil && after-before >= 2
		}() {
			return
		}
	}
}

// textMerge is how many pages of the index of the text are merged at once.
const textMerge = 500

type batch struct {
	count, size int64
	last        int
}

// clearBatch clears the oldest messages of chat after from, up to upTo, and
// cuts what vouched for them.
func (c *Cache) clearBatch(ctx context.Context, chat int64, from, upTo int) (b batch, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return b, errClosed
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return b, err
	}
	defer tx.Rollback()
	var last sql.NullInt64
	const batchOf = `(SELECT id,length(payload) AS size FROM messages WHERE ` + ordinary + ` AND id>? AND id<=? ORDER BY id LIMIT ?)`
	if err = tx.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(size),0),max(id) FROM `+batchOf, chat, from, upTo, clearBatch).Scan(&b.count, &b.size, &last); err != nil || b.count == 0 && from == 0 {
		return batch{}, err
	}
	b.last = int(last.Int64)
	if b.count < clearBatch {
		// The last: the history is cut as far as it was to go.
		b.last = upTo
	}
	low := from + 1
	if from == 0 {
		low = math.MinInt
	}
	tail, err := cutHistory(ctx, tx, chat, low, b.last)
	if err != nil {
		return batch{}, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM kv WHERE key=?`, ArchivedKey(chat)); err != nil {
		return batch{}, err
	}
	// Their media stay the chat's, as those of a message found apart from
	// its history do, until they leave the cache.
	gone := `chat=? AND source=0 AND message IN (SELECT id FROM messages WHERE ` + ordinary + ` AND id>? AND id<=?)`
	args := []any{chat, chat, from, b.last}
	if _, err = tx.ExecContext(ctx, `UPDATE OR REPLACE media_refs SET source=2 WHERE `+gone+`
 AND (EXISTS(SELECT 1 FROM media WHERE media.object=media_refs.object) OR EXISTS(SELECT 1 FROM media_files WHERE media_files.object=media_refs.object))`, args...); err != nil {
		return batch{}, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM media_refs WHERE `+gone, args...); err != nil {
		return batch{}, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM messages WHERE `+ordinary+` AND id>? AND id<=?`, chat, from, b.last); err != nil {
		return batch{}, err
	}
	if err = tx.Commit(); err != nil {
		return batch{}, err
	}
	if c.cuts == nil {
		c.cuts = map[int64]cuts{}
	}
	now := c.cuts[chat]
	now.any++
	if tail {
		now.tail++
	}
	c.cuts[chat] = now
	return b, nil
}

// cutHistory takes low..high out of the spans and the verified ranges of chat;
// tail tells that its newest span went whole. A chat left with no span keeps
// one of message 0, which no chat has: without any, its messages would be read
// as one run (see Span), those kept deleted next to what is far from them.
func cutHistory(ctx context.Context, tx *sql.Tx, chat int64, low, high int) (tail bool, err error) {
	var newest sql.NullInt64
	if err = tx.QueryRowContext(ctx, `SELECT max(high) FROM spans WHERE chat=?`, chat).Scan(&newest); err != nil {
		return false, err
	}
	if !newest.Valid {
		// A chat from before the spans is one run.
		if _, err = tx.ExecContext(ctx, `INSERT INTO spans(chat,low,high) SELECT chat,min(id),max(id) FROM messages WHERE chat=? AND deleted!=1`, chat); err != nil {
			return false, err
		}
		if err = tx.QueryRowContext(ctx, `SELECT max(high) FROM spans WHERE chat=?`, chat).Scan(&newest); err != nil {
			return false, err
		}
	}
	for _, table := range []string{"spans", "verified"} {
		extra := ""
		if table == "verified" {
			extra = ",chain"
		}
		// What is left after it, then before it: a run cut in its middle
		// is two.
		if _, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO `+table+`(chat,low,high`+extra+`) SELECT chat,?,high`+extra+` FROM `+table+` WHERE chat=? AND low<=? AND high>?`, high+1, chat, high, high); err != nil {
			return false, err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE chat=? AND low>=? AND high<=?`, chat, low, high); err != nil {
			return false, err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE chat=? AND low>=? AND low<=?`, chat, low, high); err != nil {
			return false, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE `+table+` SET high=? WHERE chat=? AND low<? AND high>=?`, low-1, chat, low, low); err != nil {
			return false, err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO spans(chat,low,high) SELECT ?,0,0 WHERE NOT EXISTS(SELECT 1 FROM spans WHERE chat=?)`, chat, chat); err != nil {
		return false, err
	}
	var now int64
	err = tx.QueryRowContext(ctx, `SELECT max(high) FROM spans WHERE chat=?`, chat).Scan(&now)
	return now != newest.Int64, err
}

// forgetRows drops what the cache kept of how the messages of chat up to upTo
// were laid out, and where the chat was left, among them.
func (c *Cache) forgetRows(ctx context.Context, chat int64, upTo int) error {
	key := viewportKey(chat)
	var v model.Viewport
	ok, err := c.Get(ctx, key, &v)
	if err != nil {
		return err
	}
	if ok && !v.AtEnd && int(v.AnchorMessageID) <= upTo {
		if err := c.DeleteKey(ctx, key); err != nil {
			return err
		}
	}
	return c.roomy(func() error {
		c.mu.Lock()
		defer c.mu.Unlock()
		tx, err := c.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, table := range []string{"row_heights", "row_profiles"} {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE chat=? AND id<=?`, chat, upTo); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
}

// ArchivedKey is where the runs of chat's messages a saving of it put in the
// cache are kept (tgstore's archive.go), which it passes over the next time:
// clearing any of them forgets them, and the spans tell what is there.
func ArchivedKey(chat int64) string { return fmt.Sprintf("archive/%d", chat) }

// KeptDeleted are the messages of chat in low..high Telegram deleted that the
// cache keeps, the newest limit of them, oldest first, whatever spans hold
// them.
func (c *Cache) KeptDeleted(ctx context.Context, chat int64, low, high, limit int) ([]model.Message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rows, err := c.db.QueryContext(ctx, `SELECT payload FROM (SELECT id,payload FROM messages WHERE chat=? AND deleted=? AND id>=? AND id<=? ORDER BY id DESC LIMIT ?) ORDER BY id`, chat, deletedKept, low, high, limit)
	if err != nil {
		return nil, err
	}
	return readMessages(rows)
}
