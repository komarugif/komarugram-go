// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"context"
	"database/sql"
	"errors"
	"time"

	mt "github.com/gotd/td/crypto"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tg/e2e"
	"github.com/gotd/td/tgerr"
)

var (
	ErrUnsupported = errors.New("secret chat: unsupported protocol action, update the client before continuing")
	ErrNotReady    = errors.New("secret chat: waiting for a compatible layer")
)

// Counters are raw counts. Only the wire representation includes parity.
// Attempted is advanced immediately before an RPC, whose reply can be lost.
type stream struct {
	In, Out, Ack, Attempted int
	AttemptedAt             int64 `json:",omitempty"` // when the last slot was
	InitialFingerprint      int64
	Clock, Created          int64
	Sent, Received          int
	ReadThrough, PeerRead   int
	PeerReadBefore          int
	PeerReadAt              int64
	Gaps                    map[int]buffered
	RequestedUntil          int
	Renewal                 *renewal
	Previous                []byte
}

type mutation struct {
	ctx context.Context
	tx  *sql.Tx
	*exchange
	now       int64
	deadlines bool
	notices   []incomingNotice
}

func (m *mutation) exec(q string, args ...any) error {
	_, err := m.tx.ExecContext(m.ctx, q, args...)
	return err
}

func parity(initiator bool) int {
	if initiator {
		return 1
	}
	return 0
}

// Adopt the first layer advertisement, including one persisted before
// the ordered outbox existed. It always occupies outgoing slot zero.
func (m *mutation) initialize() error {
	n := m.Notify
	if len(m.Key) != 256 {
		return ErrExchange
	}
	s := &m.Stream
	s.InitialFingerprint = fingerprint(mt.Key(m.Key))
	s.Created = m.now
	s.Out, s.Sent = 1, 1
	if n.Sent {
		s.Attempted = 1
	}
	if m.ReceivedNotify {
		s.In, s.Received = 1, 1
	}
	m.Notify = nil
	return m.exec("INSERT INTO secret_outbox(chat,seq,random,service,data,pending) VALUES(?,?,?,?,?,?)", m.ID, 0, n.ID, true, n.Data, !n.Sent)
}

func (m *mutation) service(action e2e.DecryptedMessageActionClass) error {
	if m.State != Established {
		return nil
	}
	return m.queue(&e2e.DecryptedMessageService{RandomID: randomID(), Action: action})
}

func (m *mutation) queue(msg e2e.DecryptedMessageClass) error {
	s := &m.Stream
	if len(m.Key) != 256 || s.Out >= 1<<30 || s.In >= 1<<30 {
		return ErrExchange
	}
	l := e2e.DecryptedMessageLayer{
		RandomBytes: make([]byte, 15), Layer: min(m.PeerLayer, localLayer),
		InSeqNo: 2*s.In + parity(!m.Initiator), OutSeqNo: 2*s.Out + parity(m.Initiator), Message: msg,
	}
	id := msg.GetRandomID()
	data, err := encodeLayer(mt.Key(m.Key), m.Initiator, &l)
	if err != nil {
		return err
	}
	_, service := msg.(*e2e.DecryptedMessageService)
	var replacement []byte
	if !service {
		// Prepare the self-delete under this epoch's key while it still
		// exists. No old key is needed to fill a deleted slot after renewal.
		l.Message = &e2e.DecryptedMessageService{RandomID: id, Action: &e2e.DecryptedMessageActionDeleteMessages{RandomIDs: []int64{id}}}
		replacement, err = encodeLayer(mt.Key(m.Key), m.Initiator, &l)
		if err != nil {
			return err
		}
	}
	if err := m.exec("INSERT INTO secret_outbox(chat,seq,random,service,data,replacement,pending) VALUES(?,?,?,?,?,?,1)", m.ID, s.Out, id, service, data, replacement); err != nil {
		return err
	}
	s.Out++
	s.Sent++
	return nil
}

// flush sends what waits in the chat, or leaves it to the senders. It is
// called with exchanges held.
func (h *Handshake) flush(ctx context.Context, x *exchange) error {
	if x.State != Established {
		return nil
	}
	if x.Unsupported {
		return ErrUnsupported
	}
	if x.Notify != nil {
		if err := h.save(ctx, x, 0); err != nil {
			return err
		}
	}
	i := h.inbox
	if h.background {
		signal(i.queued)
		return nil
	}
	if i.sending[x.ID] {
		// It sees what was added before it lets go of exchanges for good.
		return nil
	}
	i.sending[x.ID] = true
	defer delete(i.sending, x.ID)
	i.stuck.Delete(x.ID)
	err := h.transmit(ctx, x)
	if err != nil && ctx.Err() == nil {
		i.stuck.Store(x.ID, true)
	}
	return err
}

// request lets go of exchanges while f is on the network, and takes in
// what changed meanwhile: a message queued or received, a chat closed.
func (h *Handshake) request(ctx context.Context, x *exchange, f func() error) error {
	err := func() error {
		h.inbox.exchanges.Unlock()
		defer h.inbox.exchanges.Lock()
		return f()
	}()
	// A reply that came is kept even if the connection ends with it.
	fresh, loadErr := h.load(context.WithoutCancel(ctx), x.ID)
	if loadErr != nil {
		return errors.Join(err, loadErr)
	}
	x.erase()
	*x = fresh
	return err
}

// Send serially and stop on the first ambiguous reply. No SQL transaction
// spans a network call. Keep the exact packet until the peer acknowledges it.
func (h *Handshake) transmit(ctx context.Context, x *exchange) error {
	peer := tg.InputEncryptedChat{ChatID: x.ID, AccessHash: x.AccessHash}
	for x.State == Established {
		// If it fails, the query below still sends nothing overdue.
		_ = h.expire(ctx, x)
		now := x.clock(h.now().Unix())
		var seq int
		var id int64
		var service, silent, overdue bool
		var data, replacement, location []byte
		err := h.inbox.db.QueryRowContext(ctx, `SELECT o.seq,o.random,o.service,o.data,a.location,EXISTS(SELECT 1 FROM secret_silent WHERE chat=o.chat AND random=o.random),
 o.replacement,EXISTS(SELECT 1 FROM secret_messages WHERE chat=o.chat AND random=o.random AND expires>0 AND expires<=?) FROM secret_outbox o
 LEFT JOIN secret_media a ON a.chat=o.chat AND a.random=o.random
 WHERE o.chat=? AND o.pending=1 ORDER BY o.seq LIMIT 1`, now, x.ID).Scan(&seq, &id, &service, &data, &location, &silent, &replacement, &overdue)
		if overdue && replacement != nil {
			service, data = true, replacement
		}
		if errors.Is(err, sql.ErrNoRows) {
			through := x.Stream.ReadThrough
			if through == 0 {
				return nil
			}
			if err := h.request(ctx, x, func() error {
				ok, err := h.api.MessagesReadEncryptedHistory(ctx, &tg.MessagesReadEncryptedHistoryRequest{Peer: peer, MaxDate: through})
				if err == nil && !ok {
					err = ErrExchange
				}
				return err
			}); err != nil {
				return err
			}
			if x.State == Established && x.Stream.ReadThrough == through {
				x.Stream.ReadThrough = 0
				if err := h.save(context.WithoutCancel(ctx), x, 0); err != nil {
					return err
				}
			}
			continue
		}
		if err != nil {
			return err
		}
		if seq >= x.Stream.Attempted {
			x.Stream.Attempted, x.Stream.AttemptedAt = seq+1, h.now().Unix()
			if err := h.save(ctx, x, 0); err != nil {
				return err
			}
		}
		var sent tg.MessagesSentEncryptedMessageClass
		err = h.request(ctx, x, func() (err error) {
			defer clear(location)
			if service {
				sent, err = h.api.MessagesSendEncryptedService(ctx, &tg.MessagesSendEncryptedServiceRequest{Peer: peer, RandomID: id, Data: data})
			} else if len(location) > 0 {
				sent, err = h.sendFile(ctx, peer, seq, id, data, location, silent)
			} else {
				sent, err = h.api.MessagesSendEncrypted(ctx, &tg.MessagesSendEncryptedRequest{Silent: silent, Peer: peer, RandomID: id, Data: data})
			}
			return err
		})
		if errors.Is(err, errUploadCancelled) {
			continue
		}
		if tgerr.Is(err, "ENCRYPTION_DECLINED", "ENCRYPTION_ALREADY_DECLINED", "ENCRYPTION_ID_INVALID") {
			// The other side closed the chat, and the update that says so is
			// on its way, or lost.
			x.lose(Closed)
			return h.save(ctx, x, 0)
		}
		if err != nil {
			return err
		}
		if sent == nil {
			return ErrExchange
		}
		if x.State != Established {
			return nil
		}
		if err := h.edit(context.WithoutCancel(ctx), x, 0, func(m *mutation) error {
			if err := m.exec("UPDATE secret_outbox SET pending=0 WHERE chat=? AND seq=?", x.ID, seq); err != nil {
				return err
			}
			return m.dated(id, seq, sent.GetDate(), service)
		}); err != nil {
			return err
		}
	}
	return nil
}

// dated gives a message sent the server's date.
func (m *mutation) dated(id int64, seq, date int, service bool) error {
	if err := m.exec("UPDATE secret_messages SET date=? WHERE chat=? AND random=? AND date=0", date, m.ID, id); err != nil {
		return err
	}
	// A receipt may race a lost RPC reply. A message first sent
	// later in the same second is outside that receipt's boundary.
	if !service && seq < m.Stream.PeerReadBefore && m.Stream.PeerRead >= date {
		return m.markRead(true, m.Stream.PeerRead, m.Stream.PeerReadAt)
	}
	return nil
}

// arrived dates the messages the peer has acknowledged whose reply from the
// server was lost: without a date they would show as being sent for ever,
// and a receipt would never start their timer. The last one attempted was
// sent about when it was attempted, and no later than the packet that
// acknowledges it.
func (m *mutation) arrived(through, date int) error {
	rows, err := m.tx.QueryContext(m.ctx, "SELECT random,seq FROM secret_messages WHERE chat=? AND outgoing=1 AND date=0 AND seq<?", m.ID, through)
	if err != nil {
		return err
	}
	type slot struct {
		id  int64
		seq int
	}
	var lost []slot
	for rows.Next() {
		var v slot
		if err := rows.Scan(&v.id, &v.seq); err != nil {
			rows.Close()
			return err
		}
		lost = append(lost, v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, v := range lost {
		at := date
		// Two seconds allow for this clock being ahead of the server's.
		if s := m.Stream; s.AttemptedAt > 2 && v.seq == s.Attempted-1 {
			at = min(at, int(s.AttemptedAt)-2)
		}
		if err := m.dated(v.id, v.seq, max(at, 1), false); err != nil {
			return err
		}
	}
	return nil
}

// An absolute deadline survives shutdown. Recheck the wall clock on wake,
// including after a suspend or manual clock change.
func (h *Handshake) nextExpiry(ctx context.Context) (time.Duration, error) {
	var deadline int64
	if err := h.inbox.db.QueryRowContext(ctx, "SELECT COALESCE(MIN(expires),0) FROM secret_messages WHERE expires>0").Scan(&deadline); err != nil {
		return 0, err
	}
	if deadline == 0 {
		return 0, nil
	}
	return max(time.Millisecond, min(time.Minute, time.Unix(deadline, 0).Sub(h.now()))), nil
}

// capDeadlines brings back the deadlines counted from a clock that was
// ahead: none is further away than the whole timer.
func (h *Handshake) capDeadlines(ctx context.Context) error {
	now := h.now().Unix()
	_, err := h.inbox.db.ExecContext(ctx, "UPDATE secret_messages SET expires=?+ttl WHERE expires>0 AND expires>?+ttl", now, now+maxClockBack)
	return err
}
