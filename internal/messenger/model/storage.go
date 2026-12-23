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
	// Shared is what the application keeps beside the accounts' own data;
	// Shares is the same by owner.
	Shared  int64
	Shares  []StorageShare
	Partial bool
}

// StorageShareKind is whose the data the application keeps beside the
// accounts' is.
type StorageShareKind uint8

const (
	ShareOther StorageShareKind = iota
	// ShareMiniApps is the browser profiles of Mini Apps and of sites.
	ShareMiniApps
	// ShareDecoders is the decoders fetched and their compiled code.
	ShareDecoders
	ShareEmoji
	ShareLanguages
	ShareWallpapers
	ShareCrashes
	// ShareSettings is the settings, the registry of accounts, the proxies
	// and the keys.
	ShareSettings
	// ShareFonts is, in a browser, the font files the user chose and those
	// fetched for scripts.
	ShareFonts
)

// StorageShare is a part of the data the application keeps beside the
// accounts': one a kind, and one a profile of Mini Apps.
type StorageShare struct {
	Kind StorageShareKind
	// Account and App name a profile of Mini Apps: the account's id, and
	// the bot's id, its username or a site's host; App is "" for the
	// profile all of an account's Mini Apps share.
	Account, App string
	// Legacy marks a profile of earlier versions, which every account
	// shared: it has an App and no Account.
	Legacy bool
	// Sites marks the profile of the sites shown in the window, every
	// account's; App is the browser engine it is of.
	Sites bool
	// Gone marks the profiles of an account that is not here any more,
	// all of them together: Account is its id, and App is "".
	Gone bool
	// Name is the bot's, when its account's cache knows it.
	Name  string
	Bytes int64
}

type StorageVolume struct {
	Path                 string
	Used, Capacity, Free int64
	Estimated            bool
}

type AccountStorage struct {
	Items                                           []StorageItem
	ID, Name                                        string
	Locked, Failed                                  bool
	Database, Reusable, Messages, Search, Footprint int64
	StorageTotals
	Chats    []ChatStorage
	Overlaps []StorageOverlap
	// Exceptions are the chats with a KeepMedia of their own, by title.
	Exceptions []StorageException
	// Held is the media nothing removes on its own: the protected, and
	// those of chats whose exception is KeepForever.
	Held int64
	// Names are the names of peers the snapshot asks of the account's cache
	// beyond its chats: the bots of its Mini App profiles. The keys are set
	// before the scan, the names by it.
	Names map[int64]string
}

type ChatStorage struct {
	Account, Title string
	ID             int64
	// Rule is the type of the chat.
	Rule StorageRule
	StorageTotals
}

type StorageTotals struct {
	Bytes, Protected, Shared int64
	Categories               [StorageMisc + 1]StorageAmount
}

type StorageAmount struct {
	Bytes, Count int64
}

func (a *StorageAmount) Add(b StorageAmount) {
	a.Bytes += b.Bytes
	a.Count += b.Count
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

// CleanupRequest scopes each account to all chats (nil) or a selection.
// Only explicitly requested categories are eligible.
type CleanupRequest struct {
	// A non-nil selection further restricts cleanup to exact account/object pairs.
	Objects    map[StorageKey]bool
	Current    string
	Accounts   map[string]map[int64]bool
	Categories [StorageMisc + 1]bool
}
type StorageCleaner interface {
	PlanCleanup(context.Context, CleanupRequest) CleanupPlan
}
type CleanupPlan struct {
	Ordinary, Protected StorageAmount
	Shared, Busy        int64
	Partial             bool
	Run                 func(ctx context.Context, includeProtected bool, progress func(int64)) CleanupResult
}
type CleanupResult struct {
	// Err is why a profile was not cleared, nil when it is in use or was
	// refused.
	Err                error
	Removed            StorageAmount
	Freed              int64
	Partial, Cancelled bool
}

type ProfileCleaner interface {
	ClearProfile(context.Context, StorageShare) CleanupResult
}
