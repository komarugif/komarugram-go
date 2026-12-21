// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"komarugram/internal/messenger/model"
)

func (s *Store) Storage(ctx context.Context, id string) model.StorageSnapshot {
	const mb = 1 << 20
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := model.StorageSnapshot{Generation: 1, Volumes: []model.StorageVolume{{Capacity: 128 << 30, Free: 42 << 30, Used: 5080 * mb}}}
	// What the application keeps beside the accounts, 95 MB in all: the
	// Mini App profiles of both accounts, the sites of the feed, one
	// profile of earlier versions, those of an account that is gone, and
	// the rest by owner.
	snap.Shares = []model.StorageShare{
		{Kind: model.ShareMiniApps, Account: id, App: "777", Name: "Shop bot", Bytes: 21 * mb},
		{Kind: model.ShareMiniApps, App: "chromium", Sites: true, Bytes: 12 * mb},
		{Kind: model.ShareDecoders, Bytes: 18 * mb},
		{Kind: model.ShareMiniApps, Account: id, App: "news.example.com", Bytes: 9 * mb},
		{Kind: model.ShareEmoji, Bytes: 9 * mb},
		{Kind: model.ShareMiniApps, Account: "demo-second", App: "wallet", Bytes: 6 * mb},
		{Kind: model.ShareMiniApps, Account: id, Bytes: 5 * mb},
		{Kind: model.ShareMiniApps, App: "555", Legacy: true, Bytes: 4 * mb},
		{Kind: model.ShareMiniApps, Account: "a1b2c3", Gone: true, Bytes: 3 * mb},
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
		a := model.AccountStorage{ID: id, Name: name, Database: 240 * mb, Messages: (123 - s.clearedMessages[i]*100) * mb, Search: 28 * mb, Reusable: 14 * mb}
		if i == 1 {
			a.ID = "demo-second"
		}
		for j, title := range []string{"Design Studio", "KomaruGram", "Night photography", "Книжный клуб", "Weekend plans"} {
			c := model.ChatStorage{Account: a.ID, ID: int64(j + 1), Title: title, Rule: []model.StorageRule{model.RuleGroups, model.RuleChannels, model.RuleChannels, model.RuleGroups, model.RulePrivate}[j]}
			for k, size := range []int64{295, 467, 52, 84, 78, 32, 28, 21, 8, 2} {
				n := size * mb / int64((j+1)*(i+1))
				count := min(size, 6)
				for part := range count {
					key := model.StorageKey{Account: a.ID, Object: fmt.Sprintf("%d/%d/%d", c.ID, k, part)}
					if s.clearedMedia[key] {
						continue
					}
					bytes := n*(part+1)/count - n*part/count
					a.Items = append(a.Items, model.StorageItem{Key: key, Bytes: bytes, Category: model.StorageCategory(k), Chats: []int64{c.ID}, Protected: k == int(model.StorageStories)})
					c.Categories[k].Bytes += bytes
					c.Categories[k].Count++
					c.Bytes += bytes
				}
			}
			if c.Bytes == 0 {
				continue
			}
			c.Protected = c.Categories[model.StorageStories].Bytes
			a.Add(c.StorageTotals)
			a.Chats = append(a.Chats, c)
		}
		a.Footprint = a.Bytes + a.Database
		a.Held = a.Protected
		for chat, keep := range s.exceptions[a.ID] {
			e := model.StorageException{Chat: chat, Keep: keep}
			for _, c := range s.chats {
				if c.ID == chat {
					e.Title = c.Title
					switch c.Kind {
					case model.KindGroup:
						e.Rule = model.RuleGroups
					case model.KindChannel:
						e.Rule = model.RuleChannels
					}
				}
			}
			for _, c := range a.Chats {
				if c.ID == chat {
					e.Title, e.Rule = c.Title, c.Rule
				}
			}
			a.Exceptions = append(a.Exceptions, e)
		}
		slices.SortFunc(a.Exceptions, func(x, y model.StorageException) int { return cmp.Compare(x.Chat, y.Chat) })
		snap.Accounts = append(snap.Accounts, a)
	}
	return snap
}

func (s *Store) StorageDetails(ctx context.Context, keys []model.StorageKey) map[model.StorageKey]model.StorageDetail {
	out := map[model.StorageKey]model.StorageDetail{}
	for _, key := range keys {
		if ctx.Err() != nil {
			break
		}
		var chat, k, i int
		if _, err := fmt.Sscanf(key.Object, "%d/%d/%d", &chat, &k, &i); err != nil {
			continue
		}
		var d model.StorageDetail
		switch model.StorageCategory(k) {
		case model.StorageFiles:
			d.Name = []string{"Studio brief.pdf", "Typography.zip", "Notes.txt", "Sketches.pdf", "Palette.png", "Project plan.xlsx"}[i]
		case model.StorageMusic:
			d.Name = []string{"Mira — Morning Light", "Relay — Southbound", "Noon — Glass", "Mira — Horizon", "Sora — Bloom", "Relay — Night train"}[i]
		default:
			d.Preview, _ = demoPhotoJPEG(chat*7+i+k, 128, 96)
		}
		out[key] = d
	}
	return out
}

func (s *Store) PlanCleanup(ctx context.Context, req model.CleanupRequest) model.CleanupPlan {
	var plan model.CleanupPlan
	var items []model.StorageItem
	for _, a := range s.Storage(ctx, req.Current).Accounts {
		chats, ok := req.Accounts[a.ID]
		if !ok {
			continue
		}
		for _, item := range a.Items {
			if chats != nil && !chats[item.Chats[0]] || !req.Categories[item.Category] || req.Objects != nil && !req.Objects[item.Key] {
				continue
			}
			items = append(items, item)
			t := &plan.Ordinary
			if item.Protected {
				t = &plan.Protected
			}
			t.Bytes += item.Bytes
			t.Count++
		}
	}
	plan.Run = func(ctx context.Context, include bool, progress func(int64)) model.CleanupResult {
		var r model.CleanupResult
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.clearedMedia == nil {
			s.clearedMedia = map[model.StorageKey]bool{}
		}
		for _, a := range items {
			key := a.Key
			if ctx.Err() != nil {
				r.Cancelled = true
				break
			}
			if a.Protected && !include || s.clearedMedia[key] {
				continue
			}
			s.clearedMedia[key] = true
			r.Removed.Bytes += a.Bytes
			r.Removed.Count++
		}
		r.Freed = r.Removed.Bytes
		return r
	}
	return plan
}

// PlanMessages implements model.MessagesCleaner: of an account, 100 of its 123
// MB, but for a chat's, once.
func (s *Store) PlanMessages(ctx context.Context, req model.MessagesRequest) model.MessagesPlan {
	var plan model.MessagesPlan
	s.mu.Lock()
	defer s.mu.Unlock()
	var clear []int
	for id, chats := range req.Accounts {
		i := 0
		if id == "demo-second" {
			i = 1
		}
		switch {
		case chats != nil:
			plan.Clear.Add(model.StorageAmount{Bytes: 3 << 20, Count: 4210})
			plan.Kept += 3
		case s.clearedMessages[i] == 0:
			plan.Clear.Add(model.StorageAmount{Bytes: 100 << 20, Count: 128451})
			plan.Kept += 212
			plan.Gone += 1804
			clear = append(clear, i)
		}
	}
	plan.Run = func(ctx context.Context, progress func(int64)) model.CleanupResult {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, i := range clear {
			s.clearedMessages[i] = 1
		}
		return model.CleanupResult{Removed: plan.Clear, Freed: plan.Clear.Bytes}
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

// SetStorageException implements model.StorageKeeper.
func (s *Store) SetStorageException(_ context.Context, account string, chat int64, keep *model.KeepMedia) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if keep == nil {
		delete(s.exceptions[account], chat)
		return nil
	}
	if s.exceptions == nil {
		s.exceptions = map[string]map[int64]model.KeepMedia{}
	}
	if s.exceptions[account] == nil {
		s.exceptions[account] = map[int64]model.KeepMedia{}
	}
	s.exceptions[account][chat] = *keep
	return nil
}

// ApplyStoragePolicy implements model.StorageKeeper: the demo's media stay.
func (s *Store) ApplyStoragePolicy(context.Context) {}
