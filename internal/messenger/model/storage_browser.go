// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"cmp"
	"context"
	"slices"
)

type StorageKey struct{ Account, Object string }
type StorageItem struct {
	Key       StorageKey
	Category  StorageCategory
	Bytes     int64
	Protected bool
	Chats     []int64
}
type StorageDetail struct {
	Name    string
	Preview []byte
}

// StorageBrowser reads only local metadata and thumbnails for one page.
// Missing entries are normal when eviction races a snapshot.
type StorageBrowser interface {
	StorageDetails(context.Context, []StorageKey) map[StorageKey]StorageDetail
}

type StorageTab uint8

const (
	TabChats StorageTab = iota
	TabMedia
	TabFiles
	TabMusic
)

func (k StorageCategory) Tab() StorageTab {
	switch k {
	case StoragePhotos, StorageVideos, StorageGIFs, StorageStories, StorageProfilePhotos:
		return TabMedia
	case StorageMusic:
		return TabMusic
	default:
		return TabFiles
	}
}

// StorageList indexes the immutable snapshot off the frame. Only pointers
// are sorted. Pages keep the same boundaries even as the cache changes.
func (s *StorageSnapshot) StorageList(ctx context.Context, tab StorageTab, current string, all bool, chat *ChatStorage) []*StorageItem {
	var list []*StorageItem
	for i := range s.Accounts {
		a := &s.Accounts[i]
		if a.Failed || a.Locked || !all && a.ID != current || chat != nil && chat.Account != a.ID {
			continue
		}
		for j := range a.Items {
			if ctx.Err() != nil {
				return nil
			}
			item := &a.Items[j]
			if item.Category.Tab() != tab {
				continue
			}
			if chat != nil {
				if _, ok := slices.BinarySearch(item.Chats, chat.ID); !ok {
					continue
				}
			}
			list = append(list, item)
		}
	}
	slices.SortFunc(list, func(a, b *StorageItem) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.Key.Account, b.Key.Account), cmp.Compare(a.Key.Object, b.Key.Object))
	})
	return list
}
