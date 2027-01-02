// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"path/filepath"
	"testing"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tg/e2e"
	"github.com/gotd/td/tgerr"
	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
)

// Telegram's published DH group. Independent test values were calculated
// with Python pow, hashlib and PyCryptodome AES-ECB over the IGE recurrence.
// The two exponents are bytes 0..255 and 255..0, the generator is 3.
const primeHex = "c71caeb9c6b1c9048e6c522f70f13f73980d40238e3e21c14934d037563d930f48198a0aa7c14058229493d22530f4dbfa336f6e0ac925139543aed44cce7c3720fd51f69458705ac68cd4fe6b6b13abdc9746512969328454f18faf8c595f642477fe96bb2a941d5bcd1d4ac8cc49880708fa9b378e3c4f3a9060bee67cf9a4a4a695811051907e162753b56b0f6b410dba74d8a84b2a14b3144e0ef1284754fd17ed950d5965b4b9dd46582db1178d169c6bc465b0d6ff9ca3928fef5b9ae4e418fc15e83ebea0f87fa9ff5eed70050ded2849f47bf959d956850ce929851f0d8115f635b105ee2e4e15d04b2454bf6f4fadf034b10403119cd8e3b92fcc5b"

func unhex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func readNotification(k [256]byte, initiator bool, id int64, packet []byte) (int, error) {
	data, err := openLayer(k, initiator, packet)
	if err != nil {
		return 0, err
	}
	l, err := decodeLayer(data, id)
	if err != nil {
		return 0, err
	}
	return l.Message.(*e2e.DecryptedMessageService).Action.(*e2e.DecryptedMessageActionNotifyLayer).Layer, nil
}

func TestIndependentExchange(t *testing.T) {
	o := offer{Prime: unhex(primeHex), G: 3, Private: make([]byte, 256)}
	for j := range o.Private {
		o.Private[j] = byte(j)
	}
	o.Public = new(big.Int).Exp(big.NewInt(3), new(big.Int).SetBytes(o.Private), new(big.Int).SetBytes(o.Prime)).Bytes()
	k, err := o.shared(unhex("9e55619c586d513b237a3b45820d816667069365f008152300e905d0e61d9e4e3b32f59a9bfdedfd349bb07738ce0d5284723fc8420b26dfd3de83b011f711040008347dce5c5e64b774063c4adc89d4be59ee433481683318be83e2ca04323f4a7f43cab070ff9f8fdd1e716b33e3d92d3845ec8c2fa5c274b2a2c52566c5dc515300d03bd67e974d44a47cebab9f1a708affdd70d0e23e273bd2062c851ba068d18639ea0ee2ac380a18344b9f5e01fc4bf7e4a4d8a391f707b9913eb5ee7dbfaedbbc1146a99d14d3b391f84d0be9ec8813715b3e7225a2ee04d2515235571a1d4e7e94ea3e30a4b1cf9bae64bca74bc1dbbac6f4c6d3d3523a220dd95eed"))
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(k[:])) != "5c206cafad40c402f84cdcd98598cef48bfd0e824bbfa71f47fc75d0a093abf7" || fingerprint(k) != -9100280745075491820 {
		t.Fatal("shared key or little-endian fingerprint differs")
	}
	v := verification(k)
	if fmt.Sprintf("%x", v[:]) != "356e3ce0766688139ab0c88214bc72b15c206cafad40c402f84cdcd98598cef48bfd0e82" || v.Code()[:24] != "35 6E 3C E0  76 66 88 13" || !bytes.Equal(v.Image().Pix[:4], []byte{1, 1, 3, 0}) {
		t.Fatal("key visualization differs")
	}
	for originator, wire := range map[bool]string{
		true:  "14bc72b1e04eb5815e6b692e35a94cf251a7a2e7000fda9a73e4756243402ecb04040d19b438f414edc776c4857f974f58dc6eb7036d28658abd7999b0020411c5df230a1ff532cd678c5857742448ab5cd4a8ddb2ead21389695219fb5dcfea6e2f4261cb85fd3fd4e6192c2bd8340d3afe9ad90f6aa7d9",
		false: "14bc72b1e04eb5818e3386484aa19876763c15135ff38952b0bc748ac976cee827e80dab9fc7ec3d6f5c2bcf34c43d059e5fcf8f7982156a34bb992a6a04476b88aab80962cdb85e64fd4cdb12abcea636f0abd4e0fe466bc9b45d4c6bbd80fc40a5059d8612d2a9675fa78728fced46d3abf13712efb207",
	} {
		b := unhex(wire)
		if layer, err := readNotification(k, originator, 12345, b); err != nil || layer != 151 {
			t.Fatalf("independent layer: %d %v", layer, err)
		}
		if _, err := readNotification(k, !originator, 12345, b); err == nil {
			t.Fatal("accepted reflected packet")
		}
		if _, err := readNotification(k, originator, 999, b); err == nil {
			t.Fatal("accepted wrong random ID")
		}
		for _, at := range []int{0, 8, len(b) - 1} {
			b[at] ^= 1
			if _, err := readNotification(k, originator, 12345, b); err == nil {
				t.Fatal("accepted altered service packet")
			}
			b[at] ^= 1
		}
	}
	if _, err := o.shared([]byte{1}); err == nil {
		t.Fatal("invalid public value accepted")
	}
	if _, err := makeOffer(&tg.MessagesDhConfig{G: 3, P: make([]byte, 256), Random: make([]byte, 256)}); err == nil {
		t.Fatal("invalid group accepted")
	}
}

type endpoint struct {
	id                    int64
	db                    string
	local                 *Inbox
	other                 *endpoint
	h                     *Handshake
	disabled, drop, alter bool
	beforeReply           func()
	acceptErr             error
	request               *tg.MessagesRequestEncryptionRequest
	sent                  *tg.MessagesSendEncryptedServiceRequest
	wire                  []tg.EncryptedMessageClass
	hold                  bool
	date                  int
	failText              bool
	reads                 int
	failSend              bool
	discards              int
}

func (e *endpoint) open(t *testing.T) {
	t.Helper()
	db, err := sql.Open("sqlite3", e.db)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if e.local == nil {
		e.local, err = Open(t.Context(), db, e.id, "test")
	} else {
		e.local.Close()
		e.local, err = Resume(t.Context(), db, e.id, "test")
	}
	if err != nil {
		t.Fatal(err)
	}
	e.h = e.local.Handshake(e)
}

func pair(t *testing.T) (*endpoint, *endpoint) {
	a := &endpoint{id: 10, db: filepath.Join(t.TempDir(), "a.db")}
	b := &endpoint{id: 20, db: filepath.Join(t.TempDir(), "b.db")}
	a.other, b.other = b, a
	a.open(t)
	b.open(t)
	return a, b
}
func (e *endpoint) AccountGetAuthorizations(context.Context) (*tg.AccountAuthorizations, error) {
	return &tg.AccountAuthorizations{Authorizations: []tg.Authorization{{}, {Current: true, EncryptedRequestsDisabled: e.disabled}}}, nil
}
func (e *endpoint) MessagesGetDhConfig(_ context.Context, r *tg.MessagesGetDhConfigRequest) (tg.MessagesDhConfigClass, error) {
	return &tg.MessagesDhConfig{P: unhex(primeHex), G: 3, Random: make([]byte, r.RandomLength)}, nil
}
func (e *endpoint) push(ctx context.Context, c tg.EncryptedChatClass) error {
	return e.local.keep(ctx, []tg.UpdateClass{&tg.UpdateEncryption{Chat: c, Date: 456}})
}

var offline = errors.New("test connection lost")

func (e *endpoint) MessagesRequestEncryption(ctx context.Context, r *tg.MessagesRequestEncryptionRequest) (tg.EncryptedChatClass, error) {
	if e.request != nil && (r.RandomID != e.request.RandomID || !bytes.Equal(r.GA, e.request.GA)) {
		return nil, errors.New("request changed")
	}
	e.request = r
	if err := e.other.push(ctx, &tg.EncryptedChatRequested{ID: r.RandomID, AccessHash: 77, AdminID: e.id, ParticipantID: e.other.id, GA: r.GA}); err != nil {
		return nil, err
	}
	if e.beforeReply != nil {
		e.beforeReply()
	}
	if e.drop {
		return nil, offline
	}
	return &tg.EncryptedChatWaiting{ID: r.RandomID, AccessHash: 77, AdminID: e.id, ParticipantID: e.other.id}, nil
}
func (e *endpoint) MessagesAcceptEncryption(ctx context.Context, r *tg.MessagesAcceptEncryptionRequest) (tg.EncryptedChatClass, error) {
	if e.acceptErr != nil {
		return nil, e.acceptErr
	}
	c := &tg.EncryptedChat{ID: r.Peer.ChatID, AccessHash: 77, AdminID: e.other.id, ParticipantID: e.id, GAOrB: r.GB, KeyFingerprint: r.KeyFingerprint}
	if e.alter {
		c.KeyFingerprint++
	}
	if err := e.other.push(ctx, c); err != nil {
		return nil, err
	}
	return c, nil
}
func (e *endpoint) MessagesDiscardEncryption(ctx context.Context, r *tg.MessagesDiscardEncryptionRequest) (bool, error) {
	e.discards++
	return true, e.other.push(ctx, &tg.EncryptedChatDiscarded{ID: r.ChatID})
}
func (e *endpoint) MessagesSendEncryptedService(ctx context.Context, r *tg.MessagesSendEncryptedServiceRequest) (tg.MessagesSentEncryptedMessageClass, error) {
	if e.sent != nil && r.RandomID == e.sent.RandomID && !bytes.Equal(r.Data, e.sent.Data) {
		return nil, errors.New("notification changed")
	}
	e.sent = r
	if e.failSend {
		return nil, offline
	}
	return e.transmit(ctx, &tg.EncryptedMessageService{RandomID: r.RandomID, ChatID: r.Peer.ChatID, Date: e.date, Bytes: r.Data})
}

func (e *endpoint) transmit(ctx context.Context, msg tg.EncryptedMessageClass) (tg.MessagesSentEncryptedMessageClass, error) {
	e.wire = append(e.wire, msg)
	if !e.hold {
		if err := e.deliver(ctx, msg); err != nil {
			return nil, err
		}
	}
	return &tg.MessagesSentEncryptedMessage{Date: e.date}, nil
}

func (e *endpoint) deliver(ctx context.Context, msg tg.EncryptedMessageClass) error {
	return e.other.local.keep(ctx, []tg.UpdateClass{&tg.UpdateNewEncryptedMessage{Message: msg}})
}

func (e *endpoint) MessagesSendEncrypted(ctx context.Context, r *tg.MessagesSendEncryptedRequest) (tg.MessagesSentEncryptedMessageClass, error) {
	sent, err := e.transmit(ctx, &tg.EncryptedMessage{RandomID: r.RandomID, ChatID: r.Peer.ChatID, Date: e.date, Bytes: r.Data, File: &tg.EncryptedFileEmpty{}})
	if e.failText {
		return nil, offline
	}
	return sent, err
}

func (e *endpoint) MessagesReadEncryptedHistory(ctx context.Context, r *tg.MessagesReadEncryptedHistoryRequest) (bool, error) {
	e.reads++
	return true, e.other.local.keep(ctx, []tg.UpdateClass{&tg.UpdateEncryptedMessagesRead{ChatID: r.Peer.ChatID, MaxDate: r.MaxDate, Date: e.date}})
}

func (e *endpoint) sync(t *testing.T, want State) Chat {
	t.Helper()
	if err := e.h.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	c, err := e.h.Chats(t.Context())
	if err != nil || len(c) != 1 || c[0].State != want {
		t.Fatalf("expected one %s chat: %v", want, err)
	}
	return c[0]
}

func TestTwoAccounts(t *testing.T) {
	ctx := t.Context()
	a, b := pair(t)
	first, err := a.h.Start(ctx, tg.InputUser{UserID: b.id, AccessHash: 99})
	if err != nil || first.State != Waiting {
		t.Fatal("request", err)
	}
	a.open(t)
	invite := b.sync(t, Invited)
	if invite.Peer != a.id || invite.ID != first.ID || b.sent != nil {
		t.Fatal("invitation")
	}
	b.disabled = true
	if _, err := b.h.Accept(ctx, first.ID); !errors.Is(err, ErrRequestsDisabled) {
		t.Fatal(err)
	}
	b.disabled = false
	b.failSend = true
	if _, err := b.h.Accept(ctx, first.ID); !errors.Is(err, offline) {
		t.Fatal(err)
	}
	b.open(t)
	b.failSend = false
	if _, err := b.h.Retry(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	aa, bb := a.sync(t, Established), b.sync(t, Established)
	if !aa.Ready || !bb.Ready || aa.Verification == (Verification{}) || aa.Verification != bb.Verification || aa.PeerLayer != localLayer || bb.PeerLayer != localLayer {
		t.Fatal("different keys or missing layer")
	}
	if err := a.h.Discard(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	for _, e := range []*endpoint{a, b} {
		e.sync(t, Closed)
		x, err := e.h.load(ctx, first.ID)
		if err != nil || x.Offer != nil || x.Key != nil || x.Verification != (Verification{}) {
			t.Fatal("key retained after discard")
		}
	}
}

func TestEarlyAcceptance(t *testing.T) {
	ctx := t.Context()
	a, b := pair(t)
	a.beforeReply = func() {
		c := b.sync(t, Invited)
		if _, err := b.h.Accept(ctx, c.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.h.Start(ctx, tg.InputUser{UserID: b.id, AccessHash: 99}); err != nil {
		t.Fatal(err)
	}
	if a.sync(t, Established).Verification != b.sync(t, Established).Verification {
		t.Fatal("reply overwrote the acceptance")
	}
}

func TestAcceptanceRace(t *testing.T) {
	ctx := t.Context()
	a, b := pair(t)
	c, err := a.h.Start(ctx, tg.InputUser{UserID: b.id, AccessHash: 99})
	if err != nil {
		t.Fatal(err)
	}
	b.sync(t, Invited)
	b.acceptErr = tgerr.New(400, "ENCRYPTION_ALREADY_ACCEPTED")
	if _, err := b.h.Accept(ctx, c.ID); !tgerr.Is(err, "ENCRYPTION_ALREADY_ACCEPTED") {
		t.Fatal(err)
	}
	b.open(t)
	b.sync(t, Closed)
	if b.sent != nil || b.discards != 0 {
		t.Fatal("interfered with winning session")
	}
}

func TestLostRequestReply(t *testing.T) {
	ctx := t.Context()
	a, b := pair(t)
	a.drop = true
	c, err := a.h.Start(ctx, tg.InputUser{UserID: b.id, AccessHash: 99})
	if !errors.Is(err, offline) || c.State != Requesting {
		t.Fatal(err)
	}
	a.open(t)
	b.sync(t, Invited)
	if _, err := b.h.Accept(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if a.sync(t, Established).Verification != b.sync(t, Established).Verification {
		t.Fatal("early acceptance lost")
	}
}

func TestRetryAndDecline(t *testing.T) {
	ctx := t.Context()
	a, b := pair(t)
	a.drop = true
	c, _ := a.h.Start(ctx, tg.InputUser{UserID: b.id, AccessHash: 99})
	a.open(t)
	a.drop = false
	if _, err := a.h.Retry(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	b.sync(t, Invited)
	if err := b.h.Discard(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	a.sync(t, Closed)
	if err := b.push(ctx, &tg.EncryptedChatRequested{ID: c.ID, AdminID: a.id, ParticipantID: b.id, GA: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	b.sync(t, Closed)
	if b.discards != 1 || b.sent != nil {
		t.Fatal("duplicate or silent acceptance")
	}
}

func TestCancelFirstRequest(t *testing.T) {
	ctx := t.Context()
	a, b := pair(t)
	a.drop = true
	c, err := a.h.Start(ctx, tg.InputUser{UserID: b.id, AccessHash: 77})
	if !errors.Is(err, offline) {
		t.Fatal(err)
	}
	a.open(t)
	if ok, err := a.local.CanRetire(ctx); err != nil || ok {
		t.Fatal("request lost", err)
	}
	if err := a.h.Discard(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	b.sync(t, Closed)
	if ok, err := a.local.CanRetire(ctx); err != nil || !ok {
		t.Fatal("cancelled request blocks retirement", err)
	}
}

func TestDiscardBeforeNotification(t *testing.T) {
	ctx := t.Context()
	a, b := pair(t)
	c, err := a.h.Start(ctx, tg.InputUser{UserID: b.id, AccessHash: 77})
	if err != nil {
		t.Fatal(err)
	}
	b.sync(t, Invited)
	if _, err := b.h.Accept(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.h.Discard(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	a.sync(t, Closed)
	if a.sent != nil {
		t.Fatal("sent a notification after a queued discard")
	}
}

func TestFingerprintMismatch(t *testing.T) {
	ctx := t.Context()
	a, b := pair(t)
	c, err := a.h.Start(ctx, tg.InputUser{UserID: b.id, AccessHash: 99})
	if err != nil {
		t.Fatal(err)
	}
	b.sync(t, Invited)
	b.alter = true
	if _, err := b.h.Accept(ctx, c.ID); !errors.Is(err, ErrExchange) {
		t.Fatal(err)
	}
	if err := a.h.Sync(ctx); !errors.Is(err, ErrExchange) {
		t.Fatal(err)
	}
	for _, e := range []*endpoint{a, b} {
		e.sync(t, Closed)
		if e.sent != nil || e.discards != 1 {
			t.Fatal("failed to abort")
		}
	}
}
