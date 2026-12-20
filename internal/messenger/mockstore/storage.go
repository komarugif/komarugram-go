// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"komarugram/internal/messenger/model"
)

func (s *Store) Storage(ctx context.Context, id string) model.StorageSnapshot {
	const mb = 1 << 20
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := model.StorageSnapshot{Generation: 1, Volumes: []model.StorageVolume{{Capacity: 128 << 30, Free: 42 << 30, Used: 5080 * mb}}}
	// What the application keeps beside the accounts, 80 MB in all: the
	// Mini App profiles of both accounts, one of earlier versions, and the
	// rest by owner.
	snap.Shares = []model.StorageShare{
		{Kind: model.ShareMiniApps, Account: id, App: "777", Name: "Shop bot", Bytes: 21 * mb},
		{Kind: model.ShareDecoders, Bytes: 18 * mb},
		{Kind: model.ShareMiniApps, Account: id, App: "news.example.com", Bytes: 9 * mb},
		{Kind: model.ShareEmoji, Bytes: 9 * mb},
		{Kind: model.ShareMiniApps, Account: "demo-second", App: "wallet", Bytes: 6 * mb},
		{Kind: model.ShareMiniApps, Account: id, Bytes: 5 * mb},
		{Kind: model.ShareMiniApps, App: "555", Legacy: true, Bytes: 4 * mb},
		{Kind: model.ShareWallpapers, Bytes: 3 * mb},
		{Kind: model.ShareLanguages, Bytes: 2 * mb},
		{Kind: model.ShareCrashes, Bytes: mb},
		{Kind: model.ShareSettings, Bytes: mb},
		{Kind: model.ShareOther, Bytes: mb},
	}
	shown := snap.Shares[:0]
	for _, sh := range snap.Shares {
		if s.clearedProfiles[sh] {
			continue
		}
		shown = append(shown, sh)
		snap.Shared += sh.Bytes
	}
	snap.Shares = shown
	for i, name := range []string{"Ada", "Charles"} {
		a := model.AccountStorage{ID: id, Name: name, Database: 240 * mb, Messages: 123 * mb, Search: 28 * mb, Reusable: 14 * mb}
		if i == 1 {
			a.ID = "demo-second"
		}
		for j, title := range []string{"Design Studio", "KomaruGram", "Night photography", "Книжный клуб", "Weekend plans"} {
			c := model.ChatStorage{Account: a.ID, ID: int64(j + 1), Title: title}
			for k, size := range []int64{3, 295, 467, 52, 84, 78, 32, 28, 21, 8, 2} {
				if s.clearedMedia[demoMedia{a.ID, c.ID, k}] {
					continue
				}
				n := size * mb / int64((j+1)*(i+1))
				c.Categories[k] = model.StorageAmount{Bytes: n, Count: int64(size)}
				c.Bytes += n
			}
			if c.Bytes == 0 {
				continue
			}
			c.Protected = c.Categories[model.StorageStories].Bytes
			a.Add(c.StorageTotals)
			a.Chats = append(a.Chats, c)
		}
		a.Footprint = a.Bytes + a.Database
		snap.Accounts = append(snap.Accounts, a)
	}
	return snap
}

type demoMedia struct {
	account  string
	chat     int64
	category int
}

func (s *Store) PlanCleanup(ctx context.Context, req model.CleanupRequest) model.CleanupPlan {
	var plan model.CleanupPlan
	items := map[demoMedia]model.StorageAmount{}
	for _, a := range s.Storage(ctx, req.Current).Accounts {
		chats, ok := req.Accounts[a.ID]
		if !ok {
			continue
		}
		for _, c := range a.Chats {
			if chats != nil && !chats[c.ID] {
				continue
			}
			for k, amount := range c.Categories {
				if !req.Categories[k] || amount.Bytes == 0 {
					continue
				}
				items[demoMedia{a.ID, c.ID, k}] = amount
				t := &plan.Ordinary
				if k == int(model.StorageStories) {
					t = &plan.Protected
				}
				t.Bytes += amount.Bytes
				t.Count += amount.Count
			}
		}
	}
	plan.Run = func(ctx context.Context, include bool, progress func(int64)) model.CleanupResult {
		var r model.CleanupResult
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.clearedMedia == nil {
			s.clearedMedia = map[demoMedia]bool{}
		}
		for key, a := range items {
			if ctx.Err() != nil {
				r.Cancelled = true
				break
			}
			if key.category == int(model.StorageStories) && !include || s.clearedMedia[key] {
				continue
			}
			s.clearedMedia[key] = true
			r.Removed.Bytes += a.Bytes
			r.Removed.Count += a.Count
		}
		r.Freed = r.Removed.Bytes
		return r
	}
	return plan
}

func (s *Store) ClearProfile(ctx context.Context, sh model.StorageShare) model.CleanupResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.clearedProfiles == nil {
		s.clearedProfiles = map[model.StorageShare]bool{}
	}
	s.clearedProfiles[sh] = true
	return model.CleanupResult{Freed: sh.Bytes, Removed: model.StorageAmount{Bytes: sh.Bytes, Count: 1}}
}
