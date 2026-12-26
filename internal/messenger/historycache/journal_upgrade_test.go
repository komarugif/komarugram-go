// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

// Reopen a cache with exactly the schema an older client left behind.
func TestJournalUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history")
	c, err := Open(path, "a", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.db.Exec(`DROP TABLE journal; DROP TABLE admin_log; DROP INDEX edits_replaced; ALTER TABLE edits DROP COLUMN replaced;`)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Close(); err != nil {
		t.Fatal(err)
	}
	c, err = Open(path, "a", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err = c.Journal(context.Background(), model.JournalQuery{ChatID: 1, Edits: true}); err != nil {
		t.Fatal(err)
	}
}

func TestJournalAlbum(t *testing.T) {
	c := keepCache(t)
	ctx := context.Background()
	a, b := msg(1, 1, "first"), msg(1, 2, "second")
	a.GroupedID, b.GroupedID = 123, 123
	a.Media, b.Media = &model.MessageMedia{ID: "photo/1"}, &model.MessageMedia{ID: "photo/2"}
	if err := c.SaveMessages(ctx, []model.Message{a, b}); err != nil {
		t.Fatal(err)
	}
	b.Text, b.EditedAt = "changed", time.Unix(500, 0)
	if err := c.SaveMessages(ctx, []model.Message{b}); err != nil {
		t.Fatal(err)
	}
	page, err := c.Journal(ctx, model.JournalQuery{ChatID: 1, Edits: true})
	if err != nil || len(page) != 1 {
		t.Fatal(err, len(page))
	}
	old, next := page[0].Before.Attachments, page[0].Message.Attachments
	if len(old) != 2 || len(next) != 2 || old[1].Text != "second" || next[1].Text != "changed" {
		t.Fatal(old, next)
	}
}
