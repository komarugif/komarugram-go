// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	mt "github.com/gotd/td/crypto"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tg/e2e"
)

const epoch = 1700000000

func (e *endpoint) clock(date int) {
	e.date = date
	e.h.now = func() time.Time { return time.Unix(int64(e.date), 0) }
}

func conversation(t *testing.T) (*endpoint, *endpoint, int) {
	t.Helper()
	return conversationAt(t, epoch)
}

func conversationAt(t *testing.T, date int) (*endpoint, *endpoint, int) {
	t.Helper()
	a, b := pair(t)
	a.clock(date)
	b.clock(date)
	c, err := a.h.Start(t.Context(), tg.InputUser{UserID: b.id, AccessHash: 77})
	if err != nil {
		t.Fatal(err)
	}
	b.sync(t, Invited)
	if _, err := b.h.Accept(t.Context(), c.ID); err != nil {
		t.Fatal(err)
	}
	a.sync(t, Established)
	b.sync(t, Established)
	a.wire, b.wire = nil, nil
	return a, b, c.ID
}

func (e *endpoint) restart(t *testing.T) {
	e.open(t)
	e.clock(e.date)
}

func (e *endpoint) op(t *testing.T, id int, op Operation) []Message {
	t.Helper()
	v, err := e.h.Messages(t.Context(), id, op)
	if err != nil {
		t.Fatalf("operation %d: %v", op.Kind, err)
	}
	return v
}

func (e *endpoint) send(t *testing.T, id int, text string) Message {
	t.Helper()
	v := e.op(t, id, Operation{Kind: SendText, Text: text})
	return v[len(v)-1]
}

func (e *endpoint) want(t *testing.T, id int, texts ...string) []Message {
	t.Helper()
	// This helper checks user messages. Timer events have their own
	// assertions for ordering, direction, dates and persistence.
	v := slices.DeleteFunc(e.op(t, id, Operation{}), func(v Message) bool { return v.Timer != nil })
	if len(v) != len(texts) {
		t.Fatalf("history length %d, want %d", len(v), len(texts))
	}
	for j, text := range texts {
		if v[j].Text != text {
			t.Fatalf("unexpected text at %d", j)
		}
	}
	return v
}

func TestTextDeliveryAndReading(t *testing.T) {
	a, b, id := conversation(t)
	const text = "Привет, мир 👋🏾\nこんにちは"
	msg := a.send(t, id, text)
	if msg.Delivered || msg.Read || msg.Opened || msg.Date != epoch {
		t.Fatal("server acceptance is not a read")
	}
	if bytes.Contains(a.wire[0].GetBytes(), []byte(text)) {
		t.Fatal("plaintext on wire")
	}
	if b.sync(t, Established).Unread != 1 {
		t.Fatal("missing unread count")
	}
	if v := b.want(t, id, text)[0]; v.Outgoing || v.Read || v.RandomID != msg.RandomID || b.reads != 0 || v.LocalID >= 0 || msg.LocalID <= 0 {
		t.Fatal("unexpected receipt")
	}
	b.send(t, id, "ответ")
	a.send(t, id, "later")
	a.sync(t, Established)
	v := a.want(t, id, text, "ответ", "later")
	if !v[0].Delivered || v[0].Read || v[2].Delivered {
		t.Fatal("wrong acknowledgement boundary")
	}
	b.op(t, id, Operation{Kind: MarkRead, MaxDate: epoch})
	if chats, err := b.h.Chats(t.Context()); err != nil || len(chats) != 1 || chats[0].Unread != 0 {
		t.Fatal("unread count after receipt", err)
	}
	a.sync(t, Established)
	if v := a.want(t, id, text, "ответ", "later")[0]; !v.Read || v.Opened || b.reads != 1 {
		t.Fatal("read receipt")
	}
	b.op(t, id, Operation{Kind: OpenContent, RandomID: msg.RandomID})
	a.sync(t, Established)
	if !a.want(t, id, text, "ответ", "later")[0].Opened {
		t.Fatal("missing content receipt")
	}
	if a.send(t, id, "same second").Read {
		t.Fatal("receipt covered a later send")
	}
}

func TestLocalReplies(t *testing.T) {
	a, b, id := conversation(t)
	parent := a.send(t, id, "question")
	b.sync(t, Established)
	remote := b.want(t, id, "question")[0]
	v := b.op(t, id, Operation{Kind: SendText, ReplyTo: remote.LocalID, Text: "answer"})
	if remote.LocalID >= 0 || v[1].ReplyTo != remote.LocalID {
		t.Fatal("reply to incoming message")
	}
	a.sync(t, Established)
	a.restart(t)
	v = a.want(t, id, "question", "answer")
	if v[1].ReplyTo != parent.LocalID {
		t.Fatal("reply did not resolve on the other device")
	}
	a.op(t, id, Operation{Kind: Delete, RandomIDs: []int64{parent.RandomID}})
	if a.want(t, id, "answer")[0].ReplyTo != 0 {
		t.Fatal("dangling quote")
	}
	if _, err := a.h.Messages(t.Context(), id, Operation{Kind: SendText, ReplyTo: parent.LocalID, Text: "stale"}); !errors.Is(err, ErrOperation) {
		t.Fatal("replied to deleted message")
	}
}

func TestDeleteSelection(t *testing.T) {
	a, b, id := conversation(t)
	first := a.send(t, id, "first")
	a.send(t, id, "keep")
	b.sync(t, Established)
	last := b.send(t, id, "last")
	a.sync(t, Established)
	before := len(a.wire)
	if _, err := a.h.Messages(t.Context(), id, Operation{Kind: Delete, RandomIDs: []int64{first.RandomID, 0}}); !errors.Is(err, ErrOperation) {
		t.Fatal("invalid selection accepted", err)
	}
	a.want(t, id, "first", "keep", "last")
	a.op(t, id, Operation{Kind: Delete, RandomIDs: []int64{first.RandomID, last.RandomID}})
	if len(a.wire) != before+1 {
		t.Fatal("expected one service message for the selection")
	}
	b.sync(t, Established)
	a.restart(t)
	b.restart(t)
	a.want(t, id, "keep")
	b.want(t, id, "keep")
}

func TestDialogLastDate(t *testing.T) {
	a, b, id := conversation(t)
	check := func(e *endpoint, want int) {
		t.Helper()
		chats, err := e.h.Chats(t.Context())
		if err != nil || len(chats) != 1 || chats[0].LastDate != int64(want) {
			t.Fatalf("expected one dialog at %d, got %d dialogs, error %v", want, len(chats), err)
		}
	}
	check(a, epoch)
	a.clock(epoch + 10)
	a.send(t, id, "first")
	b.sync(t, Established)
	check(b, epoch+10)
	b.clock(epoch + 20)
	last := b.send(t, id, "second")
	a.sync(t, Established)
	check(a, epoch+20)
	check(b, epoch+20)
	a.clock(epoch + 30)
	a.op(t, id, Operation{Kind: Delete, RandomIDs: []int64{last.RandomID}})
	a.restart(t)
	check(a, epoch+10)
	a.op(t, id, Operation{Kind: ClearHistory})
	check(a, epoch)
}

func TestHistoryWithDelayedAcknowledgement(t *testing.T) {
	a, b, id := conversation(t)
	a.send(t, id, "hi")
	b.sync(t, Established)
	// The reply acknowledges only "hi". The second send has already
	// reached the server, but delivery to the other device is delayed.
	a.hold = true
	a.clock(epoch + 2)
	second := a.send(t, id, "123")
	b.clock(epoch + 7)
	b.send(t, id, "456")
	a.sync(t, Established)
	v := a.want(t, id, "hi", "123", "456")
	if v[1].LocalID != second.LocalID || v[1].Delivered || !v[0].Delivered {
		t.Fatal("presentation order changed the acknowledgement boundary")
	}
	if err := a.deliver(t.Context(), a.wire[1]); err != nil {
		t.Fatal(err)
	}
	b.sync(t, Established)
	b.want(t, id, "hi", "123", "456")
	a.restart(t)
	local, err := a.local.LocalHistory(t.Context(), id)
	if err != nil || !reflect.DeepEqual(local, v) {
		t.Fatal("offline history changed on restart", err)
	}
}

func TestAmbiguousSendAndReplay(t *testing.T) {
	a, b, id := conversation(t)
	a.failText = true
	if _, err := a.h.Messages(t.Context(), id, Operation{Kind: SendText, Text: "once"}); !errors.Is(err, offline) {
		t.Fatal(err)
	}
	a.restart(t)
	a.failText = false
	if err := a.h.resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(a.wire) != 2 || a.wire[0].GetRandomID() != a.wire[1].GetRandomID() || !bytes.Equal(a.wire[0].GetBytes(), a.wire[1].GetBytes()) {
		t.Fatal("retry changed packet")
	}
	b.sync(t, Established)
	// A repeated slot with a changed outer ID gets past envelope
	// deduplication. Never reinterpret its body or close the chat.
	replay := *a.wire[0].(*tg.EncryptedMessage)
	replay.RandomID++
	if err := a.deliver(t.Context(), &replay); err != nil {
		t.Fatal(err)
	}
	b.sync(t, Established)
	b.want(t, id, "once")
	a.want(t, id, "once")
}

func TestConcurrentGaps(t *testing.T) {
	a, b, id := conversation(t)
	for _, e := range []*endpoint{a, b} {
		e.hold = true
		e.send(t, id, "first")
		e.send(t, id, "second")
		e.send(t, id, "third")
		for _, index := range []int{1, 2} {
			if err := e.deliver(t.Context(), e.wire[index]); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, e := range []*endpoint{a, b} {
		e.sync(t, Established)
		if len(e.wire) != 4 {
			t.Fatal("expected exactly one resend request per gap")
		}
		e.want(t, id, "first", "second", "third")
		e.restart(t)
	}
	for _, e := range []*endpoint{a, b} {
		if err := e.deliver(t.Context(), e.wire[3]); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []*endpoint{a, b} {
		e.sync(t, Established)
		if len(e.wire) != 5 || !bytes.Equal(e.wire[4].GetBytes(), e.wire[0].GetBytes()) {
			t.Fatal("did not immediately resend through opposite gap")
		}
		if err := e.deliver(t.Context(), e.wire[4]); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []*endpoint{a, b} {
		e.sync(t, Established)
		e.want(t, id, "first", "second", "third", "first", "second", "third")
		if len(e.wire) != 5 {
			t.Fatal("duplicate resend")
		}
	}
}

func TestDeletedGap(t *testing.T) {
	a, b, id := conversation(t)
	a.hold = true
	original := a.send(t, id, "forget me")
	a.send(t, id, "keep")
	a.op(t, id, Operation{Kind: Delete, RandomIDs: []int64{original.RandomID}})
	a.restart(t)
	for _, p := range a.wire[1:] {
		if err := a.deliver(t.Context(), p); err != nil {
			t.Fatal(err)
		}
	}
	b.sync(t, Established)
	a.hold = false
	a.sync(t, Established)
	last := a.wire[len(a.wire)-1]
	if _, ok := last.(*tg.EncryptedMessageService); !ok || last.GetRandomID() != original.RandomID || bytes.Equal(last.GetBytes(), a.wire[0].GetBytes()) {
		t.Fatal("undeleted resend")
	}
	b.sync(t, Established)
	b.want(t, id, "keep")
	b.op(t, id, Operation{Kind: ClearHistory})
	a.sync(t, Established)
	a.want(t, id)
	b.want(t, id)
}

func TestOfflineExpiry(t *testing.T) {
	a, b, id := conversation(t)
	a.op(t, id, Operation{Kind: SetTTL, TTL: 10})
	msg := a.send(t, id, "temporary")
	a.op(t, id, Operation{Kind: SetTTL, TTL: 0})
	a.send(t, id, "permanent")
	b.sync(t, Established)
	b.clock(epoch + 500)
	if b.want(t, id, "temporary", "permanent")[0].Expires != 0 {
		t.Fatal("timer started on delivery")
	}
	b.op(t, id, Operation{Kind: MarkRead, MaxDate: epoch})
	a.clock(epoch + 501)
	a.sync(t, Established)
	for _, e := range []*endpoint{a, b} {
		e.clock(epoch - 10)
		v := e.want(t, id, "temporary", "permanent")
		if v[0].Expires != epoch+510 || v[1].Expires != 0 {
			t.Fatal("timer changed retroactively")
		}
		e.restart(t)
		// No connected worker, no cleanup pass. The local reader alone
		// must hide the row whose deadline is already in the past.
		local, err := e.local.LocalHistory(t.Context(), id)
		if err != nil || len(local) != 3 || local[0].Timer == nil || local[1].Timer == nil || local[2].Text != "permanent" {
			t.Fatal("local snapshot after restart", err)
		}
		e.clock(epoch + 510)
		e.want(t, id, "permanent")
	}
	var data []byte
	var service bool
	if err := a.local.db.QueryRow("SELECT service,data FROM secret_outbox WHERE chat=? AND random=?", id, msg.RandomID).Scan(&service, &data); err != nil || !service || bytes.Equal(data, a.wire[1].GetBytes()) {
		t.Fatal("expired resend survived", err)
	}
}

// Inject an authenticated peer layer at a chosen sequence number.
func (e *endpoint) inject(t *testing.T, id int, seq int, msg e2e.DecryptedMessageClass) {
	t.Helper()
	x, err := e.h.load(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer x.erase()
	data, err := encodeLayer(mt.Key(x.Key), x.Initiator, &e2e.DecryptedMessageLayer{RandomBytes: make([]byte, 15), Layer: localLayer, OutSeqNo: seq, InSeqNo: 2 + parity(!x.Initiator), Message: msg})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.deliver(t.Context(), &tg.EncryptedMessageService{ChatID: id, RandomID: msg.GetRandomID(), Date: e.date, Bytes: data}); err != nil {
		t.Fatal(err)
	}
}

func TestMediaAndUnsupportedAction(t *testing.T) {
	a, b, id := conversation(t)
	a.inject(t, id, 3, &e2e.DecryptedMessage{RandomID: 88, Message: "private caption", Media: &e2e.DecryptedMessageMediaGeoPoint{Lat: 1, Long: 1}})
	b.sync(t, Established)
	if v := b.want(t, id, "private caption")[0]; v.UnsupportedMedia || v.Attachment == nil || v.Attachment.Place == nil || v.Attachment.Place.Lat != 1 {
		t.Fatal("missing private location")
	}
	if _, err := b.h.Messages(t.Context(), id, Operation{Kind: OpenContent, RandomID: 88}); !errors.Is(err, ErrOperation) {
		t.Fatal("opened unsupported content")
	}
	a.inject(t, id, 5, &e2e.DecryptedMessageService{RandomID: 89, Action: &e2e.DecryptedMessageActionScreenshotMessages{RandomIDs: []int64{88}}})
	b.sync(t, Established)
	if v := b.op(t, id, Operation{}); len(v) != 2 || v[1].Attachment == nil || !v[1].Attachment.Screenshot {
		t.Fatal("missing screenshot notification")
	}
	a.inject(t, id, 7, &e2e.DecryptedMessageService{RandomID: 90, Action: &e2e.DecryptedMessageActionNotifyLayer{Layer: 1}})
	if err := b.h.Sync(t.Context()); !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
	b.restart(t)
	if _, err := b.h.Messages(t.Context(), id, Operation{Kind: SendText, Text: "blocked"}); !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
	if len(b.wire) != 0 {
		t.Fatal("sent despite incompatible service action")
	}
}

func TestInvalidSequence(t *testing.T) {
	for _, seq := range []int{2, 3 + 2*(maxGap+1)} {
		a, b, id := conversation(t)
		a.inject(t, id, seq, &e2e.DecryptedMessage{RandomID: 98, Message: "invalid"})
		if err := b.h.Sync(t.Context()); !errors.Is(err, ErrExchange) {
			t.Fatal(err)
		}
		b.sync(t, Closed)
	}
}
