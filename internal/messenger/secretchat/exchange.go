// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	mt "github.com/gotd/td/crypto"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// ExchangeAPI is a subset of the account's existing client.
type ExchangeAPI interface {
	AccountGetAuthorizations(context.Context) (*tg.AccountAuthorizations, error)
	MessagesGetDhConfig(context.Context, *tg.MessagesGetDhConfigRequest) (tg.MessagesDhConfigClass, error)
	MessagesRequestEncryption(context.Context, *tg.MessagesRequestEncryptionRequest) (tg.EncryptedChatClass, error)
	MessagesAcceptEncryption(context.Context, *tg.MessagesAcceptEncryptionRequest) (tg.EncryptedChatClass, error)
	MessagesDiscardEncryption(context.Context, *tg.MessagesDiscardEncryptionRequest) (bool, error)
	MessagesSendEncrypted(context.Context, *tg.MessagesSendEncryptedRequest) (tg.MessagesSentEncryptedMessageClass, error)
	MessagesReadEncryptedHistory(context.Context, *tg.MessagesReadEncryptedHistoryRequest) (bool, error)
	MessagesSendEncryptedService(context.Context, *tg.MessagesSendEncryptedServiceRequest) (tg.MessagesSentEncryptedMessageClass, error)
}

var _ ExchangeAPI = (*tg.Client)(nil)

var ErrRequestsDisabled = errors.New("secret chat: requests disabled on this session")

// RequestsEnabled never modifies the device's privacy preferences.
func RequestsEnabled(ctx context.Context, api ExchangeAPI) (bool, error) {
	list, err := api.AccountGetAuthorizations(ctx)
	if err != nil {
		return false, err
	}
	if list != nil {
		for _, a := range list.Authorizations {
			if a.Current {
				return !a.EncryptedRequestsDisabled, nil
			}
		}
	}
	return false, errors.New("secret chat: current authorization unavailable")
}

type State string

const (
	Requesting  State = "requesting"
	Waiting     State = "waiting"
	Invited     State = "invited"
	Accepting   State = "accepting"
	Established State = "established"
	Closing     State = "closing"
	Closed      State = "closed"
)

// Chat is safe to show in a secret view. Never persist it in cloud history.
type Chat struct {
	ID           int
	Peer         int64
	Initiator    bool
	State        State
	PeerLayer    int
	Verification Verification
	TTL          int
	Unsupported  bool
	// Kept marks a chat closed by the other side, or by a fault: what was
	// said in it stays, to read and to remove. Removed is what is left of
	// one the user removed, so that nothing late brings it back.
	Kept     bool  `json:",omitempty"`
	Removed  bool  `json:",omitempty"`
	Readable bool  `json:"-"` // its history can be shown
	Stuck    bool  `json:"-"` // sending stopped at an error, to retry
	Pinned   bool  `json:"-"`
	Ready    bool  `json:"-"`
	Unread   int   `json:"-"`
	LastDate int64 `json:"-"` // newest visible message, or the start of an empty chat
}

type exchange struct {
	Chat
	Started        int64 `json:",omitempty"`
	AccessHash     int64
	UserHash       int64
	Offer          *offer        `json:",omitempty"`
	GA             []byte        `json:",omitempty"`
	GB             []byte        `json:",omitempty"`
	Key            []byte        `json:",omitempty"`
	Notify         *notification `json:",omitempty"`
	ReceivedNotify bool
	G              int
	Prime          []byte
	Stream         stream
}

// maxClockBack is how far back the clock of the system may be set without
// the time of a conversation following it: a deadline is not put off by
// minutes. Past it the clock was wrong before, and is right now.
const maxClockBack = 5 * 60

func (x *exchange) clock(now int64) int64 {
	if x.Stream.Clock-now > maxClockBack {
		return now
	}
	return max(now, x.Stream.Clock)
}

func (x *exchange) erase() {
	if x.Offer != nil {
		clear(x.Offer.Private)
	}
	clear(x.Key)
	x.Stream.erase()
}

func (x *exchange) close(state State) {
	x.erase()
	*x = exchange{Chat: Chat{ID: x.ID, Peer: x.Peer, Initiator: x.Initiator, State: state, Kept: x.Kept, Removed: x.Removed},
		// How far the peer had received us, and when, still marks the
		// messages of a kept history.
		Stream: stream{Ack: x.Stream.Ack, Clock: x.Stream.Clock}}
}

// lose closes a chat the user did not ask to close: the keys go, and what
// was said stays, as on Android.
func (x *exchange) lose(state State) {
	x.Kept = x.Kept || x.State == Established
	x.close(state)
}

func (c *Chat) readable(notified bool) bool {
	return c.Kept || c.State == Established && notified && c.PeerLayer >= minimumLayer
}

// A durable operation always precedes the corresponding RPC. The update
// handler independently commits incoming events while an RPC is in flight.
type Handshake struct {
	notice func(int, int, bool)
	inbox  *Inbox
	api    ExchangeAPI
	now    func() time.Time
	// background leaves the sending to the controller's senders.
	background bool
}

func (i *Inbox) Handshake(api ExchangeAPI) *Handshake {
	start := time.Now()
	return &Handshake{inbox: i, api: api, now: func() time.Time {
		// During this run moving the wall clock back must not extend a TTL.
		t := time.Now()
		if floor := start.Add(t.Sub(start)); floor.UnixNano() > t.UnixNano() {
			return floor
		}
		return t
	}}
}

func (h *Handshake) load(ctx context.Context, id int) (exchange, error) {
	var x exchange
	var b []byte
	err := h.inbox.db.QueryRowContext(ctx, "SELECT payload FROM secret_exchanges WHERE chat=?", id).Scan(&b)
	if err != nil {
		return x, err
	}
	defer clear(b)
	if json.Unmarshal(b, &x) != nil || x.ID != id {
		return exchange{}, ErrExchange
	}
	return x, nil
}

func (h *Handshake) save(ctx context.Context, x *exchange, event int64) error {
	return h.edit(ctx, x, event, nil)
}

func (h *Handshake) edit(ctx context.Context, x *exchange, event int64, apply func(*mutation) error) error {
	tx, err := h.inbox.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var deadlines bool
	if x != nil {
		m := mutation{ctx: ctx, tx: tx, exchange: x, now: x.clock(h.now().Unix())}
		if x.Started == 0 && x.State != Closing && x.State != Closed {
			// Older stores only have the start of the current key.
			x.Started = x.Stream.Created
			if x.Started == 0 {
				x.Started = m.now
			}
		}
		if x.State == Established {
			x.Stream.Clock = m.now
			if x.Notify != nil {
				if err := m.initialize(); err != nil {
					return err
				}
			}
		}
		if x.State == Closing || x.State == Closed {
			queries := []string{"DELETE FROM secret_outbox WHERE chat=?", "DELETE FROM secret_local WHERE chat=?"}
			if !x.Kept {
				queries = append(queries, "DELETE FROM secret_messages WHERE chat=?")
			}
			// Packets that could not be read would still open with a key kept
			// in a copy of the database.
			queries = append(queries, "UPDATE secret_inbox SET payload=CAST('null' AS BLOB) WHERE chat=? AND quarantine=1")
			for _, q := range queries {
				if _, err := tx.ExecContext(ctx, q, x.ID); err != nil {
					return err
				}
			}
		}
		if apply != nil {
			if err := apply(&m); err != nil {
				return err
			}
			deadlines = m.deadlines
		}
		b, err := json.Marshal(x)
		if err != nil {
			return err
		}
		defer clear(b)
		if _, err = tx.ExecContext(ctx, `INSERT INTO secret_exchanges(chat,payload) VALUES(?,?)
 ON CONFLICT(chat) DO UPDATE SET payload=excluded.payload`, x.ID, b); err != nil {
			return err
		}
	}
	if event != 0 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO secret_consumed(event) VALUES(?)`, event); err != nil {
			return err
		}
		// Keep the deduplication identity and digest, not a second copy of the event.
		if _, err = tx.ExecContext(ctx, `UPDATE secret_inbox SET payload=? WHERE id=? OR quarantine=1
 AND (chat,identity)=(SELECT chat,identity FROM secret_inbox WHERE id=?)`, []byte("null"), event, event); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if x != nil && (x.State == Closing || x.State == Closed) {
		h.inbox.stopUploads(x.ID)
		h.inbox.stuck.Delete(x.ID)
	}
	if deadlines {
		signal(h.inbox.reschedule)
	}
	return nil
}

// Chats are the chats to show, without those the user removed.
func (h *Handshake) Chats(ctx context.Context) ([]Chat, error) {
	chats, err := h.all(ctx)
	return slices.DeleteFunc(chats, func(c Chat) bool { return c.Removed }), err
}

func (h *Handshake) all(ctx context.Context) ([]Chat, error) {
	now := h.now().Unix()
	rows, err := h.inbox.db.QueryContext(ctx, `SELECT payload,
 (SELECT count(*) FROM secret_messages m WHERE m.chat=x.chat AND outgoing=0 AND seen=0 AND (expires=0 OR expires>?)),
 COALESCE((SELECT date FROM secret_messages m WHERE m.chat=x.chat AND (expires=0 OR expires>?)
 ORDER BY date DESC LIMIT 1),0), EXISTS(SELECT 1 FROM secret_local WHERE chat=x.chat AND pinned=1)
 FROM secret_exchanges x ORDER BY chat`, now, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var chats []Chat
	var problem error
	for rows.Next() {
		var b []byte
		var unread int
		var last int64
		var pinned bool
		if err := rows.Scan(&b, &unread, &last, &pinned); err != nil {
			return nil, err
		}
		var c struct {
			Chat
			Started        int64
			Stream         struct{ Created int64 }
			ReceivedNotify bool
		}
		err := json.Unmarshal(b, &c)
		clear(b)
		if err != nil {
			// The others are still to be shown and served.
			problem = ErrExchange
			continue
		}
		c.Pinned = pinned
		c.Unread = unread
		c.LastDate = last
		if last == 0 {
			c.LastDate = c.Started
			if c.LastDate == 0 {
				c.LastDate = c.Stream.Created
			}
		}
		c.Ready = c.State == Established && c.ReceivedNotify && c.PeerLayer >= minimumLayer && !c.Unsupported
		c.Readable = c.readable(c.ReceivedNotify)
		_, c.Stuck = h.inbox.stuck.Load(c.ID)
		chats = append(chats, c.Chat)
	}
	return chats, errors.Join(problem, rows.Err())
}

func (h *Handshake) offer(ctx context.Context) (offer, error) {
	cfg, err := h.api.MessagesGetDhConfig(ctx, &tg.MessagesGetDhConfigRequest{RandomLength: 256})
	if err != nil {
		return offer{}, err
	}
	return makeOffer(cfg)
}

func (h *Handshake) Start(ctx context.Context, peer tg.InputUser) (Chat, error) {
	h.inbox.exchanges.Lock()
	defer h.inbox.exchanges.Unlock()
	if peer.UserID <= 0 || peer.UserID == h.inbox.user || peer.AccessHash == 0 {
		return Chat{}, ErrExchange
	}
	o, err := h.offer(ctx)
	if err != nil {
		return Chat{}, err
	}
	defer clear(o.Private)
	// Telegram uses the positive random_id as the encrypted chat ID. Never
	// overwrite a pre-existing chat, even one that has already been closed.
	id := int(randomID() & 0x7fffffff)
	if id == 0 {
		return Chat{}, ErrExchange
	}
	if old, err := h.load(ctx, id); !errors.Is(err, sql.ErrNoRows) {
		old.erase()
		if err != nil {
			return Chat{}, err
		}
		return Chat{}, ErrExchange
	}
	x := exchange{Chat: Chat{ID: id, Peer: peer.UserID, Initiator: true, State: Requesting}, Offer: &o, UserHash: peer.AccessHash}
	defer x.erase()
	if err := h.save(ctx, &x, 0); err != nil {
		return Chat{}, err
	}
	return h.send(ctx, &x, false)
}

func (h *Handshake) Accept(ctx context.Context, id int) (Chat, error) {
	h.inbox.exchanges.Lock()
	defer h.inbox.exchanges.Unlock()
	// A discard may have arrived while the user was deciding.
	if err := h.syncChat(ctx, id, false); err != nil {
		return Chat{}, err
	}
	x, err := h.load(ctx, id)
	if err != nil {
		return Chat{}, err
	}
	defer x.erase()
	if x.State != Invited {
		return x.Chat, ErrExchange
	}
	enabled, err := RequestsEnabled(ctx, h.api)
	if err != nil {
		return x.Chat, err
	}
	if !enabled {
		return x.Chat, ErrRequestsDisabled
	}
	o, err := h.offer(ctx)
	if err != nil {
		return x.Chat, err
	}
	defer clear(o.Private)
	key, err := o.shared(x.GA)
	if err != nil {
		err = h.abort(ctx, &x, 0)
		return x.Chat, err
	}
	x.G, x.Prime = o.G, o.Prime
	x.GB, x.Key, x.State = o.Public, key[:], Accepting
	if err := h.save(ctx, &x, 0); err != nil {
		return Chat{}, err
	}
	return h.send(ctx, &x, false)
}

// Discard covers rejecting an invitation, cancelling a request and closing
// an established chat. Local key material is retired before the RPC. One
// closed already is removed from the list, with what is left of it.
func (h *Handshake) Discard(ctx context.Context, id int) error {
	h.inbox.exchanges.Lock()
	defer h.inbox.exchanges.Unlock()
	x, err := h.load(ctx, id)
	if err != nil {
		return err
	}
	x.Kept = false
	if x.State == Closed {
		x.Removed = true
		x.close(Closed)
		return h.save(ctx, &x, 0)
	}
	x.close(Closing)
	if err := h.save(ctx, &x, 0); err != nil {
		return err
	}
	_, err = h.send(ctx, &x, false)
	return err
}

// Retry repeats an ambiguous operation using the exact saved parameters.
func (h *Handshake) Retry(ctx context.Context, id int) (Chat, error) {
	h.inbox.exchanges.Lock()
	defer h.inbox.exchanges.Unlock()
	if err := h.syncChat(ctx, id, false); err != nil {
		return Chat{}, err
	}
	x, err := h.load(ctx, id)
	if err != nil {
		return Chat{}, err
	}
	defer x.erase()
	if x.State == Accepting {
		enabled, err := RequestsEnabled(ctx, h.api)
		if err != nil {
			return x.Chat, err
		}
		if !enabled {
			return x.Chat, ErrRequestsDisabled
		}
	}
	return h.send(ctx, &x, true)
}

func (h *Handshake) send(ctx context.Context, x *exchange, retry bool) (Chat, error) {
	peer := tg.InputEncryptedChat{ChatID: x.ID, AccessHash: x.AccessHash}
	var chat tg.EncryptedChatClass
	var err error
	switch x.State {
	case Requesting:
		if x.Offer == nil {
			return x.Chat, ErrExchange
		}
		chat, err = h.api.MessagesRequestEncryption(ctx, &tg.MessagesRequestEncryptionRequest{
			UserID: &tg.InputUser{UserID: x.Peer, AccessHash: x.UserHash}, RandomID: x.ID, GA: x.Offer.Public})
	case Accepting:
		if len(x.Key) != 256 {
			return x.Chat, ErrExchange
		}
		chat, err = h.api.MessagesAcceptEncryption(ctx, &tg.MessagesAcceptEncryptionRequest{
			Peer: peer, GB: x.GB, KeyFingerprint: fingerprint(mt.Key(x.Key))})
	case Closing:
		var ok bool
		ok, err = h.api.MessagesDiscardEncryption(ctx, &tg.MessagesDiscardEncryptionRequest{ChatID: x.ID})
		if err != nil && !tgerr.Is(err, "ENCRYPTION_ALREADY_DECLINED", "ENCRYPTION_ID_INVALID", "CHAT_ID_INVALID") {
			return x.Chat, err
		}
		if err == nil && !ok {
			return x.Chat, ErrExchange
		}
		x.close(Closed)
		return x.Chat, h.save(ctx, x, 0)
	case Established:
		return x.Chat, h.flush(ctx, x)
	default:
		return x.Chat, nil
	}
	if err != nil {
		// After a lost reply our own attempt may have succeeded. Retain
		// its state for updateEncryption. Never discard the winner's chat.
		taken := !retry && (x.State == Accepting && tgerr.Is(err, "ENCRYPTION_ALREADY_ACCEPTED") ||
			x.State == Requesting && tgerr.Is(err, "RANDOM_ID_DUPLICATE"))
		if taken || tgerr.Is(err, "ENCRYPTION_ALREADY_DECLINED", "ENCRYPTION_ID_INVALID", "CHAT_ID_INVALID", "USER_IS_BLOCKED", "USER_ID_INVALID", "INPUT_USER_DEACTIVATED", "DH_G_A_INVALID") {
			x.close(Closed)
			if saveErr := h.save(ctx, x, 0); saveErr != nil {
				return Chat{}, saveErr
			}
		}
		return x.Chat, err
	}
	if chat == nil || chat.GetID() != x.ID {
		return x.Chat, ErrExchange
	}
	if err := h.transition(ctx, x, chat, 0); err != nil {
		return Chat{}, err
	}
	return x.Chat, h.flush(ctx, x)
}

func (h *Handshake) abort(ctx context.Context, x *exchange, event int64) error {
	x.lose(Closing)
	if err := h.save(ctx, x, event); err != nil {
		return err
	}
	_, err := h.send(ctx, x, false)
	return errors.Join(ErrExchange, err)
}
