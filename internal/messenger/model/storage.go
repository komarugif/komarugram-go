// SPDX-License-Identifier: Unlicense OR MIT

package model

import "context"

type StorageService interface {
	Storage(context.Context, string) StorageSnapshot
}

type StorageSnapshot struct {
	Generation uint64
	Accounts   []AccountStorage
	Volumes    []StorageVolume
	Shared     int64
	Partial    bool
}

type StorageVolume struct {
	Path                 string
	Used, Capacity, Free int64
	Estimated            bool
}

type AccountStorage struct {
	ID, Name                                        string
	Locked, Failed                                  bool
	Database, Reusable, Messages, Search, Footprint int64
	StorageTotals
	Chats    []ChatStorage
	Overlaps []StorageOverlap
}

type ChatStorage struct {
	Account, Title string
	ID             int64
	StorageTotals
}

type StorageTotals struct {
	Bytes, Protected, Shared int64
	Categories               [StorageMisc + 1]StorageAmount
}

type StorageAmount struct {
	Bytes, Count int64
}

func (s *StorageTotals) Add(t StorageTotals) {
	s.Bytes += t.Bytes
	s.Protected += t.Protected
	s.Shared += t.Shared
	for i, a := range t.Categories {
		s.Categories[i].Bytes += a.Bytes
		s.Categories[i].Count += a.Count
	}
}

// StorageOverlap holds only objects shared between chats of one account.
// It lets a selection count their union without retaining any media keys.
type StorageOverlap struct {
	Chats []int64
	Bytes int64
}

func (a *AccountStorage) SelectedBytes(ids map[int64]bool) int64 {
	if len(ids) == 0 {
		return 0
	}
	var n int64
	for _, c := range a.Chats {
		if ids[c.ID] {
			n += c.Bytes
		}
	}
	for _, o := range a.Overlaps {
		seen := false
		for _, id := range o.Chats {
			if !ids[id] {
				continue
			}
			if seen {
				n -= o.Bytes
			}
			seen = true
		}
	}
	return n
}
