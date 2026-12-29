// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"bytes"
	"testing"

	"github.com/gotd/td/bin"
	mt "github.com/gotd/td/crypto"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tg/e2e"

	"komarugram/internal/messenger/model"
)

// Two endpoints of this package agree with each other by construction.
// These tests write the packets as Telegram for Android does where it
// departs from the published schema or from the order we send in.

// raw delivers a message as bytes, under a key and an acknowledgement of
// the test's choice.
func (e *endpoint) raw(t *testing.T, id int, key []byte, in, out int, random int64, msg []byte) {
	t.Helper()
	x := e.snapshot(t, id)
	var b bin.Buffer
	b.PutInt(0)
	b.PutID(e2e.DecryptedMessageLayerTypeID)
	b.PutBytes(make([]byte, 15))
	b.PutInt(localLayer)
	b.PutInt(in)
	b.PutInt(out)
	b.Put(msg)
	data := b.Buf
	n := len(data) - 4
	data[0], data[1], data[2] = byte(n), byte(n>>8), byte(n>>16)
	data = append(data, make([]byte, 32+(-len(data)&15))...)
	packet := seal(mt.Key(key), x.Initiator, data)
	if err := e.deliver(t.Context(), &tg.EncryptedMessage{ChatID: id, RandomID: random, Date: e.date, Bytes: packet, File: &tg.EncryptedFileEmpty{}}); err != nil {
		t.Fatal(err)
	}
}

func encoded(t *testing.T, msg bin.Encoder) []byte {
	t.Helper()
	var b bin.Buffer
	if err := msg.Encode(&b); err != nil {
		t.Fatal(err)
	}
	return b.Buf
}

// textWith is decryptedMessage with the bytes of its one entity.
func textWith(random int64, text string, entity func(*bin.Buffer)) []byte {
	var b bin.Buffer
	b.PutID(e2e.DecryptedMessageTypeID)
	b.PutInt(1 << 7)
	b.PutLong(random)
	b.PutInt(0)
	b.PutString(text)
	b.PutVectorHeader(1)
	entity(&b)
	return b.Buf
}

func TestNewerEntitiesFromAndroid(t *testing.T) {
	a, b, id := conversation(t)
	key := a.snapshot(t, id).Key
	seq := 3
	send := func(random int64, msg []byte) {
		a.raw(t, id, key, 2, seq, random, msg)
		seq += 2
		b.sync(t, Established)
	}
	// Android writes the constructors of its cloud layer as they are.
	send(1, textWith(1, "a quote", func(b *bin.Buffer) {
		for _, v := range []uint32{0xf1ccaaac, 0, 2, 5} {
			b.PutUint32(v)
		}
	}))
	send(2, textWith(2, "an address", func(b *bin.Buffer) {
		for _, v := range []uint32{0xfdabbfcd, 3, 7} {
			b.PutUint32(v)
		}
	}))
	// One nobody knows yet: its text is still there.
	send(3, textWith(3, "tomorrow's entity", func(b *bin.Buffer) { b.PutUint32(0x01020304) }))
	// A whole message, and an action, of the future take their slots.
	send(4, []byte{4, 3, 2, 1})
	var action bin.Buffer
	action.PutID(e2e.DecryptedMessageServiceTypeID)
	action.PutLong(5)
	action.PutUint32(0x01020304)
	send(5, action.Buf)
	send(6, encoded(t, &e2e.DecryptedMessage{RandomID: 6, Message: "after"}))
	v := b.want(t, id, "a quote", "an address", "tomorrow's entity", "", "after")
	if len(v[0].Entities) != 1 || v[0].Entities[0].Kind != model.EntityQuote || v[0].Entities[0].Offset != 2 || v[0].Entities[0].Length != 5 {
		t.Fatal("the quote lost its formatting", v[0].Entities)
	}
	if !v[3].UnsupportedMedia {
		t.Fatal("no placeholder for the unknown message")
	}
	b.send(t, id, "the chat goes on")
}

// The mark of stickers on a document is of the cloud, but comes along with
// the attributes Android copies.
func TestDocumentWithStickerMark(t *testing.T) {
	ref, body, err := sealFile([]byte("a file"))
	if err != nil {
		t.Fatal(err)
	}
	var m bin.Buffer
	m.PutID(e2e.DecryptedMessageTypeID)
	m.PutInt(1 << 9)
	m.PutLong(1)
	m.PutInt(0)
	m.PutString("caption")
	m.PutID(e2e.DecryptedMessageMediaDocumentTypeID)
	m.PutBytes(nil)
	m.PutInt(0)
	m.PutInt(0)
	m.PutString("text/plain")
	m.PutLong(6)
	m.PutBytes(ref.Key)
	m.PutBytes(ref.IV)
	m.PutVectorHeader(2)
	m.PutUint32(0x9801d2f7)
	if err := (&e2e.DocumentAttributeFilename{FileName: "note.txt"}).Encode(&m); err != nil {
		t.Fatal(err)
	}
	m.PutString("")
	msg, err := openRaw(m.Buf, 1)
	if err != nil {
		t.Fatal(err)
	}
	file := &tg.EncryptedFile{ID: 9, DCID: 2, Size: int64(len(body)), KeyFingerprint: ref.fingerprint()}
	view, _, _, ok := incomingAttachment(buffered{File: file}, msg.(*e2e.DecryptedMessage).Media)
	if !ok || view.Kind != model.MessageFile || view.Media.FileName != "note.txt" || view.Media.Size != 6 {
		t.Fatal("the document did not survive its mark", view.Media)
	}
}

// Android commits a new key and goes on under the old one until a packet
// under the new one reaches it (SecretChatHelper.processDecryptedObject).
func TestOldKeyAfterCommit(t *testing.T) {
	a, b, id := conversation(t)
	old := a.snapshot(t, id).Key
	x := a.snapshot(t, id)
	o, err := (&mutation{exchange: &x}).proposal()
	if err != nil {
		t.Fatal(err)
	}
	const exchangeID = 77
	a.raw(t, id, old, 2, 3, 1, encoded(t, &e2e.DecryptedMessageService{RandomID: 1, Action: &e2e.DecryptedMessageActionRequestKey{ExchangeID: exchangeID, GA: o.Public}}))
	b.sync(t, Established)
	candidate := b.snapshot(t, id).Stream.Renewal.Candidate
	a.raw(t, id, old, 4, 5, 2, encoded(t, &e2e.DecryptedMessageService{RandomID: 2, Action: &e2e.DecryptedMessageActionCommitKey{ExchangeID: exchangeID, KeyFingerprint: fingerprint(mt.Key(candidate))}}))
	b.sync(t, Established)
	b.restart(t)
	for i, text := range []string{"typed", "before", "the answer"} {
		random := int64(10 + i)
		a.raw(t, id, old, 4, 7+2*i, random, encoded(t, &e2e.DecryptedMessage{RandomID: random, Message: text}))
	}
	b.sync(t, Established)
	b.want(t, id, "typed", "before", "the answer")
	if !bytes.Equal(b.snapshot(t, id).Key, candidate) {
		t.Fatal("still sending under the old key")
	}
	// The first packet under the new key retires the old one.
	a.raw(t, id, candidate, 6, 13, 20, encoded(t, &e2e.DecryptedMessage{RandomID: 20, Message: "renewed"}))
	b.sync(t, Established)
	b.want(t, id, "typed", "before", "the answer", "renewed")
	if s := b.snapshot(t, id).Stream; s.Previous != nil || s.Renewal != nil {
		t.Fatal("the old key outlived the switch")
	}
	if len(b.wire) != 2 {
		t.Fatal("expected one acceptance and one confirmation, sent", len(b.wire))
	}
}

// Slots whose messages Android deleted come back as deletions numbered
// in_seq_no = out_seq_no + 1, whatever it had received by then.
func TestResentDeletionFromAndroid(t *testing.T) {
	a, b, id := conversation(t)
	key := a.snapshot(t, id).Key
	b.send(t, id, "unacknowledged")
	a.raw(t, id, key, 2, 41, 1, encoded(t, &e2e.DecryptedMessage{RandomID: 1, Message: "after the gap"}))
	b.sync(t, Established)
	for out := 3; out < 41; out += 2 {
		random := int64(100 + out)
		a.raw(t, id, key, out+1, out, random, encoded(t, &e2e.DecryptedMessageService{RandomID: random, Action: &e2e.DecryptedMessageActionDeleteMessages{RandomIDs: []int64{random}}}))
	}
	b.sync(t, Established)
	v := b.want(t, id, "after the gap", "unacknowledged")
	if v[1].Delivered {
		t.Fatal("a placeholder acknowledged our message")
	}
}

func TestLongGap(t *testing.T) {
	a, b, id := conversation(t)
	key := a.snapshot(t, id).Key
	// A week offline can leave out more than a screen of messages.
	a.raw(t, id, key, 2, 3+2*300, 1, encoded(t, &e2e.DecryptedMessage{RandomID: 1, Message: "latest"}))
	b.sync(t, Established)
	if len(b.wire) != 1 {
		t.Fatal("the gap was not asked for")
	}
	for n := range 300 {
		random := int64(100 + n)
		a.raw(t, id, key, 2, 3+2*n, random, encoded(t, &e2e.DecryptedMessageService{RandomID: random, Action: &e2e.DecryptedMessageActionNoop{}}))
	}
	b.sync(t, Established)
	b.want(t, id, "latest")
}

// Android keeps what was said unless the other side asked to delete it.
func TestHistoryAfterPeerCloses(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		a, b, id := conversation(t)
		a.send(t, id, "kept")
		b.sync(t, Established)
		if err := b.push(t.Context(), &tg.EncryptedChatDiscarded{ID: id, HistoryDeleted: deleted}); err != nil {
			t.Fatal(err)
		}
		c := b.sync(t, Closed)
		x := b.snapshot(t, id)
		if x.Key != nil || c.Kept == deleted {
			t.Fatal("key or mark after the chat closed", c.Kept)
		}
		b.restart(t)
		v, err := b.local.LocalHistory(t.Context(), id)
		if deleted {
			if len(v) != 0 {
				t.Fatal("history outlived its deletion")
			}
			continue
		}
		if err != nil || len(v) != 1 || v[0].Text != "kept" {
			t.Fatal("history went with the chat", err)
		}
		if _, err := b.h.Messages(t.Context(), id, Operation{Kind: SendText, Text: "late"}); err == nil {
			t.Fatal("sent into a closed chat")
		}
		// Removing it is the user's, and does not reach the server.
		if err := b.h.Discard(t.Context(), id); err != nil || b.discards != 0 {
			t.Fatal(err, b.discards)
		}
		if v, err := b.local.LocalHistory(t.Context(), id); err == nil && len(v) != 0 {
			t.Fatal("history outlived its removal")
		}
		chats, err := b.h.Chats(t.Context())
		if err != nil || len(chats) != 0 {
			t.Fatal("removed chat still listed", err)
		}
		if ok, err := b.local.CanRetire(t.Context()); err != nil || !ok {
			t.Fatal("removed chat blocks the storage", err)
		}
	}
}

// The last words and the closing can come together, after a time offline.
func TestLastWordsBeforeClosing(t *testing.T) {
	a, b, id := conversation(t)
	a.send(t, id, "goodbye")
	if err := a.h.Discard(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	b.sync(t, Closed)
	if v, err := b.local.LocalHistory(t.Context(), id); err != nil || len(v) != 1 || v[0].Text != "goodbye" {
		t.Fatal("the last message went with the chat", len(v), err)
	}
}
