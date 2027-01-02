// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/gotd/td/tg/e2e"

	"komarugram/internal/messenger/model"
)

const maxTTL = 365 * 24 * 60 * 60
const maxDeleteIDs = 1024
const maxOpenTTL = 60

// Android's MessagesStorage.getMessageMediaType uses the effective TTL,
// including any extension for playback. Keep the same rule for older rows
// whose attachment kind is already in the protected metadata.
var openTimerKinds = [...]model.MessageKind{
	model.MessagePhoto, model.MessageVideo, model.MessageGIF, model.MessageVoice, model.MessageRound,
}

// TimedMedia reports whether the countdown starts on opening the attachment.
func (v Message) TimedMedia() bool {
	return v.TTL > 0 && v.TTL <= maxOpenTTL && v.Attachment != nil && v.Attachment.Media != nil &&
		slices.Contains(openTimerKinds[:], v.Attachment.Kind)
}

var openTimerSQL = func() string {
	var kinds []string
	for _, k := range openTimerKinds {
		kinds = append(kinds, fmt.Sprint(int(k)))
	}
	return fmt.Sprintf(`(ttl BETWEEN 1 AND %d AND media=1 AND EXISTS (
 SELECT 1 FROM secret_media a WHERE a.chat=secret_messages.chat AND a.random=secret_messages.random
 AND CASE WHEN json_valid(CAST(a.metadata AS TEXT)) THEN json_extract(CAST(a.metadata AS TEXT), '$.Kind') END IN (%s)))`, maxOpenTTL, strings.Join(kinds, ","))
}()

// Message is private to this authorization. Date is zero while a send is
// pending. Delivery, reading history and opening content are separate.
type Message struct {
	// The public ID lets the account recover missing set metadata in old
	// snapshots. Access hashes and private file keys stay in the inbox.
	StickerID int64
	Timer     *int // service event, including zero when disabled
	Entities  []model.Entity
	// One-based stream slot, negative for incoming. Wire IDs stay int64
	// even on a system where local message IDs are 32 bits.
	LocalID                                             int
	ReplyTo                                             int
	Attachment                                          *Attachment
	RandomID                                            int64
	Date, TTL                                           int
	Text                                                string
	Outgoing, Delivered, Read, Opened, UnsupportedMedia bool
	Expires                                             int64
}

type OperationKind uint8

const (
	History OperationKind = iota
	SendText
	MarkRead
	OpenContent
	SetTTL
	Delete
	ClearHistory
	RenewKey
	SendFiles
)

type Operation struct {
	WebPage      *model.WebPreview
	Silent       bool
	Entities     []model.Entity
	Files        []Upload
	Kind         OperationKind
	ReplyTo      int // signed LocalID in this conversation
	Text         string
	RandomID     int64
	RandomIDs    []int64 // Delete, in one local transaction
	MaxDate, TTL int
}

var ErrOperation = errors.New("secret chat: invalid operation")

// refused is an ErrOperation that tells why, for the user to read.
func refused(why string) error { return refusal(why) }

type refusal string

func (r refusal) Error() string { return string(r) }
func (refusal) Unwrap() error   { return ErrOperation }

// Messages is the only private history path. A read of the local snapshot
// works without a connection and does not issue receipts. A committed send
// returns its original ID even on an ambiguous RPC result. Retry by chat.
func (h *Handshake) Messages(ctx context.Context, id int, op Operation) ([]Message, error) {
	return h.messages(ctx, id, op, true)
}

func (h *Handshake) messages(ctx context.Context, id int, op Operation, flush bool) ([]Message, error) {
	if op.Kind == SendFiles {
		// Reading, converting and encrypting files takes as long as it does,
		// with neither the conversations nor the database held for it.
		if err := h.check(ctx, id, op); err != nil {
			return nil, err
		}
		files, drop, err := h.inbox.stage(ctx, id, op.Files)
		defer drop()
		if err != nil {
			return nil, err
		}
		op.Files = files
	}
	h.inbox.exchanges.Lock()
	defer h.inbox.exchanges.Unlock()
	var x exchange
	defer func() { x.erase() }()
	if err := persist(ctx, func() (err error) {
		// An attempt that failed has changed what it loaded.
		x.erase()
		if x, err = h.load(ctx, id); err != nil {
			return err
		}
		if err := x.allows(op); err != nil {
			return err
		}
		// The history leaves out what is overdue by itself, and watchExpiry
		// removes it later.
		_ = h.expire(ctx, &x)
		if op.Kind == History {
			return nil
		}
		return h.edit(ctx, &x, 0, func(m *mutation) error {
			if err := m.perform(op); err != nil {
				return err
			}
			if op.Kind == SendText || op.Kind == SendFiles {
				if err := m.optional(func() error { return m.sentDraft(op) }); err != nil {
					return err
				}
			}
			return m.optional(m.maybeRenew)
		})
	}); err != nil {
		return nil, err
	}
	if op.Kind == History {
		return h.history(ctx, &x)
	}
	if !flush {
		signal(h.inbox.queued)
		if op.Kind == SendText || op.Kind == SendFiles {
			// Commit is the handoff. A failed read or a disconnected UI must
			// never cause a second send with a new random ID.
			return nil, nil
		}
		return h.history(ctx, &x)
	}
	sendErr := h.flush(ctx, &x)
	_ = h.expire(ctx, &x)
	messages, err := h.history(ctx, &x)
	return messages, errors.Join(sendErr, err)
}

// allows tells whether the state of the chat lets op be done. What was
// said in a chat closed by the other side can be read and removed: nothing
// of it is sent.
func (x *exchange) allows(op Operation) error {
	if x.Kept {
		switch op.Kind {
		case History, MarkRead, OpenContent, Delete, ClearHistory:
			return nil
		}
		return ErrNotReady
	}
	if op.Kind == History && x.readable(x.ReceivedNotify) {
		return nil
	}
	if x.State != Established {
		return ErrNotReady
	}
	if x.Unsupported {
		return ErrUnsupported
	}
	if x.PeerLayer < minimumLayer || !x.ReceivedNotify {
		return ErrNotReady
	}
	return nil
}

func (h *Handshake) check(ctx context.Context, id int, op Operation) error {
	h.inbox.exchanges.Lock()
	defer h.inbox.exchanges.Unlock()
	x, err := h.load(ctx, id)
	if err != nil {
		return err
	}
	defer x.erase()
	if len(op.Files) == 0 || len(op.Files) > 100 {
		return refused("a message takes 1 to 100 files")
	}
	return x.allows(op)
}

func (m *mutation) perform(op Operation) error {
	switch op.Kind {
	case SendFiles:
		if len(op.Files) == 0 || len(op.Files) > 100 {
			return refused("a message takes 1 to 100 files")
		}
		for i := range op.Files {
			one := op
			one.Kind, one.Files = SendText, op.Files[i:i+1]
			if i > 0 {
				one.Text = ""
				one.Entities = nil
			}
			if err := m.perform(one); err != nil {
				return err
			}
		}
		return nil
	case SendText:
		if !validText(op.Text) || op.Text == "" && len(op.Files) == 0 || len(op.Files) > 1 {
			return refused("the text is empty, too long or not valid UTF-8")
		}
		if op.Silent && m.PeerLayer < 73 {
			return ErrUnsupported
		}
		msg := &e2e.DecryptedMessage{Silent: op.Silent, RandomID: randomID(), Message: op.Text, TTL: m.TTL}
		if len(op.Files) == 1 && op.Files[0].random != 0 {
			msg.RandomID = op.Files[0].random
		}
		if err := m.formatMessage(msg, op.Entities); err != nil {
			return err
		}
		if len(op.Files) == 1 {
			file := op.Files[0]
			if file.TTL < 0 || file.TTL > maxTTL {
				return refused("invalid attachment timer")
			}
			if file.TTL > 0 {
				msg.TTL = file.TTL
			}
			msg.TTL = mediaTTL(msg.TTL, file.Media)
		}
		if op.ReplyTo != 0 {
			seq := op.ReplyTo
			if seq < 0 {
				seq = -seq
			}
			var target int64
			if seq <= 0 || m.tx.QueryRowContext(m.ctx, `SELECT random FROM secret_messages
 WHERE chat=? AND outgoing=? AND seq=? AND date>0 AND (expires=0 OR expires>?)`,
				m.ID, op.ReplyTo > 0, seq-1, m.now).Scan(&target) != nil {
				return refused("the message replied to is not sent yet, or is gone")
			}
			msg.SetReplyToRandomID(target)
		}
		if err := m.insert(msg.RandomID, 0, msg.TTL, msg.Message, true, len(op.Files) > 0, msg.ReplyToRandomID); err != nil {
			return err
		}
		if w := op.WebPage; w != nil {
			if len(op.Files) > 0 || w.URL == "" || len(w.URL) > 2048 || w.Photo != nil || w.Video != nil {
				return refused("invalid link preview")
			}
			msg.SetMedia(&e2e.DecryptedMessageMediaWebPage{URL: w.URL})
			if err := m.storeAttachment(msg.RandomID, Attachment{WebPage: w}, fileRef{}, nil); err != nil {
				return err
			}
		}
		if op.Silent {
			if err := m.exec("INSERT INTO secret_silent(chat,random) VALUES(?,?)", m.ID, msg.RandomID); err != nil {
				return err
			}
		}
		if len(op.Files) > 0 {
			return m.attach(msg, op.Files[0])
		}
		return m.queue(msg)
	case SetTTL:
		if op.TTL < 0 || op.TTL > maxTTL {
			return ErrOperation
		}
		if m.TTL == op.TTL {
			return nil
		}
		m.TTL = op.TTL
		id := randomID()
		if err := m.timerEvent(id, 0, true); err != nil {
			return err
		}
		return m.queue(&e2e.DecryptedMessageService{RandomID: id, Action: &e2e.DecryptedMessageActionSetMessageTTL{TTLSeconds: m.TTL}})
	case MarkRead:
		var date int
		if err := m.tx.QueryRowContext(m.ctx, "SELECT COALESCE(MAX(date),0) FROM secret_messages WHERE chat=? AND outgoing=0 AND seen=0 AND date<=?", m.ID, op.MaxDate).Scan(&date); err != nil {
			return err
		}
		if date == 0 {
			return nil
		}
		m.Stream.ReadThrough = max(m.Stream.ReadThrough, date)
		return m.markRead(false, date, m.now)
	case OpenContent:
		// Never send an open receipt for an unsupported attachment.
		var allowed bool
		if err := m.tx.QueryRowContext(m.ctx, `SELECT EXISTS(SELECT 1 FROM secret_messages
 WHERE chat=? AND random=? AND outgoing=0 AND opened=0 AND (media=0 OR `+openTimerSQL+`))`, m.ID, op.RandomID).Scan(&allowed); err != nil {
			return err
		}
		if !allowed {
			return ErrOperation
		}
		if err := m.opened(false, op.RandomID, m.now); err != nil {
			return err
		}
		return m.service(&e2e.DecryptedMessageActionReadMessages{RandomIDs: []int64{op.RandomID}})
	case Delete:
		if len(op.RandomIDs) == 0 || slices.Contains(op.RandomIDs, 0) {
			return ErrOperation
		}
		for ids := range slices.Chunk(op.RandomIDs, maxDeleteIDs) {
			for _, id := range ids {
				if err := m.remove(id); err != nil {
					return err
				}
			}
			if err := m.service(&e2e.DecryptedMessageActionDeleteMessages{RandomIDs: ids}); err != nil {
				return err
			}
		}
		return nil
	case ClearHistory:
		if err := m.clearHistory(); err != nil {
			return err
		}
		return m.service(&e2e.DecryptedMessageActionFlushHistory{})
	case RenewKey:
		return m.beginRenewal()
	}
	return ErrOperation
}

// The event occupies its service packet's slot, never starts its own
// countdown and is not an unread message.
func (m *mutation) timerEvent(id int64, date int, out bool) error {
	if err := m.insert(id, date, 0, "", out, false, 0); err != nil {
		return err
	}
	if err := m.exec("UPDATE secret_messages SET seen=1 WHERE chat=? AND random=?", m.ID, id); err != nil {
		return err
	}
	return m.exec("INSERT INTO secret_timers(chat,random,seconds) VALUES(?,?,?)", m.ID, id, m.TTL)
}

func validText(text string) bool {
	return len(text) <= 4*4096 && utf8.ValidString(text) && utf8.RuneCountInString(text) <= 4096
}

func (m *mutation) insert(id int64, date, ttl int, text string, out, media bool, reply int64) error {
	// Remote in_seq_no gives a lower bound: an incoming message follows
	// everything it acknowledges. Other sends may already be in flight.
	position, seq := 2*m.Stream.Ack, m.Stream.In-1
	if out {
		seq = m.Stream.Out
		position = 2*seq + 1
	}
	payload, err := json.Marshal(text)
	if err != nil {
		return err
	}
	defer clear(payload)
	if reply != 0 && reply != id {
		if err := m.exec("INSERT INTO secret_replies(chat,random,target) VALUES(?,?,?)", m.ID, id, reply); err != nil {
			return err
		}
	}
	return m.exec(`INSERT INTO secret_messages(chat,random,outgoing,position,seq,date,ttl,payload,media)
 VALUES(?,?,?,?,?,?,?,?,?)`, m.ID, id, out, position, seq, date, ttl, payload, media)
}

func (h *Handshake) history(ctx context.Context, x *exchange) ([]Message, error) {
	now := x.clock(h.now().Unix())
	rows, err := h.inbox.db.QueryContext(ctx, `SELECT m.random,m.outgoing,m.seq,m.date,m.ttl,m.payload,m.media,m.seen,m.opened,m.expires,
 COALESCE((t.seq+1)*(2*t.outgoing-1),0),a.metadata,f.entities,
 CASE WHEN json_valid(CAST(a.location AS TEXT)) THEN COALESCE(json_extract(CAST(a.location AS TEXT),'$.Sticker.ID'),0) ELSE 0 END, e.seconds
 FROM secret_messages m LEFT JOIN secret_timers e ON e.chat=m.chat AND e.random=m.random LEFT JOIN secret_replies r ON r.chat=m.chat AND r.random=m.random
 LEFT JOIN secret_media a ON a.chat=m.chat AND a.random=m.random
 LEFT JOIN secret_format f ON f.chat=m.chat AND f.random=m.random
 LEFT JOIN secret_messages t ON t.chat=m.chat AND t.random=r.target AND (t.expires=0 OR t.expires>?)
 WHERE m.chat=? AND (m.expires=0 OR m.expires>?) ORDER BY m.position,m.seq`, now, x.ID, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// The index walks both streams in sequence order. At each outgoing
	// slot we have seen only incoming messages that do not acknowledge
	// that slot. Merge those by date for display, keeping the indexed
	// order on ties. A pending send has no date yet and follows them all.
	var messages, incoming []Message
	next := 0
	for rows.Next() {
		var v Message
		var payload, metadata, entities []byte
		var seq int
		if err := rows.Scan(&v.RandomID, &v.Outgoing, &seq, &v.Date, &v.TTL, &payload, &v.UnsupportedMedia, &v.Read, &v.Opened, &v.Expires, &v.ReplyTo, &metadata, &entities, &v.StickerID, &v.Timer); err != nil {
			return nil, err
		}
		// One message that cannot be read must not hide the others.
		if len(entities) > 0 {
			if json.Unmarshal(entities, &v.Entities) != nil {
				v.Entities = nil
			}
			clear(entities)
		}
		if len(metadata) > 0 {
			if json.Unmarshal(metadata, &v.Attachment) != nil {
				v.Attachment = nil
			}
			v.UnsupportedMedia = v.Attachment == nil
			clear(metadata)
		}
		if json.Unmarshal(payload, &v.Text) != nil {
			v.Text, v.Entities, v.UnsupportedMedia = "", nil, true
		}
		clear(payload)
		v.Delivered = !v.Outgoing || seq < x.Stream.Ack || v.Read || v.Opened
		v.LocalID = seq + 1
		if !v.Outgoing {
			v.LocalID = -v.LocalID
			incoming = append(incoming, v)
			continue
		}
		for next < len(incoming) && (v.Date == 0 || incoming[next].Date <= v.Date) {
			messages = append(messages, incoming[next])
			next++
		}
		if next == len(incoming) {
			incoming, next = incoming[:0], 0
		}
		messages = append(messages, v)
	}
	return append(messages, incoming[next:]...), rows.Err()
}

func (m *mutation) markRead(out bool, date int, at int64) error {
	m.deadlines = true
	return m.exec(`UPDATE secret_messages SET seen=1,
 expires=CASE WHEN ttl>0 AND expires=0 AND NOT `+openTimerSQL+` THEN ?+ttl ELSE expires END
 WHERE chat=? AND outgoing=? AND date>0 AND date<=? AND seen=0`, at, m.ID, out, date)
}

func (m *mutation) opened(out bool, id, at int64) error {
	m.deadlines = true
	return m.exec(`UPDATE secret_messages SET opened=1,
 expires=CASE WHEN ttl>0 AND expires=0 THEN ?+ttl ELSE expires END
 WHERE chat=? AND outgoing=? AND random=? AND opened=0`, at, m.ID, out, id)
}

func (m *mutation) remove(id int64) error {
	if err := m.exec("UPDATE secret_outbox SET service=1,data=replacement,replacement=NULL WHERE chat=? AND random=? AND replacement IS NOT NULL", m.ID, id); err != nil {
		return err
	}
	return m.exec("DELETE FROM secret_messages WHERE chat=? AND random=?", m.ID, id)
}

func (m *mutation) clearHistory() error {
	if err := m.exec("UPDATE secret_outbox SET service=1,data=replacement,replacement=NULL WHERE chat=? AND replacement IS NOT NULL", m.ID); err != nil {
		return err
	}
	return m.exec("DELETE FROM secret_messages WHERE chat=?", m.ID)
}

func (h *Handshake) expire(ctx context.Context, x *exchange) error {
	_, err := h.expireThrough(ctx, x.clock(h.now().Unix()))
	return err
}

// Expiry needs only the two message tables. Never wait for the account's
// RPC worker to release its exchange lock to delete overdue content.
func (h *Handshake) expireThrough(ctx context.Context, now int64) (bool, error) {
	var due bool
	if err := h.inbox.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM secret_messages WHERE expires>0 AND expires<=?)", now).Scan(&due); err != nil || !due {
		return false, err
	}
	tx, err := h.inbox.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE secret_outbox SET data=replacement,replacement=NULL,service=1
 WHERE replacement IS NOT NULL AND (chat,random) IN
 (SELECT chat,random FROM secret_messages WHERE expires>0 AND expires<=?)`, now); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM secret_messages WHERE expires>0 AND expires<=?", now); err != nil {
		return false, err
	}
	return true, tx.Commit()
}
