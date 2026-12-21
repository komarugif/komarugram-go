// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/security"
)

const clearedUser, clearedGroup, clearedLeft = int64(5), int64(-1000000000007), int64(-1000000000008)

// dayOf is when message id of clearCache was sent: one a day.
func dayOf(id int) time.Time { return time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC).AddDate(0, 0, id) }

// clearCache is a cache with messages 1..n of each chat, read whole, of which
// every tenth Telegram deleted and the cache kept; the last chat the account
// is out of.
func clearCache(t *testing.T, path string, p *security.Manager, n int) *Cache {
	t.Helper()
	c, err := Open(path, "a", p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	waitRefs(t, c)
	c.SetKeep(true, true)
	ctx := context.Background()
	if err := c.Put(ctx, "peers", map[int64]any{
		clearedUser:  map[string]any{"Kind": "user"},
		clearedGroup: map[string]any{"Kind": "channel", "Rights": map[string]any{"Known": true}},
		clearedLeft:  map[string]any{"Kind": "channel", "Rights": map[string]any{"Known": true, "Left": true}},
	}); err != nil {
		t.Fatal(err)
	}
	for _, chat := range []int64{clearedUser, clearedGroup, clearedLeft} {
		var msgs []model.Message
		var gone []int
		for id := 1; id <= n; id++ {
			m := msg(chat, id, fmt.Sprintf("word%d common", id))
			m.Date = dayOf(id)
			msgs = append(msgs, m)
			if id%10 == 0 {
				gone = append(gone, id)
			}
		}
		if err := c.SaveMessages(ctx, msgs); err != nil {
			t.Fatal(err)
		}
		if _, err := c.MarkDeleted(ctx, chat, gone, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := c.AddSpan(ctx, chat, 1, n); err != nil {
			t.Fatal(err)
		}
		if err := c.AddVerified(ctx, chat, 1, n, 1); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func clearMessages(t *testing.T, c *Cache, chats map[int64]bool, before time.Time) (model.MessagesPlan, model.CleanupResult) {
	t.Helper()
	var total model.MessagesPlan
	var result model.CleanupResult
	plan, err := c.PlanMessages(context.Background(), chats, before, &total)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.RunMessages(context.Background(), plan, fileSize, nil, nil, &result); err != nil {
		t.Fatal(err)
	}
	return total, result
}

func messageIDs(msgs []model.Message) (ids []int) {
	for _, m := range msgs {
		ids = append(ids, int(m.Key.MessageID))
	}
	return ids
}

// Messages older than a day go, and what is left of the chat's history begins
// after them: the kept ones among those cleared are not shown next to it, and
// are found and kept all the same. Other chats, and one that would not come
// back, are left alone.
func TestClearOldMessages(t *testing.T) {
	ctx := context.Background()
	c := clearCache(t, filepath.Join(t.TempDir(), "history"), nil, 1200)
	total, result := clearMessages(t, c, map[int64]bool{clearedGroup: true, clearedLeft: true}, dayOf(1005).Add(-time.Hour))
	if total.Clear.Count != 904 || total.Kept != 200 || total.Gone != 904 || total.Clear.Bytes == 0 {
		t.Fatalf("planned %+v", total)
	}
	if result.Removed != total.Clear || result.Partial {
		t.Fatalf("cleared %+v", result)
	}
	for chat, want := range map[int64]Span{clearedGroup: {1005, 1200}, clearedUser: {1, 1200}, clearedLeft: {1, 1200}} {
		s, ok, _, err := c.SpanOf(ctx, chat, 0)
		if err != nil || !ok || s != want {
			t.Errorf("chat %d: the span is %v (%v, %v), want %v", chat, s, ok, err, want)
		}
		verified, err := c.Verified(ctx, chat, want.Low, want.High, 1)
		if over, _ := c.Verified(ctx, chat, 1004, 1005, 1); err != nil || !verified || over != (chat != clearedGroup) {
			t.Errorf("chat %d: verified %v, over the cleared %v (%v)", chat, verified, over, err)
		}
	}
	if first, last, n := idRange(must(c.Around(ctx, clearedGroup, 0, 500))); first != 1005 || last != 1200 || n != 196 {
		t.Fatalf("the history is %d..%d, %d messages", first, last, n)
	}
	if got := must(c.Page(ctx, clearedGroup, 1005, -1, 50)); len(got) != 0 {
		t.Fatalf("read on across what was cleared: %v", messageIDs(got))
	}
	if got := messageIDs(must(c.KeptDeleted(ctx, clearedGroup, 1, 1004, 1000))); len(got) != 100 || got[0] != 10 {
		t.Fatalf("%d kept: %v", len(got), got)
	}
	if n, err := c.Count(ctx, clearedLeft); err != nil || n != 1200 {
		t.Fatalf("%d messages left of the chat that would not come back (%v)", n, err)
	}
}

// A chat cleared whole has nothing to show as history until Telegram's page,
// though the cache keeps messages of it; with the page they are in their
// places, once.
func TestClearWholeChat(t *testing.T) {
	ctx := context.Background()
	c := clearCache(t, filepath.Join(t.TempDir(), "history"), nil, 40)
	if err := c.Put(ctx, viewportKey(clearedUser), model.Viewport{AccountID: "a", ChatID: clearedUser, AnchorMessageID: 7}); err != nil {
		t.Fatal(err)
	}
	total, _ := clearMessages(t, c, nil, time.Time{})
	if total.Clear.Count != 72 || total.Kept != 12 || total.Gone != 36 {
		t.Fatalf("planned %+v", total)
	}
	if _, ok, legacy, err := c.SpanOf(ctx, clearedUser, 10); ok || legacy || err != nil {
		t.Fatalf("a kept message is in a span (%v), or the chat read as one run (%v, %v)", ok, legacy, err)
	}
	if got := must(c.Around(ctx, clearedUser, 0, 100)); len(got) != 0 {
		t.Fatalf("shown as history: %v", messageIDs(got))
	}
	if ok, _ := c.Get(ctx, viewportKey(clearedUser), new(model.Viewport)); ok {
		t.Fatal("the chat opens at a message cleared")
	}
	var msgs []model.Message
	for id := 21; id <= 40; id++ {
		if id%10 != 0 {
			msgs = append(msgs, msg(clearedUser, id, "again"))
		}
	}
	mark := c.MarkOf(clearedUser)
	if err := c.SaveMessages(ctx, msgs); err != nil {
		t.Fatal(err)
	}
	if s, err := c.AddSpanSince(ctx, mark, 21, 40); err != nil || s != (Span{21, 40}) {
		t.Fatal(s, err)
	}
	want := []int{21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40}
	if got := messageIDs(must(c.Around(ctx, clearedUser, 0, 100))); !slices.Equal(got, want) {
		t.Fatalf("the page read again: %v", got)
	}
}

// A page saved while its messages are cleared vouches for nothing; one that
// follows the newest span does while that span stands.
func TestClearedWhileSaved(t *testing.T) {
	ctx := context.Background()
	c := clearCache(t, filepath.Join(t.TempDir(), "history"), nil, 40)
	mark := c.MarkOf(clearedUser)
	clearMessages(t, c, map[int64]bool{clearedUser: true}, dayOf(20))
	if _, err := c.AddSpanSince(ctx, mark, 1, 40); !errors.Is(err, ErrCut) {
		t.Fatal("a span over what was cleared:", err)
	}
	if err := c.AddVerifiedSince(ctx, mark, 1, 40, 1); !errors.Is(err, ErrCut) {
		t.Fatal("verified over what was cleared:", err)
	}
	if s, err := c.AddSpanSince(ctx, mark.Tail(), 40, 41); err != nil || s != (Span{20, 41}) {
		t.Fatal("the newest span does not go on:", s, err)
	}
	clearMessages(t, c, map[int64]bool{clearedUser: true}, time.Time{})
	if _, err := c.AddSpanSince(ctx, mark.Tail(), 40, 41); !errors.Is(err, ErrCut) {
		t.Fatal("the newest span goes on, cleared:", err)
	}
}

// Stopped halfway, what is left tells no more of itself than is there, and the
// rest goes the next time; a chat from before the spans too. In both
// protection modes, without a session.
func TestClearStopsHalfway(t *testing.T) {
	for _, protected := range []bool{false, true} {
		t.Run(fmt.Sprintf("protected=%v", protected), func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			p := protection(t, dir, protected)
			path := filepath.Join(dir, "history")
			c := clearCache(t, path, p, 1200)
			if _, err := c.db.Exec(`DELETE FROM spans WHERE chat=?`, clearedUser); err != nil {
				t.Fatal(err)
			}
			if err := c.Close(); err != nil {
				t.Fatal(err)
			}
			run := func(stop bool) (r model.CleanupResult) {
				t.Helper()
				err := OfflineCleanup(path, "", "a", p, true, func(c *Cache) error {
					plan, err := c.PlanMessages(ctx, map[int64]bool{clearedUser: true}, time.Time{}, new(model.MessagesPlan))
					if err != nil {
						return err
					}
					ctx, cancel := context.WithCancel(ctx)
					defer cancel()
					return c.RunMessages(ctx, plan, fileSize, func(int64) {
						if stop {
							cancel()
						}
					}, nil, &r)
				})
				if stop != errors.Is(err, context.Canceled) || !stop && err != nil {
					t.Fatal(err)
				}
				return r
			}
			if r := run(true); r.Removed.Count != clearBatch {
				t.Fatalf("%d went before the stop", r.Removed.Count)
			}
			c, err := Open(path, "a", p)
			if err != nil {
				t.Fatal(err)
			}
			got := must(c.Around(ctx, clearedUser, 0, 2000))
			first, last, n := idRange(got)
			if first != 556 || last != 1200 || n != 645 {
				t.Fatalf("halfway: %d..%d, %d messages", first, last, n)
			}
			if err := c.Close(); err != nil {
				t.Fatal(err)
			}
			if r := run(false); r.Removed.Count != 1080-clearBatch {
				t.Fatalf("%d went the next time", r.Removed.Count)
			}
		})
	}
}

// Cleared messages are not found any more, those left and kept are, also once
// the database was written anew; their media stay the chat's, and the
// protected ones protected.
func TestClearedSearchAndMedia(t *testing.T) {
	ctx := context.Background()
	c := clearCache(t, filepath.Join(t.TempDir(), "history"), nil, 40)
	photo, lost := withMedia(clearedUser, 41, "photo", "photo/41/x"), withMedia(clearedUser, 42, "photo", "photo/42/x")
	if err := c.SaveMessages(ctx, []model.Message{photo, lost}); err != nil {
		t.Fatal(err)
	}
	for _, m := range []model.Message{photo, lost} {
		if err := c.SaveMedia(ctx, m.Media.ID, make([]byte, 1000)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.MarkDeleted(ctx, clearedUser, []int{42}, nil); err != nil {
		t.Fatal(err)
	}
	clearMessages(t, c, map[int64]bool{clearedUser: true}, time.Time{})
	c.mu.Lock()
	c.vacuumLocked()
	c.mu.Unlock()
	find := func(text string) []model.MessageID {
		return searchIDs(t, c, Query{Chats: []int64{clearedUser}, Text: text})
	}
	if got := find("word7"); len(got) != 0 {
		t.Fatal("a cleared message is found:", got)
	}
	if got := searchIDs(t, c, Query{Chats: []int64{clearedGroup}, Text: "word7"}); !equalIDs(got, 7) {
		t.Fatal("another chat's is not:", got)
	}
	items := map[string]*storedObject{}
	if err := scanObjects(ctx, c.db, nil, items); err != nil {
		t.Fatal(err)
	}
	for object, protected := range map[string]bool{"photo/41": false, "photo/42": true} {
		o := items[object]
		if o == nil || !slices.Equal(o.chats, []int64{clearedUser}) || o.protected != protected {
			t.Errorf("%s: %+v", object, o)
		}
	}
}
