// SPDX-License-Identifier: Unlicense OR MIT

package model

import "context"

// BlockedPeer is a peer the account blocked.
type BlockedPeer struct {
	Chat Chat
	// Phone and Username tell people of one name apart; empty when they are
	// not known.
	Phone, Username string
}

// BlockedList is the peers the account blocked, as far as they are known.
type BlockedList struct {
	// Peers are the last blocked first.
	Peers []BlockedPeer
	// Loaded is set once the list has come whole; Failed, when it did not
	// and waits to be asked for again.
	Loaded, Failed bool
}

// BlockRights are what the account may do about a user.
type BlockRights struct {
	// Can: the user can be blocked, or unblocked when Blocked.
	Can, Blocked bool
	// Bot and Contact tell how the user is spoken of.
	Bot, Contact bool
}

// Blocker is a Store that blocks users.
type Blocker interface {
	BlockedSource
	// BlockRights tells what may be done about peer.
	BlockRights(peer int64) BlockRights
	// SetBlocked blocks peer, or unblocks it.
	SetBlocked(ctx context.Context, peer int64, blocked bool) error
	// BlockedPeers is the list of the blocked; the first ask starts loading
	// it.
	BlockedPeers() BlockedList
	// ReloadBlocked loads the list again.
	ReloadBlocked()
}
