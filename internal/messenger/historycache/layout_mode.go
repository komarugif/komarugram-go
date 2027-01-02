// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// layoutModeKey is where the cache keeps which of the layouts of messages,
// with bubbles or plain, its heights, profiles and viewports are of. None is
// kept until the first change: bubbles, as every cache was before.
const layoutModeKey = "layout/plain"

// KeepLayouts tells the cache the layout messages are drawn in now. What it
// keeps of the other one goes: the heights and the profiles of rows, and
// where each chat was left. It tells whether any went, or ErrBusy while the
// cache is compacted.
func (c *Cache) KeepLayouts(ctx context.Context, plain bool) (changed bool, err error) {
	if !c.lockUnlessCompacting() {
		return false, ErrBusy
	}
	defer c.mu.Unlock()
	var b []byte
	was := false
	err = c.db.QueryRowContext(ctx, `SELECT value FROM kv WHERE key=?`, layoutModeKey).Scan(&b)
	if err == nil {
		err = json.Unmarshal(b, &was)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if was == plain {
		return false, nil
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	for _, table := range []string{`row_heights`, `row_profiles`, `row_envs`, `row_chats`} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table); err != nil {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM kv WHERE key GLOB 'viewport/*'`); err != nil {
		return false, err
	}
	b, _ = json.Marshal(plain)
	if _, err := tx.ExecContext(ctx, `INSERT INTO kv(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, layoutModeKey, b); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	clear(c.envIDs)
	return true, nil
}
