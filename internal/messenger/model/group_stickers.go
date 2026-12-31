// SPDX-License-Identifier: Unlicense OR MIT

package model

import "context"

// GroupStickerSet is the summary supplied by channelFull. The documents
// are loaded on demand, separately from the account's installed packs.
type GroupStickerSet struct {
	Ref   StickerSetRef
	Title string
	Count int
}

type GroupStickerStore interface {
	StickerSetStore
	// GroupStickers reads the last known set and can_set_stickers. Topics
	// use the parent group's set, including for non-admin members.
	GroupStickers(chat int64) (GroupStickerSet, bool)
	SetGroupStickers(context.Context, int64, GroupStickerSet) error
}
