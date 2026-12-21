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

func TestCleanupAccounts(t *testing.T) {
	ctx := context.Background()
	var locks keylock.Locks
	var accounts []Source
	req := model.CleanupRequest{Accounts: map[string]map[int64]bool{}}
	req.Categories[model.StoragePhotos] = true
	for _, id := range []string{"active", "inactive", "removed", "locked", "other"} {
		path := filepath.Join(t.TempDir(), "history.db")
		c, err := historycache.Open(path, id, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		if err := c.SaveMediaKind(ctx, "photo/7/", []byte(id), model.MediaPhoto); err != nil {
			t.Fatal(err)
		}
		if err := c.SaveMediaKind(ctx, "document/8/", []byte("music"), model.MediaMusic); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		r := model.CleanupRequest{Accounts: map[string]map[int64]bool{id: nil}, Categories: req.Categories}
		for {
			if _, err := c.PlanCleanup(ctx, r, new(model.MediaActivity), new(model.CleanupPlan)); err == nil {
				break
			} else if time.Now().After(deadline) {
				t.Fatal(err)
			}
			time.Sleep(time.Millisecond)
		}
		src := Source{ID: id, History: path, Cache: c}
		if id == "inactive" {
			if err := c.SaveMediaKind(ctx, "photo/7/full", make([]byte, 2*historycache.MediaChunk), model.MediaPhoto); err != nil {
				t.Fatal(err)
			}
			if err := c.Close(); err != nil {
				t.Fatal(err)
			}
			src.Cache = nil
		}
		if id != "other" {
			req.Accounts[id] = nil
		}
		accounts = append(accounts, src)
	}
	plan := PlanCleanup(ctx, req, nil, &locks, func() []Source { return accounts })
	if plan.Ordinary.Count != 4 || plan.Partial {
		t.Fatal(plan)
	}
	original := accounts
	accounts = []Source{original[0], original[1], original[3], original[4]}
	accounts[2].Locked = true
	measure := func() int64 {
		var snap model.StorageSnapshot
		inventory(ctx, &snap, []string{filepath.Dir(original[0].History), filepath.Dir(original[1].History)}, nil)
		if snap.Partial {
			t.Fatal("incomplete inventory")
		}
		var total int64
		for _, v := range snap.Volumes {
			total += v.Used
		}
		return total
	}
	before := measure()
	result := plan.Run(ctx, false, nil)
	if diff := before - measure(); diff <= 0 || diff != result.Freed {
		t.Fatalf("reported %d freed, disk shrank by %d", result.Freed, diff)
	}
	if !result.Partial || result.Removed.Count != 2 || result.Removed.Bytes != 14+2*historycache.MediaChunk {
		t.Fatal(result)
	}
	for i, s := range original {
		a := model.AccountStorage{ID: s.ID}
		if err := historycache.OfflineStorage(ctx, s.History, nil, &a); err != nil {
			t.Fatal(err)
		}
		if a.Categories[model.StorageMusic].Bytes != 5 || (a.Categories[model.StoragePhotos].Bytes == 0) != (i < 2) {
			t.Fatal(s.ID, a.StorageTotals)
		}
	}
}
