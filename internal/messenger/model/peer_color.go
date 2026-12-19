// SPDX-License-Identifier: Unlicense OR MIT

package model

// PeerColor is the color a user or a channel chose for its name, for the
// quotes of its messages and for its link previews (peerColor,
// peerColorCollectible), with the custom emoji of their background.
type PeerColor struct {
	// Index is one of Telegram's colors: 0 to 6 are the seven of avatars,
	// in their order; from 7, help.getPeerColors's.
	Index int
	// Colors are those of an index from 7, or of a collectible color, for
	// a light theme and a dark one: the first is the name's and the bar's,
	// the others are the bar's stripes. Empty for the seven, and while
	// Telegram's colors are not known.
	Colors     []uint32 `json:",omitempty"`
	DarkColors []uint32 `json:",omitempty"`
	// Pattern is the custom emoji drawn faint over the background of the
	// quotes, 0 for none.
	Pattern int64 `json:",omitempty"`
}

// PeerColorSource tells the colors peers chose. It is asked in frames.
type PeerColorSource interface {
	// PeerColor is the color of peer, a chat id; false for a peer that
	// chose none, whose color is its id's.
	PeerColor(peer int64) (PeerColor, bool)
}
