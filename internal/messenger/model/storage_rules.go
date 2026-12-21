// SPDX-License-Identifier: Unlicense OR MIT

package model

import "context"

// KeepMedia is for how many days a medium stays in the cache after it was
// used last; KeepForever, no age removes it.
type KeepMedia int

const (
	KeepForever KeepMedia = 0
	KeepDay     KeepMedia = 1
	KeepTwoDays KeepMedia = 2
	KeepWeek    KeepMedia = 7
	KeepMonth   KeepMedia = 30
)

// StorageRule is whose media a KeepMedia is for: those of a type of chats,
// or the stories, whichever chat they are met in.
type StorageRule uint8

const (
	RulePrivate StorageRule = iota
	// RuleGroups is groups and supergroups.
	RuleGroups
	RuleChannels
	RuleStories
	StorageRules
)

// Choices are the ages offered for r, Telegram for Android's.
func (r StorageRule) Choices() []KeepMedia {
	if r == RuleStories {
		return []KeepMedia{KeepDay, KeepTwoDays, KeepWeek, KeepForever}
	}
	return []KeepMedia{KeepDay, KeepWeek, KeepMonth, KeepForever}
}

const (
	// DefaultMediaLimit is the maximum size of an account's cached media
	// until the user chooses another.
	DefaultMediaLimit = 512 << 20
	// NoMediaLimit is a StoragePolicy.Limit that sets none.
	NoMediaLimit = -1
)

// StoragePolicy is what is removed from the cache of an account on its own:
// media not used for longer than Keep says, and, past Limit bytes, those
// used longest ago. A chat may have a KeepMedia of its own
// (StorageException). Protected media are under neither.
type StoragePolicy struct {
	Keep [StorageRules]KeepMedia
	// Limit is DefaultMediaLimit when 0, and none when NoMediaLimit.
	Limit int64
}

// StorageException is how long the media of a chat are kept, over the rule of
// its type. One of KeepForever keeps them from the maximum size too, as
// Telegram for Android's does: it says of these media that they stay, where
// the rule of a type tells only that no age removes them.
type StorageException struct {
	Chat  int64
	Title string
	Rule  StorageRule
	Keep  KeepMedia
}

// StorageKeeper changes the exceptions of an account's chats, and applies the
// policy to every account's cache.
type StorageKeeper interface {
	// SetStorageException sets the exception of chat; keep nil removes it.
	SetStorageException(ctx context.Context, account string, chat int64, keep *KeepMedia) error
	// ApplyStoragePolicy removes what the policy does, and returns when it
	// is done.
	ApplyStoragePolicy(ctx context.Context)
}
