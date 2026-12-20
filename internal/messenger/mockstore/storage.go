// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"komarugram/internal/messenger/model"
)

func (s *Store) Storage(ctx context.Context, id string) model.StorageSnapshot {
	const mb = 1 << 20
	snap := model.StorageSnapshot{Generation: 1, Shared: 80 * mb, Volumes: []model.StorageVolume{{Capacity: 128 << 30, Free: 42 << 30, Used: 5080 * mb}}}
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
