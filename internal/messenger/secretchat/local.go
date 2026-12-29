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

// Enqueue commits the existing wire packet, sequence and local history
// together, even when there is no controller attached to this inbox.
func (i *Inbox) Enqueue(ctx context.Context, id int, op Operation) error {
	if op.Kind != SendText && op.Kind != SendFiles {
		return ErrOperation
	}
	_, err := i.Handshake(nil).messages(ctx, id, op, false)
	return err
}

// A single wake covers all chats queued since the last dispatch. Startup
// already visits every established conversation, including after a crash.
func (h *Handshake) flushQueued(ctx context.Context) error {
	rows, err := h.inbox.db.QueryContext(ctx, "SELECT DISTINCT chat FROM secret_outbox WHERE pending=1 ORDER BY chat")
	if err != nil {
		return err
	}
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var problems []error
	for _, id := range ids {
		if _, err := h.Retry(ctx, id); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

func (i *Inbox) SetPinned(ctx context.Context, id int, pinned bool) error {
	return i.writeLocal(ctx, id, `INSERT INTO secret_local(chat,pinned) VALUES(?,?)
 ON CONFLICT(chat) DO UPDATE SET pinned=excluded.pinned`, pinned)
}

func (i *Inbox) SaveDraft(ctx context.Context, id int, d *model.Draft) error {
	var payload []byte
	if d != nil && (d.Text != "" || d.ReplyTo != 0) {
		var err error
		payload, err = json.Marshal(d)
		if err != nil {
			return err
		}
		defer clear(payload)
	}
	return i.writeLocal(ctx, id, `INSERT INTO secret_local(chat,draft) VALUES(?,?)
 ON CONFLICT(chat) DO UPDATE SET draft=excluded.draft`, payload)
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
		return nil, ErrExchange
	}
	return &d, nil
}

// Only the draft that was sent may disappear. A newer edit or a field
// left behind while sending a separate file is still a draft.
func (m *mutation) sentDraft(op Operation) error {
	return m.exec(`UPDATE secret_local SET draft=NULL WHERE chat=? AND draft IS NOT NULL
 AND json_extract(CAST(draft AS TEXT),'$.Text')=?
 AND COALESCE(json_extract(CAST(draft AS TEXT),'$.ReplyTo'),0)=?`, m.ID, op.Text, op.ReplyTo)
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
