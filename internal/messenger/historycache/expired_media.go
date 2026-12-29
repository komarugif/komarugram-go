// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"

	"komarugram/internal/messenger/model"
)

// ForgetExpiredMedia removes all sizes of an expired object only after its
// last reference is gone. A kept deletion, edit or another message can own
// the same bytes. An open video reader gets a chance to release them first.
func (c *Cache) ForgetExpiredMedia(ctx context.Context, object string) error {
	if object == "" || c.ProtectedMedia(object) {
		return nil
	}
	c.mediaGate.Lock()
	defer c.mediaGate.Unlock()
	f, err := c.files()
	if err != nil {
		return err
	}
	f.operations.Lock()
	defer f.operations.Unlock()
	removed := false
	err = func() error {
		c.mu.Lock()
		defer c.mu.Unlock()
		if !c.refs.ready.Load() {
			return ErrBusy
		}
		var used bool
		if err := c.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM media_refs WHERE object=?)", object).Scan(&used); err != nil || used {
			return err
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, e := range f.entries {
			if e.refs != 0 && model.MediaObject(e.id) == object {
				return ErrBusy
			}
		}
		if _, err := c.db.ExecContext(ctx, "DELETE FROM media WHERE object=?", object); err != nil {
			return err
		}
		for _, e := range f.entries {
			if model.MediaObject(e.id) == object {
				f.removeLocked(e)
				removed = true
			}
		}
		c.mediaBytes, c.mediaSlack = -1, 0
		c.epoch.Add(1)
		return nil
	}()
	if err == nil && removed {
		err = f.flush(false)
	}
	return err
}
