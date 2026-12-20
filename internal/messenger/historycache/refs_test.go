// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"fmt"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

// waitRefs waits for the backfill of the references of c: nothing is
// evicted before it is done.
func waitRefs(t *testing.T, c *Cache) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !c.refs.ready.Load() {
		if time.Now().After(deadline) {
			t.Fatal("the references were not backfilled")
		}
		time.Sleep(time.Millisecond)
	}
}

// withMedia is message id of chat carrying the photo of key.
func withMedia(chat int64, id int, text, key string) model.Message {
	m := msg(chat, id, text)
	m.Kind, m.Media = model.MessagePhoto, &model.MessageMedia{ID: key + "/", Variants: []model.MessageMedia{{ID: key + "/s"}}}
	return m
}

// The media of a message Telegram deleted that the cache keeps, and of
// an earlier version of an edited one, outlive the budgets of the table
// and of the files: no download brings them back. The others go.
func TestProtectedMediaStay(t *testing.T) {
	ctx := context.Background()
	c := keepCache(t)
	edited := withMedia(1, 7, "before", "photo/70")
	if err := c.SaveMessages(ctx, []model.Message{withMedia(1, 5, "deleted", "photo/50"), withMedia(1, 6, "ordinary", "photo/60"), edited}); err != nil {
		t.Fatal(err)
	}
	after := withMedia(1, 7, "after", "photo/71")
	after.EditedAt = time.Unix(200, 0)
	if err := c.SaveMessages(ctx, []model.Message{after}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.MarkDeleted(ctx, 1, []int{5}, nil); err != nil {
		t.Fatal(err)
	}
	waitRefs(t, c)
	for _, key := range []string{"photo/50/s", "photo/70/"} {
		if !c.ProtectedMedia(key) {
			t.Fatalf("%s is not protected", key)
		}
	}
	if c.ProtectedMedia("photo/60/") || c.ProtectedMedia("photo/71/") {
		t.Fatal("the media of messages Telegram has are protected")
	}
	small, large := randomMedia(1000, 1), randomMedia(2*MediaChunk, 2)
	for _, object := range []string{"photo/50", "photo/60", "photo/70"} {
		if err := c.SaveMedia(ctx, object+"/s", small); err != nil {
			t.Fatal(err)
		}
		if err := c.SaveMedia(ctx, object+"/", large); err != nil {
			t.Fatal(err)
		}
	}
	files, err := c.files()
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.mediaBudget = 1500
	c.mu.Unlock()
	files.mu.Lock()
	files.budget = 3 * MediaChunk
	files.mu.Unlock()
	// Media written after them push them out, but for the protected.
	for i := range 4 {
		if err := c.SaveMedia(ctx, fmt.Sprintf("photo/%d/s", 80+i), small); err != nil {
			t.Fatal(err)
		}
		if err := c.SaveMedia(ctx, fmt.Sprintf("photo/%d/", 80+i), large); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"photo/50/s", "photo/50/", "photo/70/s", "photo/70/"} {
		if b, err := c.Media(ctx, key); err != nil || len(b) == 0 {
			t.Fatalf("protected %s was evicted: %v", key, err)
		}
	}
	for _, key := range []string{"photo/60/s", "photo/60/"} {
		if b, _ := c.Media(ctx, key); len(b) != 0 {
			t.Fatalf("%s outlived the budget", key)
		}
	}
}

// A message's references follow it: replaced when it changes, gone when
// it is deleted for good, and none for a chat's message never cached.
func TestMediaRefsFollowMessages(t *testing.T) {
	ctx := context.Background()
	c := keepCache(t)
	c.SetKeep(false, false)
	refsOf := func(chat int64, id int) []string {
		t.Helper()
		rows, err := c.db.Query(`SELECT object FROM media_refs WHERE chat=? AND message=? ORDER BY object`, chat, id)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var o string
			rows.Scan(&o)
			out = append(out, o)
		}
		return out
	}
	if err := c.SaveMessages(ctx, []model.Message{withMedia(1, 5, "a", "photo/50"), withMedia(-1000000000001, 5, "channel", "photo/51")}); err != nil {
		t.Fatal(err)
	}
	if got := refsOf(1, 5); len(got) != 1 || got[0] != "photo/50" {
		t.Fatalf("references %v", got)
	}
	if err := c.SaveMessages(ctx, []model.Message{withMedia(1, 5, "a", "photo/52")}); err != nil {
		t.Fatal(err)
	}
	if got := refsOf(1, 5); len(got) != 1 || got[0] != "photo/52" {
		t.Fatalf("references after a change %v", got)
	}
	// Ids of chats but channels are the account's: deleting 5 of chat 0
	// leaves the channel's 5.
	if err := c.Delete(ctx, 0, []int{5}); err != nil {
		t.Fatal(err)
	}
	if got := refsOf(1, 5); len(got) != 0 {
		t.Fatalf("a deleted message kept references %v", got)
	}
	if got := refsOf(-1000000000001, 5); len(got) != 1 {
		t.Fatalf("the channel's message lost its references: %v", got)
	}
	// A late page does not bring a deleted message, nor its references, back.
	if err := c.SaveMessages(ctx, []model.Message{withMedia(1, 5, "a", "photo/52")}); err != nil {
		t.Fatal(err)
	}
	if got := refsOf(1, 5); len(got) != 0 {
		t.Fatalf("a late page referenced %v", got)
	}
	if _, _, err := c.Reconcile(ctx, -1000000000001, 1, 10, []int{}); err != nil {
		t.Fatal(err)
	}
	if got := refsOf(-1000000000001, 5); len(got) != 0 {
		t.Fatalf("a message a page lacked kept references %v", got)
	}
}

// A cache made before media_refs gets them in the background, the kept
// deleted messages and the edits protected, and evicts nothing meanwhile.
func TestMediaRefsBackfill(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	c := openProtected(t, dir, nil)
	c.SetKeep(true, true)
	waitRefs(t, c)
	if err := c.SaveMessages(ctx, []model.Message{withMedia(1, 5, "kept", "photo/50"), withMedia(1, 6, "x", "photo/60"), withMedia(1, 7, "before", "photo/70")}); err != nil {
		t.Fatal(err)
	}
	after := withMedia(1, 7, "after", "photo/71")
	after.EditedAt = time.Unix(200, 0)
	if err := c.SaveMessages(ctx, []model.Message{after}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.MarkDeleted(ctx, 1, []int{5}, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.SaveMedia(ctx, "avatar/3/4", []byte("face")); err != nil {
		t.Fatal(err)
	}
	// As a cache of before: no references, no objects.
	for _, q := range []string{`DELETE FROM media_refs`, `UPDATE media SET object=NULL, kind=0`, `DELETE FROM kv WHERE key='` + refsProgress + `'`} {
		if _, err := c.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	c.Close()
	c = openProtected(t, dir, nil)
	defer c.Close()
	waitRefs(t, c)
	if !c.ProtectedMedia("photo/50/") || !c.ProtectedMedia("photo/70/s") || c.ProtectedMedia("photo/60/") {
		t.Fatal("the backfill protected the wrong media")
	}
	var n int
	if err := c.db.QueryRow(`SELECT count(*) FROM media_refs`).Scan(&n); err != nil || n != 4 {
		t.Fatalf("%d references after the backfill, %v", n, err)
	}
	var object string
	var kind model.MediaKind
	if err := c.db.QueryRow(`SELECT object, kind FROM media WHERE key='avatar/3/4'`).Scan(&object, &kind); err != nil || object != "avatar/3/4" || kind != model.MediaAvatar {
		t.Fatalf("the medium's object %q and kind %v, %v", object, kind, err)
	}
}
