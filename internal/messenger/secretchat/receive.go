// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"context"
	"encoding/binary"
	"errors"

	mt "github.com/gotd/td/crypto"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tg/e2e"
)

// maxGap is how many slots of the peer's may be missing at once: a week
// offline can leave out hundreds, as the server keeps nothing older.
const maxGap = 1000

// Nothing else about a received message crosses the notification boundary.
type incomingNotice struct {
	date   int
	silent bool
}

// Store only authenticated, out-of-order layers in the protected database.
// A resend request inside a gap has already been acted on.
type buffered struct {
	File        *tg.EncryptedFile `json:",omitempty"`
	ID          int64
	Date        int
	Layer       []byte
	Fingerprint int64
}

func (x *exchange) decrypt(msg tg.EncryptedMessageClass) (buffered, error) {
	packet := msg.GetBytes()
	keys := [][]byte{x.Key, x.Stream.Previous}
	if r := x.Stream.Renewal; r != nil {
		keys = append(keys, r.Candidate)
	}
	for _, key := range keys {
		if len(key) != 256 {
			continue
		}
		data, err := openLayer(mt.Key(key), !x.Initiator, packet)
		if err == nil {
			var file *tg.EncryptedFile
			if v, ok := msg.(*tg.EncryptedMessage); ok {
				file, _ = v.File.(*tg.EncryptedFile)
			}
			return buffered{ID: msg.GetRandomID(), Date: msg.GetDate(), Layer: data, File: file, Fingerprint: int64(binary.LittleEndian.Uint64(packet))}, nil
		}
	}
	return buffered{}, errPacket
}

func (h *Handshake) receive(ctx context.Context, x *exchange, e Event) error {
	var err error
	switch u := e.Update.(type) {
	case *tg.UpdateEncryptedMessagesRead:
		err = h.edit(ctx, x, e.ID, func(m *mutation) error {
			if u.MaxDate <= 0 {
				return nil
			}
			at := m.timestamp(u.Date)
			if u.MaxDate >= m.Stream.PeerRead {
				m.Stream.PeerRead, m.Stream.PeerReadAt = u.MaxDate, at
				m.Stream.PeerReadBefore = m.Stream.Attempted
			}
			return m.markRead(true, u.MaxDate, at)
		})
	case *tg.UpdateNewEncryptedMessage:
		packet, openErr := x.decrypt(u.Message)
		if openErr != nil {
			_, err = h.inbox.db.ExecContext(ctx, "UPDATE secret_inbox SET quarantine=1 WHERE id=?", e.ID)
			return err
		}
		var notices []incomingNotice
		err = h.edit(ctx, x, e.ID, func(m *mutation) error {
			if err := m.accept(packet); err != nil {
				return err
			}
			notices = m.notices
			return nil
		})
		if err == nil && h.notice != nil {
			for _, n := range notices {
				h.notice(x.ID, n.date, n.silent)
			}
		}
	default:
		// A lifecycle update arriving between passes belongs to the next drain.
		return nil
	}
	if errors.Is(err, ErrExchange) {
		return h.abort(ctx, x, e.ID)
	}
	if errors.Is(err, ErrUnsupported) {
		// The transaction may have touched several buffered packets. Preserve
		// the last committed state and the original event for a newer client.
		saved, loadErr := h.load(ctx, x.ID)
		if loadErr != nil {
			return loadErr
		}
		defer saved.erase()
		saved.Unsupported = true
		return errors.Join(err, h.save(ctx, &saved, 0))
	}
	return err
}

func (m *mutation) timestamp(date int) int64 {
	if date <= 0 {
		return m.now
	}
	return min(m.now, int64(date))
}

func (m *mutation) accept(p buffered) error {
	_, seq, err := sequence(p.Layer, m.Initiator)
	if err != nil {
		return err
	}
	s := &m.Stream
	if seq < s.In {
		return nil
	}
	if _, exists := s.Gaps[seq]; exists {
		return nil
	}
	if seq-s.In > maxGap {
		return ErrExchange
	}
	l, err := decodeLayer(p.Layer, p.ID)
	if err != nil {
		return err
	}
	if ack := m.acknowledged(l); ack > s.Attempted || ack < s.Ack {
		return ErrExchange
	}
	if r := s.Renewal; r != nil && len(r.Candidate) == 256 && fingerprint(mt.Key(r.Candidate)) == p.Fingerprint {
		m.useCandidate()
	}
	if msg, ok := l.Message.(*e2e.DecryptedMessageService); ok {
		if a, ok := msg.Action.(*e2e.DecryptedMessageActionResend); ok {
			if err := m.resend(a); err != nil {
				return err
			}
		}
	}
	if seq > s.In {
		if s.Gaps == nil {
			s.Gaps = make(map[int]buffered)
		}
		size := len(p.Layer)
		for _, q := range s.Gaps {
			size += len(q.Layer)
		}
		if size > 2<<20 {
			return ErrExchange
		}
		s.Gaps[seq] = p
	} else {
		for {
			if err := m.ordered(p, l); err != nil {
				return err
			}
			next, ok := s.Gaps[s.In]
			if !ok {
				break
			}
			delete(s.Gaps, s.In)
			p = next
			l, err = decodeLayer(p.Layer, p.ID)
			if err != nil {
				return err
			}
		}
	}
	if len(s.Gaps) > 0 && s.In >= s.RequestedUntil {
		end := s.In + maxGap
		for n := range s.Gaps {
			end = min(n, end)
		}
		s.RequestedUntil = end
		bit := parity(!m.Initiator)
		return m.service(&e2e.DecryptedMessageActionResend{StartSeqNo: 2*s.In + bit, EndSeqNo: 2*(end-1) + bit})
	}
	return m.optional(m.maybeRenew)
}

// acknowledged is how many of our slots the packet says it has received.
// Asked again for a message it has since deleted, Android fills the slot
// with a deletion numbered in_seq_no = out_seq_no + 1, which says nothing
// of what it has (SecretChatHelper.resendMessages).
func (m *mutation) acknowledged(l *e2e.DecryptedMessageLayer) int {
	if msg, ok := l.Message.(*e2e.DecryptedMessageService); ok && l.OutSeqNo/2 < m.Stream.RequestedUntil {
		if _, ok := msg.Action.(*e2e.DecryptedMessageActionDeleteMessages); ok {
			return m.Stream.Ack
		}
	}
	return l.InSeqNo / 2
}

func (m *mutation) resend(a *e2e.DecryptedMessageActionResend) error {
	start, end := a.StartSeqNo, a.EndSeqNo
	if start < 0 || end < start || start%2 != parity(m.Initiator) || end%2 != start%2 || end/2 >= m.Stream.Attempted {
		return ErrExchange
	}
	result, err := m.tx.ExecContext(m.ctx, "UPDATE secret_outbox SET pending=1 WHERE chat=? AND seq BETWEEN ? AND ?", m.ID, start/2, end/2)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if int(n) != (end-start)/2+1 {
		return ErrExchange
	}
	return nil
}

func (m *mutation) ordered(p buffered, l *e2e.DecryptedMessageLayer) error {
	defer clear(p.Layer)
	s := &m.Stream
	ack := m.acknowledged(l)
	if ack < s.Ack || ack > s.Attempted {
		return ErrExchange
	}
	if ack > s.Ack {
		if err := m.arrived(ack, p.Date); err != nil {
			return err
		}
		if err := m.exec("DELETE FROM secret_outbox WHERE chat=? AND seq<?", m.ID, ack); err != nil {
			return err
		}
	}
	s.In++
	s.Ack = ack
	if len(m.Key) != 256 {
		return ErrExchange
	}
	if p.Fingerprint == fingerprint(mt.Key(m.Key)) {
		s.Received++
		if s.Previous != nil {
			if err := m.confirm(); err != nil {
				return err
			}
		}
	} else if len(s.Previous) != 256 || p.Fingerprint != fingerprint(mt.Key(s.Previous)) {
		return ErrExchange
	}
	m.PeerLayer = max(m.PeerLayer, l.Layer)
	// The peer numbers its messages at random. One with a number in use,
	// its own or ours, takes its slot and says nothing: it could not be
	// told from the other, and must not stop those after it.
	if known, err := m.known(p.ID); err != nil {
		return err
	} else if known && !removal(l.Message) {
		return nil
	}
	switch msg := l.Message.(type) {
	case *e2e.DecryptedMessage:
		m.notices = append(m.notices, incomingNotice{p.Date, msg.Silent})
		return m.text(p, msg.TTL, msg.Message, msg.Media, msg.ReplyToRandomID, msg.GroupedID, msg.Entities)
	case *e2e.DecryptedMessage46:
		m.notices = append(m.notices, incomingNotice{date: p.Date})
		return m.text(p, msg.TTL, msg.Message, msg.Media, msg.ReplyToRandomID, 0, msg.Entities)
	case *e2e.DecryptedMessageService:
		if _, ok := msg.Action.(*e2e.DecryptedMessageActionScreenshotMessages); ok {
			if err := m.insert(p.ID, p.Date, 0, "", false, true, 0); err != nil {
				return err
			}
			return m.storeAttachment(p.ID, Attachment{Screenshot: true}, fileRef{}, nil)
		}
		if err := m.action(msg.Action, p.Date); err != nil {
			return err
		}
		if _, ok := msg.Action.(*e2e.DecryptedMessageActionSetMessageTTL); ok {
			return m.timerEvent(p.ID, p.Date, false)
		}
		return nil
	}
	return ErrUnsupported
}

func (m *mutation) known(id int64) (found bool, err error) {
	err = m.tx.QueryRowContext(m.ctx, "SELECT EXISTS(SELECT 1 FROM secret_messages WHERE chat=? AND random=?)", m.ID, id).Scan(&found)
	return found, err
}

// removal is a deletion, which has the number of what it deletes when it
// was sent in its place.
func removal(m e2e.DecryptedMessageClass) bool {
	s, ok := m.(*e2e.DecryptedMessageService)
	if !ok {
		return false
	}
	_, ok = s.Action.(*e2e.DecryptedMessageActionDeleteMessages)
	return ok
}

func (m *mutation) text(p buffered, ttl int, text string, media e2e.DecryptedMessageMediaClass, reply, group int64, entities []e2e.MessageEntityClass) error {
	if ttl < 0 || ttl > maxTTL {
		return ErrExchange
	}
	_, empty := media.(*e2e.DecryptedMessageMediaEmpty)
	_, web := media.(*e2e.DecryptedMessageMediaWebPage)
	placeholder := media != nil && !empty && !web
	if placeholder {
		if a, ref, caption, ok := incomingAttachment(p, media); ok {
			ttl = mediaTTL(ttl, a.Media)
			if text == "" {
				text = caption
			}
			a.Group = group
			if err := m.storeAttachment(p.ID, a, ref, nil); err != nil {
				return err
			}
		}
	}
	if !validText(text) {
		// Nothing says how to show it. The slot and a placeholder stay.
		text, entities, placeholder = "", nil, true
	}
	if err := m.storeFormatting(p.ID, text, entities, false); err != nil {
		return err
	}
	return m.insert(p.ID, p.Date, ttl, text, false, placeholder, reply)
}

func (m *mutation) action(action e2e.DecryptedMessageActionClass, date int) error {
	switch a := action.(type) {
	case *e2e.DecryptedMessageActionNotifyLayer:
		if a.Layer < minimumLayer {
			return ErrUnsupported
		}
		m.PeerLayer = max(m.PeerLayer, a.Layer)
		m.ReceivedNotify = true
	case *e2e.DecryptedMessageActionSetMessageTTL:
		if a.TTLSeconds < 0 || a.TTLSeconds > maxTTL {
			return ErrExchange
		}
		m.TTL = a.TTLSeconds
	case *e2e.DecryptedMessageActionDeleteMessages:
		for _, id := range a.RandomIDs {
			if err := m.remove(id); err != nil {
				return err
			}
		}
	case *e2e.DecryptedMessageActionFlushHistory:
		return m.clearHistory()
	case *e2e.DecryptedMessageActionReadMessages:
		for _, id := range a.RandomIDs {
			if err := m.opened(true, id, m.timestamp(date)); err != nil {
				return err
			}
		}
	case *e2e.DecryptedMessageActionResend, *e2e.DecryptedMessageActionTyping, *e2e.DecryptedMessageActionNoop:
		// Resends are processed immediately, even ahead of a gap.
	default:
		return m.rekey(action)
	}
	return nil
}
