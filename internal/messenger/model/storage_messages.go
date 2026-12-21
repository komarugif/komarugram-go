// SPDX-License-Identifier: Unlicense OR MIT

package model

import "context"

// MessagesRequest is which messages to clear from the caches: those Telegram
// has too, which come back as their chats are read again. Those only the cache
// has stay whatever is asked: messages kept after they were deleted, the
// earlier versions of edited ones, and the messages of chats Telegram gives
// the account no more.
type MessagesRequest struct {
	// Accounts scopes each account to all chats (nil) or a selection.
	Accounts map[string]map[int64]bool
	// Days are how many days back the messages stay; 0 leaves none.
	Days int
}

// MessagesPlan is what a MessagesRequest would clear.
type MessagesPlan struct {
	// Clear is the messages to go, and the bytes they take as they are kept:
	// their index and their rows' heights, which go with them, come on top.
	Clear StorageAmount
	// Kept are the messages Telegram deleted that stay, and Gone those of the
	// chats that would not come back, of all the chats asked for.
	Kept, Gone int64
	// Partial: an account was locked, busy or could not be read.
	Partial bool
	Run     func(ctx context.Context, progress func(done int64)) CleanupResult
}

// MessagesCleaner clears messages from the accounts' caches.
type MessagesCleaner interface {
	PlanMessages(context.Context, MessagesRequest) MessagesPlan
}
