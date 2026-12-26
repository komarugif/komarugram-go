// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

func TestJournalPages(t *testing.T) {
	c := keepCache(t)
	ctx := context.Background()
	now := time.Unix(2000000, 0)
	var events []model.JournalEvent
	for i := range 153 {
		events = append(events, model.JournalEvent{At: now, ChatID: int64(1 + i%2), Kind: model.JournalChatNew})
	}
	m := msg(1, 1, "mention")
	e := model.JournalEvent{At: now, ChatID: 1, Kind: model.JournalMention, Message: &m}
	if err := c.SaveJournal(ctx, append(events, e, e)); err != nil {
		t.Fatal(err)
	}
	if err := c.ForgetChat(ctx, 1, 1); err != nil {
		t.Fatal(err)
	}
	page, err := c.Journal(ctx, model.JournalQuery{})
	if err != nil || len(page) != 100 {
		t.Fatal(len(page), err)
	}
	more, err := c.Journal(ctx, model.JournalQuery{Before: page[99].Cursor()})
	if err != nil || len(more) != 54 || more[0].ID >= page[99].ID {
		t.Fatal(len(more), err)
	}
	one, err := c.Journal(ctx, model.JournalQuery{ChatID: 1, Kinds: []model.JournalKind{model.JournalMention, model.JournalChatNew}})
	if err != nil || len(one) != 78 || one[0].Message.Text != "mention" {
		t.Fatal(len(one), err)
	}
}

func TestJournalExpires(t *testing.T) {
	c := keepCache(t)
	ctx := context.Background()
	now := time.Unix(2000000, 0)
	old := now.Add(-36 * time.Hour)
	if err := c.SaveJournal(ctx, []model.JournalEvent{{Kind: model.JournalOnline, At: old, Until: now}, {Kind: model.JournalChatNew, At: old}}); err != nil {
		t.Fatal(err)
	}
	m := msg(1, 1, "old")
	m.Kind = model.MessagePhoto
	m.Media = &model.MessageMedia{ID: "photo/55"}
	e := model.AdminEvent{ID: 1, ChatID: 1, At: old, Kind: model.AdminDelete, Before: &m}
	if err := c.SaveAdminLog(ctx, []model.AdminEvent{e, e}); err != nil {
		t.Fatal(err)
	}
	if err := c.ForgetChat(ctx, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := c.TrimJournal(ctx, now, 1); err != nil {
		t.Fatal(err)
	}
	all, err := c.Journal(ctx, model.JournalQuery{})
	if err != nil || len(all) != 1 || all[0].Kind != model.JournalOnline {
		t.Fatal(all, err)
	}
	log, err := c.AdminLog(ctx, model.AdminQuery{ChatID: 1})
	if err != nil || len(log) != 1 || !c.ProtectedMedia(m.Media.ID) {
		t.Fatal(log, err)
	}
	if err = c.TrimJournal(ctx, now.Add(24*time.Hour), 1); err != nil {
		t.Fatal(err)
	}
	log, err = c.AdminLog(ctx, model.AdminQuery{ChatID: 1})
	if err != nil || len(log) != 0 || c.ProtectedMedia(m.Media.ID) {
		t.Fatal(log, err)
	}
}

func TestJournalEditsLegacy(t *testing.T) {
	c := keepCache(t)
	ctx := context.Background()
	m := msg(1, 1, "old")
	for i, v := range []string{"old", "middle", "new"} {
		m.Text = v
		if i > 0 {
			m.EditedAt = time.Unix(int64(100+10*i), 0)
		}
		if err := c.SaveMessages(ctx, []model.Message{m}); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		page, err := c.Journal(ctx, model.JournalQuery{ChatID: 1, Edits: true})
		if err != nil || len(page) != 2 || page[0].At.Unix() != 120 || page[1].At.Unix() != 110 || page[1].Message.Text != "middle" || page[0].Message.Text != "new" {
			t.Fatal(page, err)
		}
		if _, err = c.db.Exec("UPDATE edits SET replaced=0"); err != nil {
			t.Fatal(err)
		}
	}
}
