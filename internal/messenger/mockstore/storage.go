// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"komarugram/internal/messenger/model"
)

func (s *Store) Storage(ctx context.Context, id string) model.StorageSnapshot {
	const mb = 1 << 20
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
	for _, sh := range snap.Shares {
		snap.Shared += sh.Bytes
	}
	for i, name := range []string{"Ada", "Charles"} {
		a := model.AccountStorage{ID: id, Name: name, Database: 240 * mb, Messages: 123 * mb, Search: 28 * mb, Reusable: 14 * mb}
		if i == 1 {
			a.ID = "demo-second"
		}
		for j, title := range []string{"Design Studio", "KomaruGram", "Night photography", "Книжный клуб", "Weekend plans"} {
			c := model.ChatStorage{Account: a.ID, ID: int64(j + 1), Title: title}
			for k, size := range []int64{3, 295, 467, 52, 84, 78, 32, 28, 21, 8, 2} {
				n := size * mb / int64((j+1)*(i+1))
				c.Categories[k] = model.StorageAmount{Bytes: n, Count: int64(size)}
				c.Bytes += n
			}
			a.Add(c.StorageTotals)
			a.Chats = append(a.Chats, c)
		}
		a.Footprint = a.Bytes + a.Database
		snap.Accounts = append(snap.Accounts, a)
	}
	return snap
}
