// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// breaks makes the database refuse what, "UPDATE ON secret_local" say.
func (e *endpoint) breaks(t *testing.T, name, what string) (mend func()) {
	t.Helper()
	exec := func(q string) {
		if _, err := e.local.db.ExecContext(context.Background(), q); err != nil {
			t.Error(err)
		}
	}
	exec("CREATE TEMP TRIGGER " + name + " BEFORE " + what + " BEGIN SELECT RAISE(ABORT,'broken'); END")
	return func() { exec("DROP TRIGGER " + name) }
}

// serve runs the account's side of e as the client does.
func (e *endpoint) serve(t *testing.T, api ExchangeAPI) {
	t.Helper()
	c := NewController()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		defer crash.Recover("test private queue", func(p *crash.Panic) { done <- p })
		done <- c.Run(ctx, api, e.local, func() {})
	}()
	t.Cleanup(func() { cancel(); <-done })
	// The list comes with what went wrong in any of the chats.
	if chats, err := c.Do(ctx, Request{Action: List}); chats == nil {
		t.Fatal(err)
	}
}

func retryQuickly(t *testing.T) {
	first, last := firstRetry, lastRetry
	firstRetry, lastRetry = 5*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { firstRetry, lastRetry = first, last })
}

// What a message does without fails alone: the draft, the renewal of the key,
// the removal of what is overdue, how far an upload has come.
func TestOptionalWritesFail(t *testing.T) {
	ctx := t.Context()
	a, b, id := conversation(t)
	api := &testFileAPI{endpoint: a, parts: map[int64][]byte{}, files: map[int64]*tg.EncryptedFile{}}
	a.h.api = api
	a.send(t, id, "overdue")
	b.sync(t, Established)
	if err := a.local.SaveDraft(ctx, id, &model.Draft{Text: "text"}); err != nil {
		t.Fatal(err)
	}
	x := a.snapshot(t, id)
	x.Stream.Sent = 100
	if err := a.h.save(ctx, &x, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := a.local.db.ExecContext(ctx, "UPDATE secret_messages SET expires=1"); err != nil {
		t.Fatal(err)
	}
	a.breaks(t, "draft", "UPDATE ON secret_local")
	mend := a.breaks(t, "renewal", "INSERT ON secret_outbox WHEN NEW.service")
	a.breaks(t, "expiry", "DELETE ON secret_messages")
	a.breaks(t, "progress", "INSERT ON secret_uploads")
	a.breaks(t, "location", "UPDATE ON secret_media")

	a.send(t, id, "text")
	file := Upload{Attachment: Attachment{Kind: model.MessageFile, Media: &model.MessageMedia{FileName: "a.txt", Size: 3}}, Data: []byte("abc")}
	if v := a.op(t, id, Operation{Kind: SendFiles, Files: []Upload{file}}); len(v) != 2 || v[1].Date == 0 {
		t.Fatal("the file is not sent, or what is overdue is shown", len(v))
	}
	if s := a.snapshot(t, id).Stream; s.Renewal != nil {
		t.Fatal("a renewal nobody was told of")
	}
	b.sync(t, Established)
	b.want(t, id, "overdue", "text", "")
	// The renewal that failed is begun with the next message.
	mend()
	a.send(t, id, "after")
	for range 4 {
		b.sync(t, Established)
		a.sync(t, Established)
	}
	if s := a.snapshot(t, id).Stream; s.Renewal != nil || s.Sent >= 100 {
		t.Fatal("the key is not renewed", s.Sent)
	}
	b.want(t, id, "overdue", "text", "", "after")
}

// A failure that passes is not seen: the message is written again, with the
// key of its file.
func TestWriteAgain(t *testing.T) {
	a, b, id := conversation(t)
	api := &testFileAPI{endpoint: a, parts: map[int64][]byte{}, files: map[int64]*tg.EncryptedFile{}}
	a.h.api = api
	mend := a.breaks(t, "queue", "INSERT ON secret_outbox")
	time.AfterFunc(30*time.Millisecond, mend)
	file := Upload{Attachment: Attachment{Kind: model.MessageFile, Media: &model.MessageMedia{FileName: "a.txt", Size: 3}}, Data: []byte("abc")}
	a.op(t, id, Operation{Kind: SendFiles, Files: []Upload{file}})
	b.sync(t, Established)
	v := b.want(t, id, "")[0]
	got, err := b.local.Media(t.Context(), id, v.LocalID, v.Attachment.Media.ID, func(context.Context, int, tg.InputFileLocationClass, int64) ([]byte, error) {
		for _, data := range api.parts {
			return data, nil
		}
		return nil, ErrOperation
	})
	if err != nil || !bytes.Equal(got, []byte("abc")) {
		t.Fatal("the file does not open", err)
	}
	if bytes.Equal(a.location(t, id).Key, make([]byte, 32)) {
		t.Fatal("the file went under an empty key")
	}
}

func (e *endpoint) location(t *testing.T, id int) (r fileRef) {
	t.Helper()
	var b []byte
	if err := e.local.db.QueryRowContext(t.Context(), "SELECT location FROM secret_media WHERE chat=?", id).Scan(&b); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// The queue and what has arrived go on by themselves once the database
// works, with no other message to wake them, and the connection lives on.
func TestQueueAfterFault(t *testing.T) {
	retryQuickly(t)
	ctx := t.Context()
	a, b, id := conversationAt(t, int(time.Now().Unix()))
	a.serve(t, a)
	b.serve(t, b)
	texts := func(e *endpoint) (n int) {
		v, err := e.local.LocalHistory(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range v {
			if m.Date != 0 {
				n++
			}
		}
		return n
	}
	// It is queued, then cannot be marked as sent.
	sent := a.breaks(t, "sent", "UPDATE OF pending ON secret_outbox WHEN NEW.pending=0")
	received := b.breaks(t, "received", "INSERT ON secret_consumed")
	if _, err := a.local.Perform(ctx, id, Operation{Kind: SendText, Text: "once"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the failure", func() bool { _, stuck := a.local.stuck.Load(id); return stuck })
	if texts(a) != 0 || texts(b) != 0 {
		t.Fatal("taken in without being written")
	}
	sent()
	eventually(t, "the message to be sent", func() bool { return texts(a) == 1 })
	received()
	eventually(t, "the message to come", func() bool { return texts(b) == 1 })
}

// A row nobody can read costs what it held, not the other messages and chats.
func TestUnreadableRows(t *testing.T) {
	ctx := t.Context()
	a, b, id := conversationAt(t, int(time.Now().Unix()))
	for _, text := range []string{"one", "two", "three"} {
		b.send(t, id, text)
	}
	b.op(t, id, Operation{Kind: SendFiles, Files: []Upload{{Attachment: Attachment{Place: &model.Place{Lat: 1, Long: 2}}}}})
	a.sync(t, Established)
	for _, q := range []string{
		"INSERT INTO secret_exchanges(chat,payload) VALUES(7,x'')",
		"UPDATE secret_messages SET payload=x'' WHERE random=(SELECT random FROM secret_messages WHERE outgoing=0 ORDER BY seq LIMIT 1 OFFSET 1)",
		"UPDATE secret_messages SET ttl=10",
		"UPDATE secret_media SET metadata=x'', location=x'00'",
		"INSERT INTO secret_local(chat,draft) VALUES(" + strconv.Itoa(id) + ",x'7b')",
	} {
		if _, err := a.local.db.ExecContext(ctx, q); err != nil {
			t.Fatal(q, err)
		}
	}
	if v := a.want(t, id, "one", "", "three", ""); !v[1].UnsupportedMedia || !v[3].UnsupportedMedia {
		t.Fatal("no placeholder for what cannot be read")
	}
	if d, err := a.local.Draft(ctx, id); d != nil || err != nil {
		t.Fatal("draft", err)
	}
	a.op(t, id, Operation{Kind: MarkRead, MaxDate: a.date})
	if chats, _ := a.h.Chats(ctx); len(chats) != 1 || chats[0].ID != id {
		t.Fatal("one chat hides the others", len(chats))
	}
	a.serve(t, a)
	if _, err := a.local.Perform(ctx, id, Operation{Kind: SendText, Text: "answer"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the answer to be sent", func() bool {
		v, err := a.local.LocalHistory(ctx, id)
		return err == nil && len(v) > 0 && v[len(v)-1].Text == "answer" && v[len(v)-1].Date != 0
	})
}
