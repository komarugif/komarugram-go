// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"komarugram/internal/messenger/model"
)

// The media not used for long go on their own, and so do those over the
// maximum size (docs/DATA_AND_STORAGE.md, "Retention"). How long is a rule of
// the type of the chat (model.StoragePolicy, in the settings), or an
// exception of the chat, kept here: which chats they are is the account's.
const exceptionsSchema = `
 CREATE TABLE IF NOT EXISTS media_exceptions(chat INTEGER PRIMARY KEY,keep INTEGER NOT NULL);`

// heldObjects selects the objects nothing but the user removes: the protected,
// and those of chats kept for ever.
const heldObjects = `SELECT object FROM media_refs WHERE protected=1 UNION ALL SELECT r.object FROM media_exceptions e JOIN media_refs r ON r.chat=e.chat WHERE e.keep=0`

// SetMediaLimit sets the maximum the account's media take, those in the
// database and the files together, as model.StoragePolicy.Limit has it.
// Writes keep to it from now on; Sweep brings the media there are under it.
func (c *Cache) SetMediaLimit(limit int64) {
	if limit == 0 {
		limit = model.DefaultMediaLimit
	}
	c.mediaLimit.Store(limit)
}

// loadExemptLocked reads which chats' media are kept for ever, and their
// objects. It runs with mu held.
func (c *Cache) loadExemptLocked() error {
	chats, objects := map[int64]bool{}, map[string]bool{}
	rows, err := c.db.Query(`SELECT e.chat,coalesce(r.object,'') FROM media_exceptions e LEFT JOIN media_refs r ON r.chat=e.chat WHERE e.keep=0`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var chat int64
		var object string
		if err := rows.Scan(&chat, &object); err != nil {
			return err
		}
		chats[chat] = true
		if object != "" {
			objects[object] = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	c.refs.exempt.Lock()
	defer c.refs.exempt.Unlock()
	c.refs.exempt.chats, c.refs.exempt.objects = chats, objects
	return nil
}

// SetException keeps the media of chat for keep, over the rule of its type;
// keep nil goes back to the rule.
func (c *Cache) SetException(ctx context.Context, chat int64, keep *model.KeepMedia) error {
	return c.roomy(func() error {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.closed {
			return errClosed
		}
		// A cache not opened since before the exceptions has no table.
		if _, err := c.db.ExecContext(ctx, exceptionsSchema); err != nil {
			return err
		}
		var err error
		if keep == nil {
			_, err = c.db.ExecContext(ctx, `DELETE FROM media_exceptions WHERE chat=?`, chat)
		} else {
			_, err = c.db.ExecContext(ctx, `INSERT INTO media_exceptions(chat,keep) VALUES(?,?) ON CONFLICT DO UPDATE SET keep=excluded.keep`, chat, int(*keep))
		}
		if err != nil {
			return err
		}
		return c.loadExemptLocked()
	})
}

// exceptionsOf reads the exceptions kept in db, none in one of before them.
func exceptionsOf(ctx context.Context, db *sql.DB) (map[int64]model.KeepMedia, error) {
	var there bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='media_exceptions')`).Scan(&there); err != nil || !there {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT chat,keep FROM media_exceptions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]model.KeepMedia{}
	for rows.Next() {
		var chat int64
		var keep model.KeepMedia
		if err := rows.Scan(&chat, &keep); err != nil {
			return nil, err
		}
		out[chat] = keep
	}
	return out, rows.Err()
}

// knownChats is what the cache knows of the account's chats without their
// messages: the titles, and which are channels.
type knownChats struct {
	titles map[int64]string
	kinds  map[int64]model.StorageRule
}

func readChats(ctx context.Context, db *sql.DB) (knownChats, error) {
	k := knownChats{titles: map[int64]string{}, kinds: map[int64]model.StorageRule{}}
	read := func(key string, v any) error {
		var b []byte
		err := db.QueryRowContext(ctx, `SELECT value FROM kv WHERE key=?`, key).Scan(&b)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err == nil {
			// One that cannot be read tells nothing.
			_ = json.Unmarshal(b, v)
		}
		return err
	}
	var peers map[int64]struct {
		Name, Kind string
		Rights     struct{ Broadcast bool }
	}
	for _, key := range []string{PeersKey, NewPeersKey} {
		if err := read(key, &peers); err != nil {
			return k, err
		}
	}
	for id, p := range peers {
		k.titles[id] = p.Name
		switch {
		case p.Kind == "channel" && p.Rights.Broadcast:
			k.kinds[id] = model.RuleChannels
		case p.Kind == "chat" || p.Kind == "channel":
			k.kinds[id] = model.RuleGroups
		}
	}
	var dialogs []struct {
		ID    int64
		Kind  model.ChatKind
		Title string
	}
	if err := read("dialogs", &dialogs); err != nil {
		return k, err
	}
	for _, d := range dialogs {
		if d.Title != "" {
			k.titles[d.ID] = d.Title
		}
		switch d.Kind {
		case model.KindGroup:
			k.kinds[d.ID] = model.RuleGroups
		case model.KindChannel:
			k.kinds[d.ID] = model.RuleChannels
		}
	}
	return k, nil
}

// rule is the type of chat, and whether it is known: a group and a channel
// have ids alike.
func (k knownChats) rule(chat int64) (model.StorageRule, bool) {
	if chat > 0 {
		return model.RulePrivate, true
	}
	r, ok := k.kinds[chat]
	if !ok {
		r = model.RuleGroups
	}
	return r, ok
}

// keeper tells how long an object is kept.
type keeper struct {
	policy     model.StoragePolicy
	exceptions map[int64]model.KeepMedia
	chats      knownChats
}

// expires reports whether any age removes anything.
func (k *keeper) expires() bool {
	for _, keep := range k.policy.Keep {
		if keep != model.KeepForever {
			return true
		}
	}
	for _, keep := range k.exceptions {
		if keep != model.KeepForever {
			return true
		}
	}
	return false
}

// longer is the longer of two ages.
func longer(a, b model.KeepMedia) model.KeepMedia {
	if a == model.KeepForever || b == model.KeepForever {
		return model.KeepForever
	}
	return max(a, b)
}

func (k *keeper) chat(chat int64) model.KeepMedia {
	if keep, ok := k.exceptions[chat]; ok {
		return keep
	}
	rule, known := k.chats.rule(chat)
	if !known {
		return longer(k.policy.Keep[model.RuleGroups], k.policy.Keep[model.RuleChannels])
	}
	return k.policy.Keep[rule]
}

// keep is for how long o is kept: as the chat that keeps it longest says, of
// those that have it. A medium no chat has, a profile photo or a pack's
// sticker, has no age.
func (k *keeper) keep(o *storedObject) model.KeepMedia {
	if o.kind == model.MediaStory {
		// A story follows its own rule in whatever chat it is met, but
		// where the user said of the chat that its media stay.
		for _, chat := range o.chats {
			if keep, ok := k.exceptions[chat]; ok && keep == model.KeepForever {
				return keep
			}
		}
		return k.policy.Keep[model.RuleStories]
	}
	if len(o.chats) == 0 {
		return model.KeepForever
	}
	keep := k.chat(o.chats[0])
	for _, chat := range o.chats[1:] {
		keep = longer(keep, k.chat(chat))
	}
	return keep
}

// Sweep removes the media policy says are not to be kept at now: those not
// used for longer than their chats keep them, then those used longest ago
// past the maximum. Protected media stay, those in use, and all of them while
// it is not known which are protected (ErrBusy). It returns what went for its
// age.
func (c *Cache) Sweep(ctx context.Context, policy model.StoragePolicy, now time.Time) (model.StorageAmount, error) {
	var gone model.StorageAmount
	c.SetMediaLimit(policy.Limit)
	if !c.refs.ready.Load() {
		return gone, ErrBusy
	}
	f, err := c.files()
	if err != nil {
		return gone, err
	}
	c.mu.Lock()
	db, closed := c.db, c.closed
	if !closed {
		if _, err = c.db.ExecContext(ctx, exceptionsSchema); err == nil {
			if err = c.loadProtectedLocked(); err == nil {
				err = c.loadExemptLocked()
			}
		}
	}
	c.mu.Unlock()
	if closed {
		return gone, errClosed
	}
	if err != nil {
		return gone, err
	}
	k := keeper{policy: policy}
	if k.exceptions, err = exceptionsOf(ctx, db); err != nil {
		return gone, err
	}
	if k.expires() {
		if k.chats, err = readChats(ctx, db); err != nil {
			return gone, err
		}
		if gone, err = c.sweepAges(ctx, db, f, &k, now); err != nil {
			return gone, err
		}
	}
	// What is over the maximum, which may be lower than it was.
	c.mu.Lock()
	c.mediaSlack = 0
	if err = c.countSmallLocked(ctx); err == nil {
		err = c.evictSmallLocked(ctx)
	}
	c.mu.Unlock()
	return gone, errors.Join(err, f.trim())
}

// expired is an object to go, unless it is used again first.
type expired struct {
	id    string
	used  int64
	size  int64
	files []*mediaEntry
}

func (c *Cache) sweepAges(ctx context.Context, db *sql.DB, f *mediaFiles, k *keeper, now time.Time) (gone model.StorageAmount, err error) {
	items := map[string]*storedObject{}
	if err := scanObjects(ctx, db, f, items); err != nil {
		return gone, err
	}
	var old []expired
	for id, o := range items {
		// One without a time of use is as good as new.
		if o.protected || o.busy || o.used <= 0 || strings.HasPrefix(id, "outbox/") {
			continue
		}
		keep := k.keep(o)
		if keep == model.KeepForever || now.Sub(time.Unix(0, o.used)) <= time.Duration(keep)*24*time.Hour {
			continue
		}
		old = append(old, expired{id: id, used: o.used, size: o.size, files: o.files})
	}
	defer func() {
		if gone.Count > 0 {
			err = errors.Join(err, f.flush(false))
			c.compact()
		}
	}()
	for batch := range slices.Chunk(old, 128) {
		if err := ctx.Err(); err != nil {
			return gone, err
		}
		batch = f.expire(batch)
		if err := c.expireSmall(ctx, batch); err != nil {
			return gone, err
		}
		for _, o := range batch {
			gone.Bytes += o.size
			gone.Count++
		}
	}
	return gone, nil
}

// expire removes the files of old, and returns the objects not used since
// they were found: the others stay.
func (f *mediaFiles) expire(old []expired) []expired {
	f.operations.RLock()
	defer f.operations.RUnlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil
	}
	return slices.DeleteFunc(old, func(o expired) bool {
		if f.c.refs.stays(o.id) {
			return true
		}
		for _, found := range o.files {
			if e := f.entries[found.id]; e != nil && (e.refs > 0 || e.used > o.used) {
				return true
			}
		}
		for _, found := range o.files {
			if e := f.entries[found.id]; e != nil {
				f.removeLocked(e)
			}
		}
		return false
	})
}

// expireSmall removes what the table has of old, not used since.
func (c *Cache) expireSmall(ctx context.Context, old []expired) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errClosed
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, o := range old {
		if _, err := tx.ExecContext(ctx, `DELETE FROM media WHERE object=? AND used<=?`, o.id, o.used); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	c.mediaBytes, c.mediaSlack = -1, 0
	return nil
}

// trim removes the files over the maximum now, and saves the index.
func (f *mediaFiles) trim() error {
	f.operations.RLock()
	defer f.operations.RUnlock()
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return nil
	}
	f.slack = 0
	names := f.evictLocked()
	f.mu.Unlock()
	if len(names) == 0 {
		return nil
	}
	return f.flush(false)
}
