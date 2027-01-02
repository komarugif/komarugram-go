// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

// Perform commits what is done in a chat, its wire packet, sequence and
// local history together, with the account online or not: the senders of
// the controller take it from there. It returns the history after it, or
// nil for a message sent.
func (i *Inbox) Perform(ctx context.Context, id int, op Operation) ([]Message, error) {
	ctx, cancel := i.bind(ctx)
	defer cancel()
	return i.Handshake(nil).messages(ctx, id, op, false)
}

// Forget removes a closed chat with what is left of it, and reports whether
// it was one.
func (i *Inbox) Forget(ctx context.Context, id int) (bool, error) {
	ctx, cancel := i.bind(ctx)
	defer cancel()
	h := i.Handshake(nil)
	x, err := h.load(ctx, id)
	if err != nil {
		return false, err
	}
	defer x.erase()
	if x.State != Closed {
		return false, nil
	}
	return true, h.Discard(ctx, id)
}

// waiting are the chats with something to send that nobody is sending. A
// single signal covers all queued since the last one, and a connection
// begins with every established conversation (resume).
func (h *Handshake) waiting(ctx context.Context) ([]int, error) {
	h.inbox.exchanges.Lock()
	defer h.inbox.exchanges.Unlock()
	rows, err := h.inbox.db.QueryContext(ctx, `SELECT DISTINCT chat FROM secret_outbox WHERE pending=1
 UNION SELECT chat FROM secret_exchanges WHERE CASE WHEN json_valid(CAST(payload AS TEXT)) THEN json_extract(CAST(payload AS TEXT),'$.Stream.ReadThrough')>0 END ORDER BY chat`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if !h.inbox.sending[id] {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

func (h *Handshake) sendWaiting(ctx context.Context, id int) error {
	h.inbox.exchanges.Lock()
	defer h.inbox.exchanges.Unlock()
	x, err := h.load(ctx, id)
	if err != nil {
		return err
	}
	defer x.erase()
	return h.flush(ctx, &x)
}

func (i *Inbox) SetPinned(ctx context.Context, id int, pinned bool) error {
	return i.writeLocal(ctx, id, `INSERT INTO secret_local(chat,pinned) VALUES(?,?)
 ON CONFLICT(chat) DO UPDATE SET pinned=excluded.pinned`, pinned)
}

func (i *Inbox) SaveDraft(ctx context.Context, id int, d *model.Draft) error {
	// Not a []byte that is nil: the driver writes one as an empty blob, not
	// as NULL.
	var value any
	if d != nil && (d.Text != "" || d.ReplyTo != 0) {
		payload, err := json.Marshal(d)
		if err != nil {
			return err
		}
		defer clear(payload)
		value = payload
	}
	return i.writeLocal(ctx, id, `INSERT INTO secret_local(chat,draft) VALUES(?,?)
 ON CONFLICT(chat) DO UPDATE SET draft=excluded.draft`, value)
}

// Check the lifecycle in the write itself. A closing editor must never
// recreate a draft after the exchange and its local state were retired.
func (i *Inbox) writeLocal(ctx context.Context, id int, query string, value any) error {
	tx, err := i.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var state State
	if err := tx.QueryRowContext(ctx, "SELECT json_extract(CAST(payload AS TEXT),'$.State') FROM secret_exchanges WHERE chat=?", id).Scan(&state); err != nil {
		return err
	}
	if state != Established {
		return ErrNotReady
	}
	if _, err := tx.ExecContext(ctx, query, id, value); err != nil {
		return err
	}
	return tx.Commit()
}

func (i *Inbox) Draft(ctx context.Context, id int) (*model.Draft, error) {
	var payload []byte
	err := i.db.QueryRowContext(ctx, "SELECT draft FROM secret_local WHERE chat=?", id).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil || len(payload) == 0 {
		return nil, err
	}
	defer clear(payload)
	var d model.Draft
	if json.Unmarshal(payload, &d) != nil {
		return nil, nil // the next one replaces it
	}
	return &d, nil
}

// Only the draft that was sent may disappear. A newer edit or a field
// left behind while sending a separate file is still a draft. An empty blob,
// left by older builds for a draft erased, is no JSON, and SQLite promises no
// order of the conditions: NULLIF keeps it from json_extract.
func (m *mutation) sentDraft(op Operation) error {
	return m.exec(`UPDATE secret_local SET draft=NULL WHERE chat=?
 AND json_extract(CAST(NULLIF(draft,x'') AS TEXT),'$.Text')=?
 AND COALESCE(json_extract(CAST(NULLIF(draft,x'') AS TEXT),'$.ReplyTo'),0)=?`, m.ID, op.Text, op.ReplyTo)
}

func (i *Inbox) SendTyping(ctx context.Context, id int, api interface {
	MessagesSetEncryptedTyping(context.Context, *tg.MessagesSetEncryptedTypingRequest) (bool, error)
}) error {
	x, err := i.Handshake(nil).load(ctx, id)
	if err != nil {
		return err
	}
	defer x.erase()
	if x.State != Established || x.Unsupported || !x.ReceivedNotify {
		return ErrNotReady
	}
	_, err = api.MessagesSetEncryptedTyping(ctx, &tg.MessagesSetEncryptedTypingRequest{Peer: tg.InputEncryptedChat{ChatID: id, AccessHash: x.AccessHash}, Typing: true})
	return err
}
