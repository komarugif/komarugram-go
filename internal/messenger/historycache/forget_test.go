// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"path/filepath"
	"testing"
)

// A chat forgotten leaves nothing of its messages, those kept deleted
// included, over more of them than a batch has; newer ones and the other chats
// stay, and a span asked for before is refused.
func TestForgetChat(t *testing.T) {
	const n, upTo = 2*clearBatch + 20, 2*clearBatch + 10
	c := clearCache(t, filepath.Join(t.TempDir(), "h"), nil, n)
	ctx := context.Background()
	mark := c.MarkOf(clearedGroup)
	if err := c.ForgetChat(ctx, clearedGroup, upTo); err != nil {
		t.Fatal(err)
	}
	for chat, want := range map[int64]int{clearedGroup: n - upTo, clearedUser: n} {
		var left, refs, words int
		if err := c.db.QueryRow(`SELECT count(*) FROM messages WHERE chat=?`, chat).Scan(&left); err != nil {
			t.Fatal(err)
		}
		if err := c.db.QueryRow(`SELECT count(*) FROM media_refs WHERE chat=? AND message<=?`, clearedGroup, upTo).Scan(&refs); err != nil {
			t.Fatal(err)
		}
		if err := c.db.QueryRow(`SELECT count(*) FROM message_text WHERE rowid IN (SELECT rowid FROM messages WHERE chat=?)`, chat).Scan(&words); err != nil {
			t.Fatal(err)
		}
		if left != want || refs != 0 || words == 0 {
			t.Errorf("chat %d: %d messages, want %d; %d references; %d in the index", chat, left, want, refs, words)
		}
	}
	if found, err := c.Search(ctx, Query{Text: "word7", Chats: []int64{clearedGroup}}, 0, 10); err != nil || len(found) != 0 {
		t.Errorf("the search still finds %d of them (%v)", len(found), err)
	}
	if _, err := c.AddSpanSince(ctx, mark, 1, upTo); err != ErrCut {
		t.Errorf("a span from before: %v", err)
	}
}
