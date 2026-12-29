// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"context"
	"database/sql"
	"errors"

	mt "github.com/gotd/td/crypto"
	"github.com/gotd/td/tg"
)

func (h *Handshake) transition(ctx context.Context, x *exchange, c tg.EncryptedChatClass, event int64) error {
	if x.State == Closed {
		return h.save(ctx, nil, event)
	}
	if _, ok := c.(*tg.EncryptedChatDiscarded); ok {
		x.close(Closed)
		return h.save(ctx, x, event)
	}
	if x.State == Closing {
		return h.save(ctx, nil, event)
	}
	admin, participant := h.inbox.user, x.Peer
	if !x.Initiator {
		admin, participant = participant, admin
	}
	switch v := c.(type) {
	case *tg.EncryptedChatRequested:
		if x.State != "" {
			return h.save(ctx, nil, event)
		}
		if v.ParticipantID != h.inbox.user || v.AdminID <= 0 || v.AdminID == h.inbox.user || len(v.GA) == 0 || len(v.GA) > 256 {
			return h.save(ctx, nil, event)
		}
		x.State, x.Peer, x.AccessHash, x.GA = Invited, v.AdminID, v.AccessHash, v.GA
		x.Started = int64(v.Date)
	case *tg.EncryptedChatWaiting:
		if x.State != Requesting {
			return h.save(ctx, nil, event)
		}
		if !x.Initiator || v.AdminID != admin || v.ParticipantID != participant {
			return h.abort(ctx, x, event)
		}
		x.State, x.AccessHash, x.UserHash = Waiting, v.AccessHash, 0
		if v.Date > 0 {
			x.Started = int64(v.Date)
		}
	case *tg.EncryptedChat:
		if x.State == Established {
			if v.AdminID != admin || v.ParticipantID != participant || x.AccessHash != v.AccessHash ||
				len(x.Key) != 256 || x.Stream.InitialFingerprint != v.KeyFingerprint {
				return h.abort(ctx, x, event)
			}
			return h.save(ctx, nil, event)
		}
		if x.State == Invited {
			// Acceptance on another device never grants this device the key.
			x.close(Closed)
			return h.save(ctx, x, event)
		}
		if x.State != Requesting && x.State != Waiting && x.State != Accepting {
			return h.save(ctx, nil, event)
		}
		if v.AdminID != admin || v.ParticipantID != participant || (x.AccessHash != 0 && v.AccessHash != x.AccessHash) {
			return h.abort(ctx, x, event)
		}
		if x.Initiator {
			if x.Offer == nil {
				return h.abort(ctx, x, event)
			}
			k, err := x.Offer.shared(v.GAOrB)
			if err != nil {
				return h.abort(ctx, x, event)
			}
			x.Key = k[:]
		}
		if len(x.Key) != 256 || fingerprint(mt.Key(x.Key)) != v.KeyFingerprint {
			return h.abort(ctx, x, event)
		}
		key := mt.Key(x.Key)
		defer clear(key[:])
		n, err := makeNotification(key, x.Initiator)
		if err != nil {
			return err
		}
		if x.Offer != nil {
			x.G, x.Prime = x.Offer.G, x.Offer.Prime
			clear(x.Offer.Private)
		}
		x.Offer, x.GA, x.GB, x.UserHash = nil, nil, nil, 0
		x.AccessHash, x.Verification, x.Notify = v.AccessHash, verification(key), &n
		x.PeerLayer, x.State = initialLayer, Established
		if v.Date > 0 {
			x.Started = int64(v.Date)
		}
	default:
		return h.save(ctx, nil, event)
	}
	return h.save(ctx, x, event)
}

// Sync handles lifecycle updates before applying authenticated messages.
func (h *Handshake) Sync(ctx context.Context) error {
	return h.drain(ctx, false)
}

func (h *Handshake) drain(ctx context.Context, reconnect bool) error {
	h.inbox.exchanges.Lock()
	defer h.inbox.exchanges.Unlock()
	ids, err := h.inbox.PendingChats(ctx)
	if err != nil {
		return err
	}
	var problems []error
	if reconnect {
		// Include queues with no new events. One incompatible chat must
		// never prevent recovery or retries in another.
		chats, err := h.Chats(ctx)
		if err != nil {
			return err
		}
		pending := make(map[int]bool, len(ids))
		for _, id := range ids {
			pending[id] = true
		}
		for _, c := range chats {
			if c.Unsupported {
				// This build may read what stopped an earlier one.
				x, err := h.load(ctx, c.ID)
				if err != nil {
					return err
				}
				x.Unsupported = false
				err = h.save(ctx, &x, 0)
				x.erase()
				if err != nil {
					return err
				}
			}
			if !pending[c.ID] && (c.State == Closing || c.State == Established) {
				ids = append(ids, c.ID)
			}
		}
	}
	for _, id := range ids {
		if err := h.syncChat(ctx, id, true); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

func (h *Handshake) syncChat(ctx context.Context, id int, dispatch bool) error {
	x, err := h.load(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		x.ID = id
	} else if err != nil {
		return err
	}
	defer x.erase()
	// A pushed service message can arrive before the acceptance update.
	// Apply lifecycle changes before interpreting ordered messages.
	for pass := 0; pass < 2; pass++ {
		var after int64
		if pass == 1 && x.State != Established {
			break
		}
		for {
			events, err := h.inbox.Pending(ctx, id, after, 64)
			if err != nil {
				return err
			}
			for _, e := range events {
				after = e.ID
				if pass == 0 {
					if u, ok := e.Update.(*tg.UpdateEncryption); ok {
						if err := h.transition(ctx, &x, u.Chat, e.ID); err != nil {
							return err
						}
					}
					continue
				}
				if x.Unsupported {
					return ErrUnsupported
				}
				if err := h.receive(ctx, &x, e); err != nil {
					return err
				}
			}
			if len(events) < 64 {
				break
			}
		}
	}
	if !dispatch {
		return nil
	}
	if x.State == Closing {
		_, err := h.send(ctx, &x, true)
		return err
	}
	return h.flush(ctx, &x)
}

// Only a previously consented operation may be resumed automatically.
func (h *Handshake) resume(ctx context.Context) error {
	return h.drain(ctx, true)
}
