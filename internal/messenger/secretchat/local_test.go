// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"context"
	"testing"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func TestTimerEvents(t *testing.T) {
	a, b, id := conversation(t)
	a.op(t, id, Operation{Kind: SetTTL, TTL: 13})
	if c := b.sync(t, Established); c.Unread != 0 || c.TTL != 13 {
		t.Fatal("timer counted as unread or not applied")
	}
	b.clock(epoch + 1)
	b.op(t, id, Operation{Kind: SetTTL})
	a.sync(t, Established)
	for _, e := range []*endpoint{a, b} {
		e.restart(t)
		rows := e.op(t, id, Operation{})
		if len(rows) != 2 {
			t.Fatal("missing service events", len(rows))
		}
		for j, want := range []int{13, 0} {
			v := rows[j]
			if v.Timer == nil || *v.Timer != want || v.Outgoing != ((e == a) == (j == 0)) || v.Date != epoch+j || v.TTL != 0 || !v.Read {
				t.Fatal("wrong timer event", j)
			}
		}
	}
	a.op(t, id, Operation{Kind: ClearHistory})
	b.sync(t, Established)
	for _, e := range []*endpoint{a, b} {
		if len(e.op(t, id, Operation{})) != 0 {
			t.Fatal("cleared timer event still visible")
		}
	}
}

type silentAPI struct {
	*testFileAPI
	text, file bool
}

func (s *silentAPI) MessagesSendEncrypted(ctx context.Context, r *tg.MessagesSendEncryptedRequest) (tg.MessagesSentEncryptedMessageClass, error) {
	s.text = r.Silent
	return s.endpoint.MessagesSendEncrypted(ctx, r)
}
func (s *silentAPI) MessagesSendEncryptedFile(ctx context.Context, r *tg.MessagesSendEncryptedFileRequest) (tg.MessagesSentEncryptedMessageClass, error) {
	s.file = r.Silent
	return s.testFileAPI.MessagesSendEncryptedFile(ctx, r)
}

func TestOfflineQueueDraftAndPin(t *testing.T) {
	ctx := t.Context()
	a, b, id := conversationAt(t, int(time.Now().Unix()))
	b.send(t, id, "target")
	a.sync(t, Established)
	target := a.want(t, id, "target")[0]
	d := &model.Draft{Text: "answer", ReplyTo: model.MessageID(target.LocalID), Entities: []model.Entity{{Kind: model.EntityBold, Length: 6}}}
	if err := a.local.SaveDraft(ctx, id, d); err != nil {
		t.Fatal(err)
	}
	if err := a.local.SetPinned(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	a.restart(t)
	if v, err := a.local.Draft(ctx, id); err != nil || !v.Equal(d) {
		t.Fatal("draft after restart", err)
	}
	if chats, err := a.h.Chats(ctx); err != nil || len(chats) != 1 || !chats[0].Pinned {
		t.Fatal("missing pin", err)
	}
	if _, err := a.local.Perform(ctx, id, Operation{Kind: SendText, Silent: true, Text: d.Text, Entities: d.Entities, ReplyTo: target.LocalID}); err != nil {
		t.Fatal(err)
	}
	if v, err := a.local.Draft(ctx, id); err != nil || v != nil {
		t.Fatal("draft survived enqueue", err)
	}
	file := Upload{Attachment: Attachment{Kind: model.MessageFile, Media: &model.MessageMedia{FileName: "file.txt", MIMEType: "text/plain", Size: 3}}, Data: []byte("abc")}
	if _, err := a.local.Perform(ctx, id, Operation{Kind: SendFiles, Silent: true, Files: []Upload{file}}); err != nil {
		t.Fatal(err)
	}
	queued := a.want(t, id, "target", "answer", "")
	if queued[1].Date != 0 || queued[2].Date != 0 || len(a.wire) != 0 {
		t.Fatal("send before reconnect")
	}
	a.restart(t)
	api := &silentAPI{testFileAPI: &testFileAPI{endpoint: a, parts: map[int64][]byte{}, files: map[int64]*tg.EncryptedFile{}}}
	a.h.api = api
	if err := a.h.resume(ctx); err != nil {
		t.Fatal(err)
	}
	if !api.text || !api.file {
		t.Fatal("missing silent RPC flags")
	}
	var notices int
	b.h.notice = func(chat, date int, silent bool) {
		if chat != id || date != a.date || !silent {
			t.Fatal("wrong notice")
		}
		notices++
	}
	if b.sync(t, Established).Pinned {
		t.Fatal("remote pin")
	}
	got := b.want(t, id, "target", "answer", "")
	if got[1].ReplyTo != got[0].LocalID || got[1].RandomID != queued[1].RandomID || got[2].RandomID != queued[2].RandomID || got[2].Attachment == nil || len(got[1].Entities) != 1 {
		t.Fatal("replayed message changed")
	}
	if err := a.h.resume(ctx); err != nil {
		t.Fatal(err)
	}
	b.sync(t, Established)
	if notices != 2 || len(a.wire) != 2 {
		t.Fatal("duplicate send or missing notice", notices, len(a.wire))
	}
	if err := a.local.SetPinned(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	if err := a.local.SaveDraft(ctx, id, d); err != nil {
		t.Fatal(err)
	}
	if err := a.h.Discard(ctx, id); err != nil {
		t.Fatal(err)
	}
	if v, err := a.local.Draft(ctx, id); err != nil || v != nil {
		t.Fatal("closed chat kept draft", err)
	}
	if err := a.local.SaveDraft(ctx, id, d); err == nil {
		t.Fatal("late editor revived draft")
	}
}

// A draft typed and erased is kept as nothing, which is no JSON to look
// into: files without a caption could not be sent after it.
func TestSendAfterErasedDraft(t *testing.T) {
	ctx := t.Context()
	a, _, id := conversationAt(t, int(time.Now().Unix()))
	photo := func() Operation {
		return Operation{Kind: SendFiles, Files: []Upload{{Attachment: Attachment{Kind: model.MessagePhoto, Media: &model.MessageMedia{FileName: "photo.jpg", MIMEType: "image/jpeg", Size: 3}}, Data: []byte("abc")}}}
	}
	for _, d := range []*model.Draft{{Text: "typed"}, nil} {
		if err := a.local.SaveDraft(ctx, id, d); err != nil {
			t.Fatal(err)
		}
	}
	var kept bool
	if err := a.local.db.QueryRowContext(ctx, "SELECT draft IS NOT NULL FROM secret_local WHERE chat=?", id).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if kept {
		t.Error("an erased draft is kept")
	}
	if _, err := a.local.Perform(ctx, id, photo()); err != nil {
		t.Error("after an erased draft:", err)
	}
	// What builds of before have left in the database.
	if _, err := a.local.db.ExecContext(ctx, "UPDATE secret_local SET draft=x'' WHERE chat=?", id); err != nil {
		t.Fatal(err)
	}
	if _, err := a.local.Perform(ctx, id, photo()); err != nil {
		t.Error("after an empty draft of an older build:", err)
	}
}
