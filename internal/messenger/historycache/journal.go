// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"komarugram/internal/messenger/model"
)

var journalSchema = fmt.Sprintf(`
CREATE TABLE IF NOT EXISTS journal(
 id INTEGER PRIMARY KEY, kind INTEGER NOT NULL, at INTEGER NOT NULL,
 until INTEGER NOT NULL DEFAULT 0, chat INTEGER NOT NULL,
 message INTEGER NOT NULL DEFAULT 0, payload BLOB);
CREATE INDEX IF NOT EXISTS journal_at ON journal(at,id);
CREATE INDEX IF NOT EXISTS journal_chat ON journal(chat,at,id);
CREATE UNIQUE INDEX IF NOT EXISTS journal_mention ON journal(chat,message) WHERE kind=%d;
CREATE UNIQUE INDEX IF NOT EXISTS journal_online ON journal(chat,at) WHERE kind=%d;
CREATE TABLE IF NOT EXISTS admin_log(
 chat INTEGER NOT NULL,id INTEGER NOT NULL,at INTEGER NOT NULL,
 kind INTEGER NOT NULL,payload BLOB,PRIMARY KEY(chat,id));
CREATE TRIGGER IF NOT EXISTS admin_forget AFTER DELETE ON admin_log BEGIN
 DELETE FROM media_refs WHERE source=3 AND chat=old.chat AND message=old.id;
END;
CREATE INDEX IF NOT EXISTS admin_log_at ON admin_log(at);
CREATE INDEX IF NOT EXISTS edits_replaced ON edits(chat,replaced);`, model.JournalMention, model.JournalOnline)

func (c *Cache) journalWrite(ctx context.Context, refs bool, write func(*sql.Tx) error) error {
	return c.roomy(func() error {
		c.mu.Lock()
		defer c.mu.Unlock()
		tx, err := c.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err = write(tx); err != nil {
			return err
		}
		if err = tx.Commit(); err == nil && refs {
			if err = c.loadProtectedLocked(); err == nil {
				err = c.loadExemptLocked()
			}
		}
		return err
	})
}

func (c *Cache) SaveJournal(ctx context.Context, events []model.JournalEvent) error {
	if len(events) == 0 {
		return nil
	}
	return c.journalWrite(ctx, false, func(tx *sql.Tx) error {
		for _, e := range events {
			data, err := json.Marshal(e)
			if err != nil {
				return err
			}
			var msg model.MessageID
			if e.Message != nil {
				msg = e.Message.Key.MessageID
			}
			var until int64
			if !e.Until.IsZero() {
				until = e.Until.Unix()
			}
			// A session keeps its row id as its expiry moves and it closes.
			_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO journal(kind,at,until,chat,message,payload) VALUES(?,?,?,?,?,?)
 ON CONFLICT DO UPDATE SET until=excluded.until,payload=excluded.payload WHERE journal.kind=?`, e.Kind, e.At.Unix(), until, e.ChatID, msg, data, model.JournalOnline)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func kindClause[K ~uint8](kinds []K, args *[]any) string {
	if len(kinds) == 0 {
		return ""
	}
	for _, k := range kinds {
		*args = append(*args, k)
	}
	return " AND kind IN (?" + strings.Repeat(",?", len(kinds)-1) + ")"
}

func (c *Cache) Journal(ctx context.Context, q model.JournalQuery) ([]model.JournalEvent, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	sql := "SELECT id,payload FROM journal WHERE 1"
	var args []any
	if q.ChatID != 0 {
		sql += " AND chat=?"
		args = append(args, q.ChatID)
	}
	if !q.Before.At.IsZero() {
		sql += " AND (at,id)<(?,?)"
		args = append(args, q.Before.At.Unix(), q.Before.ID)
	}
	sql += kindClause(q.Kinds, &args) + " ORDER BY at DESC,id DESC LIMIT ?"
	rows, err := c.db.QueryContext(ctx, sql, append(args, model.JournalPageSize)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.JournalEvent
	for rows.Next() {
		var e model.JournalEvent
		var id int64
		var data []byte
		if err = rows.Scan(&id, &data); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(data, &e); err != nil {
			return nil, err
		}
		e.ID = id
		out = append(out, e)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if q.ChatID != 0 && q.Edits && (len(q.Kinds) == 0 || slices.Contains(q.Kinds, model.JournalEdit)) {
		edits, err := c.journalEdits(ctx, q)
		if err != nil {
			return nil, err
		}
		out = append(out, edits...)
		slices.SortFunc(out, func(a, b model.JournalEvent) int {
			if a.At.Equal(b.At) {
				return cmp.Compare(b.ID, a.ID)
			}
			return b.At.Compare(a.At)
		})
		out = out[:min(len(out), model.JournalPageSize)]
	}
	return out, nil
}

// JournalPresence recovers the last exact status of each peer. An open
// session left by an interrupted shutdown ends at its advertised expiry.
func (c *Cache) JournalPresence(ctx context.Context) ([]model.JournalEvent, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rows, err := c.db.QueryContext(ctx, `SELECT payload FROM journal WHERE kind=? AND (chat,at) IN (SELECT chat,max(at) FROM journal WHERE kind=? GROUP BY chat)`, model.JournalOnline, model.JournalOnline)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.JournalEvent
	for rows.Next() {
		var e model.JournalEvent
		var b []byte
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &e); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

const refAdmin = 3

func (c *Cache) SaveAdminLog(ctx context.Context, events []model.AdminEvent) error {
	if len(events) == 0 {
		return nil
	}
	return c.journalWrite(ctx, true, func(tx *sql.Tx) error {
		for _, e := range events {
			b, err := json.Marshal(e)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO admin_log(chat,id,at,kind,payload) VALUES(?,?,?,?,?)`, e.ChatID, e.ID, e.At.Unix(), e.Kind, b); err != nil {
				return err
			}
			if e.Before != nil && (e.Kind == model.AdminDelete || e.Kind == model.AdminEdit) {
				for _, m := range append([]model.Message{*e.Before}, e.Before.Attachments...) {
					// The reference belongs to the event, not to the original message.
					for object, kind := range objectsOf(&m) {
						if _, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO media_refs(object,chat,message,source,kind,protected) VALUES(?,?,?,?,?,?)`, object, e.ChatID, e.ID, refAdmin, kind, c.keepDeleted.Load()); err != nil {
							return err
						}
					}
				}
			}
		}
		return nil
	})
}

func (c *Cache) ProtectAdmin(ctx context.Context, on bool) error {
	return c.journalWrite(ctx, true, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE media_refs SET protected=? WHERE source=? AND protected<>?", on, refAdmin, on)
		return err
	})
}

func (c *Cache) AdminLog(ctx context.Context, q model.AdminQuery) ([]model.AdminEvent, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	args := []any{q.ChatID, q.MinID}
	sql := "SELECT payload FROM admin_log WHERE chat=? AND id>?"
	if q.MaxID != 0 {
		sql += " AND id<?"
		args = append(args, q.MaxID)
	}
	sql += kindClause(q.Kinds, &args) + " ORDER BY id DESC LIMIT ?"
	rows, err := c.db.QueryContext(ctx, sql, append(args, model.JournalPageSize)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.AdminEvent
	for rows.Next() {
		var e model.AdminEvent
		var b []byte
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &e); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (c *Cache) TrimJournal(ctx context.Context, now time.Time, days int) error {
	for _, admin := range []bool{false, true} {
		for {
			var n int64
			err := c.journalWrite(ctx, admin, func(tx *sql.Tx) error {
				query := `DELETE FROM journal WHERE id IN (SELECT id FROM journal WHERE CASE WHEN kind=? THEN until ELSE at END BETWEEN 1 AND ? LIMIT 500)`
				args := []any{model.JournalOnline, now.AddDate(0, 0, -days).Unix() - 1}
				if admin {
					query = `DELETE FROM admin_log WHERE rowid IN (SELECT rowid FROM admin_log WHERE at<? LIMIT 500)`
					args = []any{now.Add(-time.Duration(max(2, days)) * 24 * time.Hour).Unix()}
				}
				res, err := tx.ExecContext(ctx, query, args...)
				if err != nil {
					return err
				}
				n, err = res.RowsAffected()
				return err
			})
			if err != nil {
				return err
			}
			if n < 500 {
				break
			}
		}
	}
	return nil
}
