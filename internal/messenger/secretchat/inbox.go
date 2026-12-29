// SPDX-License-Identifier: Unlicense OR MIT

// Package secretchat keeps Telegram's temporary encrypted queue across restarts.
// Receipt is independent of decryption and of the disposable history cache.
package secretchat

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/tg"
)

// Inbox belongs to one authorization. The account owns the database and
// must keep it open until the updates manager stops.
type Inbox struct {
	db        *sql.DB
	user      int64
	exchanges sync.Mutex
	wake      chan struct{}
	queued    chan struct{}
	uploads   sync.Map
}

func newInbox(ctx context.Context, db *sql.DB, user int64) (*Inbox, error) {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS secret_exchanges (
		chat INTEGER PRIMARY KEY, payload BLOB NOT NULL);
		CREATE TABLE IF NOT EXISTS secret_consumed (event INTEGER PRIMARY KEY);
		CREATE TABLE IF NOT EXISTS secret_outbox (
			chat INTEGER NOT NULL, seq INTEGER NOT NULL, random INTEGER NOT NULL,
			service INTEGER NOT NULL, data BLOB NOT NULL, replacement BLOB, pending INTEGER NOT NULL,
			PRIMARY KEY(chat,seq), UNIQUE(chat,random));
		CREATE INDEX IF NOT EXISTS secret_sending ON secret_outbox(chat,seq) WHERE pending=1;
		CREATE TABLE IF NOT EXISTS secret_messages (
			chat INTEGER NOT NULL, random INTEGER NOT NULL, outgoing INTEGER NOT NULL,
			position INTEGER NOT NULL, seq INTEGER NOT NULL, date INTEGER NOT NULL,
			ttl INTEGER NOT NULL, payload BLOB NOT NULL, media INTEGER NOT NULL,
			seen INTEGER NOT NULL DEFAULT 0, opened INTEGER NOT NULL DEFAULT 0, expires INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY(chat,random));
		CREATE INDEX IF NOT EXISTS secret_history ON secret_messages(chat,position,seq);
		CREATE INDEX IF NOT EXISTS secret_slots ON secret_messages(chat,outgoing,seq);
		CREATE TABLE IF NOT EXISTS secret_replies (
			chat INTEGER NOT NULL, random INTEGER NOT NULL, target INTEGER NOT NULL,
			PRIMARY KEY(chat,random));
		CREATE TRIGGER IF NOT EXISTS secret_forget_reply AFTER DELETE ON secret_messages
		BEGIN DELETE FROM secret_replies WHERE chat=OLD.chat AND random=OLD.random; END;
		CREATE TABLE IF NOT EXISTS secret_media (
			chat INTEGER NOT NULL, random INTEGER NOT NULL, metadata BLOB NOT NULL,
			location BLOB, body BLOB, PRIMARY KEY(chat,random));
		CREATE TRIGGER IF NOT EXISTS secret_forget_media AFTER DELETE ON secret_messages
		BEGIN DELETE FROM secret_media WHERE chat=OLD.chat AND random=OLD.random; END;
		CREATE TABLE IF NOT EXISTS secret_parts (
			chat INTEGER NOT NULL, random INTEGER NOT NULL, part INTEGER NOT NULL,
			iv BLOB NOT NULL, body BLOB NOT NULL, PRIMARY KEY(chat,random,part));
		CREATE TABLE IF NOT EXISTS secret_uploads (
			chat INTEGER NOT NULL, random INTEGER NOT NULL, file INTEGER NOT NULL,
			next INTEGER NOT NULL, updated INTEGER NOT NULL, PRIMARY KEY(chat,random));
		CREATE TRIGGER IF NOT EXISTS secret_forget_parts AFTER DELETE ON secret_media
		BEGIN
			DELETE FROM secret_parts WHERE chat=OLD.chat AND random=OLD.random;
			DELETE FROM secret_uploads WHERE chat=OLD.chat AND random=OLD.random;
		END;
		CREATE TABLE IF NOT EXISTS secret_format (
			chat INTEGER NOT NULL, random INTEGER NOT NULL, entities BLOB NOT NULL,
			PRIMARY KEY(chat,random));
		CREATE TRIGGER IF NOT EXISTS secret_forget_format AFTER DELETE ON secret_messages
		BEGIN DELETE FROM secret_format WHERE chat=OLD.chat AND random=OLD.random; END;
		CREATE TABLE IF NOT EXISTS secret_local (
			chat INTEGER PRIMARY KEY, pinned INTEGER NOT NULL DEFAULT 0, draft BLOB);
		CREATE TABLE IF NOT EXISTS secret_timers (
			chat INTEGER NOT NULL, random INTEGER NOT NULL, seconds INTEGER NOT NULL, PRIMARY KEY(chat,random));
		CREATE TABLE IF NOT EXISTS secret_silent (
			chat INTEGER NOT NULL, random INTEGER NOT NULL, PRIMARY KEY(chat,random));
		CREATE TRIGGER IF NOT EXISTS secret_forget_options AFTER DELETE ON secret_messages
		BEGIN
			DELETE FROM secret_timers WHERE chat=OLD.chat AND random=OLD.random;
			DELETE FROM secret_silent WHERE chat=OLD.chat AND random=OLD.random;
		END;
		CREATE INDEX IF NOT EXISTS secret_last_date ON secret_messages(chat,date DESC,expires);
		CREATE INDEX IF NOT EXISTS secret_unread ON secret_messages(chat) WHERE outgoing=0 AND seen=0;
		CREATE INDEX IF NOT EXISTS secret_expiry ON secret_messages(expires) WHERE expires>0;`); err != nil {
		return nil, err
	}
	return &Inbox{db: db, user: user, wake: make(chan struct{}, 1), queued: make(chan struct{}, 1)}, nil
}

// Resume checks the original state before adding any newer tables.
// In particular an empty or truncated file must not reset the queue.
func Resume(ctx context.Context, db *sql.DB, user int64, authorization string) (*Inbox, error) {
	var ok bool
	if err := db.QueryRowContext(ctx, `SELECT user_id=? AND authorization=? AND qts>=0
		FROM secret_state WHERE singleton=1`, user, authorization).Scan(&ok); err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("secret inbox: invalid state or authorization")
	}
	rows, err := db.QueryContext(ctx, `SELECT id,chat,identity,digest,payload,quarantine FROM secret_inbox LIMIT 0`)
	if err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return newInbox(ctx, db, user)
}

// Close releases the account's database after its manager has stopped.
func (i *Inbox) Close() error { return i.db.Close() }

// LocalHistory reads a snapshot without starting an exchange, sending a
// receipt or advancing the outbox. The history query excludes expired rows
// even while the online worker that removes them is stopped.
func (i *Inbox) LocalHistory(ctx context.Context, id int) ([]Message, error) {
	h := i.Handshake(nil)
	x, err := h.load(ctx, id)
	if err != nil {
		return nil, err
	}
	defer x.erase()
	if x.State != Established || !x.ReceivedNotify || x.PeerLayer < minimumLayer {
		return nil, ErrNotReady
	}
	if x.Unsupported {
		return nil, ErrUnsupported
	}
	return h.history(ctx, &x)
}

// CanRetire is called only with delivery stopped. Keep unprocessed events
// unless the corresponding exchange has already been closed.
func (i *Inbox) CanRetire(ctx context.Context) (bool, error) {
	chats, err := i.Handshake(nil).Chats(ctx)
	if err != nil {
		return false, err
	}
	closed := make(map[int]bool)
	for _, c := range chats {
		if c.State != Closed {
			return false, nil
		}
		closed[c.ID] = true
	}
	pending, err := i.PendingChats(ctx)
	if err != nil {
		return false, err
	}
	for _, id := range pending {
		if !closed[id] {
			return false, nil
		}
	}
	return true, nil
}

// Open initializes a dedicated database supplied by the account. There is
// deliberately no path resolution or plaintext fallback here.
func Open(ctx context.Context, db *sql.DB, user int64, authorization string) (*Inbox, error) {
	if user == 0 || authorization == "" || db == nil {
		return nil, errors.New("secret inbox: missing account or database")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS secret_state (
			singleton INTEGER PRIMARY KEY CHECK(singleton=1), user_id INTEGER NOT NULL,
			authorization TEXT NOT NULL, pts INTEGER NOT NULL DEFAULT 0, date INTEGER NOT NULL DEFAULT 0,
			seq INTEGER NOT NULL DEFAULT 0, qts INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE IF NOT EXISTS secret_inbox (
			id INTEGER PRIMARY KEY, chat INTEGER NOT NULL, identity TEXT NOT NULL,
			digest BLOB NOT NULL, payload BLOB NOT NULL, quarantine INTEGER NOT NULL DEFAULT 0,
			UNIQUE(chat,identity,digest))`,
		`CREATE INDEX IF NOT EXISTS secret_pending ON secret_inbox(chat,id) WHERE quarantine=0`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO secret_state(singleton,user_id,authorization)
		VALUES(1,?,?) ON CONFLICT(singleton) DO NOTHING`, user, authorization); err != nil {
		return nil, err
	}
	var matches bool
	if err := tx.QueryRowContext(ctx, `SELECT user_id=? AND authorization=? FROM secret_state WHERE singleton=1`, user, authorization).Scan(&matches); err != nil {
		return nil, err
	}
	if !matches {
		return nil, errors.New("secret inbox: different authorization")
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return newInbox(ctx, db, user)
}

func (i *Inbox) state(ctx context.Context) (s updates.State, err error) {
	err = i.db.QueryRowContext(ctx, `SELECT pts,date,seq,qts FROM secret_state WHERE singleton=1`).Scan(&s.Pts, &s.Date, &s.Seq, &s.Qts)
	return
}

// The common state is a fallback for a cleared history cache. Only qts
// overrides a surviving cloud checkpoint, which may lag behind the inbox.
func (i *Inbox) checkpoint(ctx context.Context, s updates.State) error {
	if s.Qts < 0 {
		return errors.New("secret inbox: invalid qts")
	}
	res, err := i.db.ExecContext(ctx, `UPDATE secret_state SET pts=?,date=?,seq=?,qts=? WHERE singleton=1 AND qts<=?`, s.Pts, s.Date, s.Seq, s.Qts, s.Qts)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("secret inbox: missing or stale checkpoint")
	}
	return nil
}

// PendingChats lets a restarted account discover even a new request that
// hasn't yet been turned into a local dialog.
func (i *Inbox) PendingChats(ctx context.Context) ([]int, error) {
	rows, err := i.db.QueryContext(ctx, `SELECT DISTINCT chat FROM secret_inbox WHERE quarantine=0
		AND id NOT IN (SELECT event FROM secret_consumed) ORDER BY chat`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var chats []int
	for rows.Next() {
		var chat int
		if err := rows.Scan(&chat); err != nil {
			return nil, err
		}
		chats = append(chats, chat)
	}
	return chats, rows.Err()
}

// Pending returns one chat's unprocessed events in receipt order. The
// protocol layer must still authenticate and order the inner messages.
func (i *Inbox) Pending(ctx context.Context, chat int, after int64, limit int) ([]Event, error) {
	if limit <= 0 {
		return nil, errors.New("secret inbox: invalid page size")
	}
	rows, err := i.db.QueryContext(ctx, `SELECT id,payload FROM secret_inbox
		WHERE chat=? AND id>? AND quarantine=0 AND id NOT IN (SELECT event FROM secret_consumed)
		ORDER BY id LIMIT ?`, chat, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		var e Event
		var payload, wire []byte
		if err := rows.Scan(&e.ID, &payload); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(payload, &wire); err != nil {
			return nil, err
		}
		buf := bin.Buffer{Buf: wire}
		e.Update, err = tg.DecodeUpdate(&buf)
		if err != nil || len(buf.Buf) != 0 {
			return nil, errors.New("secret inbox: unreadable event")
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

type Event struct {
	ID     int64
	Update tg.UpdateClass
}

// keep is called before the cloud handler. One transaction covers all
// durable secret updates in this dispatch. Typing is transient.
func (i *Inbox) keep(ctx context.Context, all []tg.UpdateClass) error {
	var tx *sql.Tx
	for _, u := range all {
		var chat int
		var identity string
		invalid := false
		switch v := u.(type) {
		case *tg.UpdateNewEncryptedMessage:
			// A difference reconstructs this update with qts=-1. Neither that
			// sentinel nor a live position belongs to the identity of the event.
			u = &tg.UpdateNewEncryptedMessage{Message: v.Message}
			if v.Message != nil {
				chat = v.Message.GetChatID()
				identity = fmt.Sprintf("message/%d", v.Message.GetRandomID())
				invalid = len(v.Message.GetBytes()) == 0
			}
		case *tg.UpdateEncryption:
			if v.Chat != nil {
				chat = v.Chat.GetID()
			}
		case *tg.UpdateEncryptedMessagesRead:
			chat = v.ChatID
		default:
			continue
		}
		if tx == nil {
			var err error
			tx, err = i.db.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			defer tx.Rollback()
		}
		var wire bin.Buffer
		if err := u.Encode(&wire); err != nil || chat == 0 {
			invalid = true
		}
		digest := sha256.Sum256(wire.Buf)
		if identity == "" {
			identity = fmt.Sprintf("event/%x", digest)
		}
		payload, err := json.Marshal(wire.Buf)
		if err != nil {
			return err
		}
		// Keep conflicting ciphertext out of the delivery stream without
		// replacing the original or dropping the evidence. Exact replays do nothing.
		_, err = tx.ExecContext(ctx, `INSERT INTO secret_inbox(chat,identity,digest,payload,quarantine)
			VALUES(?,?,?,?,? OR EXISTS(SELECT 1 FROM secret_inbox WHERE chat=? AND identity=? AND quarantine=0))
			ON CONFLICT(chat,identity,digest) DO NOTHING`, chat, identity, digest[:], payload, invalid, chat, identity)
		if err != nil {
			return err
		}
	}
	if tx == nil {
		return nil
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	select {
	case i.wake <- struct{}{}:
	default:
	}
	return nil
}
