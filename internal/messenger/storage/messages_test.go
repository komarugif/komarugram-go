// SPDX-License-Identifier: Unlicense OR MIT

package storage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/keylock"
	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/model"
)

// Messages older than asked for go from the accounts asked for, running or
// not, the running one told which chats; those of another account, of one
// locked or logged out of since the plan stay.
func TestClearMessagesOfAccounts(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	const chat = int64(5)
	var locks keylock.Locks
	var accounts []Source
	var told []int64
	req := model.MessagesRequest{Accounts: map[string]map[int64]bool{}, Days: 30}
	for _, id := range []string{"active", "inactive", "removed", "locked", "other"} {
		path := filepath.Join(t.TempDir(), "history.db")
		c, err := historycache.Open(path, id, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		if err := c.Put(ctx, "peers", map[int64]any{chat: map[string]any{"Kind": "user"}}); err != nil {
			t.Fatal(err)
		}
		var msgs []model.Message
		for i := 1; i <= 100; i++ {
			msgs = append(msgs, model.Message{Key: model.MessageKey{AccountID: id, ChatID: chat, MessageID: model.MessageID(i)}, Text: "m", Date: now.AddDate(0, 0, i-100)})
		}
		if err := c.SaveMessages(ctx, msgs); err != nil {
			t.Fatal(err)
		}
		src := Source{ID: id, History: path, Cache: c, MessagesCleared: func(chat int64) { told = append(told, chat) }}
		if id == "inactive" {
			if err := c.Close(); err != nil {
				t.Fatal(err)
			}
			src.Cache, src.MessagesCleared = nil, nil
		}
		if id != "other" {
			req.Accounts[id] = nil
		}
		accounts = append(accounts, src)
	}
	plan := PlanMessages(ctx, req, now, nil, &locks, func() []Source { return accounts })
	if plan.Clear.Count != 4*69 || plan.Partial {
		t.Fatalf("planned %+v", plan)
	}
	removed := accounts[2].Cache
	accounts = append(accounts[:2:2], accounts[3:]...)
	accounts[2].Locked = true
	result := plan.Run(ctx, nil)
	if result.Removed.Count != 2*69 || !result.Partial || len(told) != 1 || told[0] != chat {
		t.Fatalf("cleared %+v, told of %v", result, told)
	}
	inactive, err := historycache.Open(accounts[1].History, "inactive", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer inactive.Close()
	for name, c := range map[string]*historycache.Cache{"active": accounts[0].Cache, "inactive": inactive, "removed": removed, "locked": accounts[2].Cache, "other": accounts[3].Cache} {
		want := 100
		if name == "active" || name == "inactive" {
			want = 31
		}
		if n, err := c.Count(ctx, chat); err != nil || n != want {
			t.Errorf("%s has %d messages (%v), want %d", name, n, err, want)
		}
	}
}
