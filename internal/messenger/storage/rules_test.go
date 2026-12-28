// SPDX-License-Identifier: Unlicense OR MIT

package storage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/keylock"
	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// The policy reaches the accounts running and not, waits for a locked one,
// and is applied again after some hours, not before, unless it is asked for.
func TestSweeper(t *testing.T) {
	ctx := context.Background()
	var locks keylock.Locks
	var accounts []Source
	message := model.Message{Kind: model.MessagePhoto, Media: &model.MessageMedia{ID: "photo/7/"}}
	for _, id := range []string{"active", "inactive", "locked"} {
		path := filepath.Join(t.TempDir(), "history.db")
		c, err := historycache.Open(path, id, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		message.Key = model.MessageKey{AccountID: id, ChatID: 5, MessageID: 1}
		if err := c.SaveMessages(ctx, []model.Message{message}); err != nil {
			t.Fatal(err)
		}
		for key, size := range map[string]int{"photo/7/": 2 * historycache.MediaChunk, "photo/7/s": 100} {
			if err := c.SaveMedia(ctx, key, make([]byte, size)); err != nil {
				t.Fatal(err)
			}
		}
		r := model.CleanupRequest{Accounts: map[string]map[int64]bool{id: nil}}
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			if _, err := c.PlanCleanup(ctx, r, new(model.MediaActivity), new(model.CleanupPlan)); err == nil {
				break
			} else if time.Now().After(deadline) {
				t.Fatal(err)
			}
		}
		src := Source{ID: id, History: path, Cache: c, Locked: id == "locked"}
		if id == "inactive" {
			if err := c.Close(); err != nil {
				t.Fatal(err)
			}
			src.Cache = nil
		}
		accounts = append(accounts, src)
	}
	sources := func() []Source { return accounts }
	left := func() (out [3]int64) {
		t.Helper()
		for i, s := range accounts {
			a := model.AccountStorage{ID: s.ID}
			var err error
			if s.Cache != nil {
				err = s.Cache.Storage(ctx, &a)
			} else {
				err = historycache.OfflineStorage(ctx, s.History, nil, &a)
			}
			if err != nil {
				t.Fatal(err)
			}
			out[i] = a.Bytes
		}
		return out
	}
	const whole = 2*historycache.MediaChunk + 100
	var s Sweeper
	sweep := func(all bool, days int, keep model.KeepMedia) {
		policy := Policy(preferences.MediaRules{Private: int(keep)})
		s.Sweep(ctx, all, time.Now().Add(time.Duration(days)*24*time.Hour), policy, nil, &locks, sources)
	}
	sweep(false, 0, model.KeepDay)
	if got := left(); got != [3]int64{whole, whole, whole} {
		t.Fatalf("media used today went: %v", got)
	}
	// The account with an exception, closed as it is, keeps its media.
	forever := model.KeepForever
	if err := SetException(ctx, "inactive", 5, &forever, nil, &locks, sources); err != nil {
		t.Fatal(err)
	}
	sweep(false, 2, model.KeepDay)
	if got := left(); got != [3]int64{0, whole, whole} {
		t.Fatalf("left %v", got)
	}
	if err := SetException(ctx, "inactive", 5, nil, nil, &locks, sources); err != nil {
		t.Fatal(err)
	}
	// The locked account was not done, and is due once unlocked; the others
	// were a moment ago.
	accounts[2].Locked = false
	sweep(false, 2, model.KeepDay)
	if got := left(); got != [3]int64{0, whole, 0} {
		t.Fatalf("left %v", got)
	}
	sweep(true, 2, model.KeepDay)
	if got := left(); got != [3]int64{0, 0, 0} {
		t.Fatalf("left %v", got)
	}
}

func TestPolicy(t *testing.T) {
	p := Policy(preferences.MediaRules{Groups: 30, Stories: 2, MaxGB: 5})
	if p.Limit != 5<<30 || p.Keep != [model.StorageRules]model.KeepMedia{model.RuleGroups: model.KeepMonth, model.RuleStories: model.KeepTwoDays} {
		t.Fatalf("%+v", p)
	}
	if p := Policy(preferences.MediaRules{MaxGB: preferences.MediaNoLimit}); p.Limit != model.NoMediaLimit {
		t.Fatal(p.Limit)
	}
}

// The cache of an account another process has is not written, nor planned to
// be; its media can still be looked at.
func TestLeavesAnAccountHeldElsewhere(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "history.db")
	c, err := historycache.Open(path, "a", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	held, asked := true, 0
	src := Source{ID: "a", History: path, Hold: func(context.Context) (func(), error) {
		if asked++; held {
			return nil, errors.New("in use")
		}
		return func() { asked-- }, nil
	}}
	var locks keylock.Locks
	sources := func() []Source { return []Source{src} }
	if err := SetException(ctx, "a", 1, new(model.KeepMedia), nil, &locks, sources); !errors.Is(err, historycache.ErrBusy) {
		t.Errorf("written while held elsewhere: %v", err)
	}
	if plan := PlanCleanup(ctx, model.CleanupRequest{Accounts: map[string]map[int64]bool{"a": nil}}, nil, &locks, sources); !plan.Partial {
		t.Error("a cleanup was planned while held elsewhere")
	}
	held, asked = false, 0
	if err := SetException(ctx, "a", 1, new(model.KeepMedia), nil, &locks, sources); err != nil || asked != 0 {
		t.Errorf("with a hold: %v, %d not let go of", err, asked)
	}
}
