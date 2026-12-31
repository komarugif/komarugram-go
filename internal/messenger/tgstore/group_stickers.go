// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func groupStickerSet(full *tg.ChannelFull) model.GroupStickerSet {
	set := full.Stickerset
	if set.ID == 0 || set.Emojis || set.Masks {
		return model.GroupStickerSet{}
	}
	return model.GroupStickerSet{Title: set.Title, Count: set.Count, Ref: model.StickerSetRef{Type: "id", ID: set.ID, AccessHash: set.AccessHash, ShortName: set.ShortName}}
}

// Most peers have no shared pack. Keep the summary only for those that do.
func (r *peerRights) setStickers(set model.GroupStickerSet) {
	r.Stickers = nil
	if set.Ref.ID != 0 {
		r.Stickers = &set
	}
}

func (s *Store) GroupStickers(chat int64) (model.GroupStickerSet, bool) {
	p := s.managePeer(s.realChat(chat))
	if p.Kind != "channel" || !p.groupMember() {
		return model.GroupStickerSet{}, false
	}
	if p.Rights.Stickers == nil {
		return model.GroupStickerSet{}, p.Rights.CanSetStickers
	}
	return *p.Rights.Stickers, p.Rights.CanSetStickers
}

func (s *Store) SetGroupStickers(ctx context.Context, chat int64, set model.GroupStickerSet) error {
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	if p.Kind != "channel" || !p.groupMember() || !p.Rights.CanSetStickers {
		return model.ErrChatInaccessible
	}
	var input tg.InputStickerSetClass = &tg.InputStickerSetEmpty{}
	if set != (model.GroupStickerSet{}) {
		if set.Ref.Type != "id" || set.Ref.ID == 0 {
			return model.ErrChatInaccessible
		}
		input, err = inputStickerSet(set.Ref)
		if err != nil {
			return err
		}
	}
	ok, err := api.ChannelsSetStickers(ctx, &tg.ChannelsSetStickersRequest{
		Channel: &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}, Stickerset: input,
	})
	if err != nil {
		return err
	}
	if !ok {
		return model.ErrChatInaccessible
	}
	c := s.history
	c.mu.Lock()
	if current, known := c.peers[chat]; known && current.groupMember() {
		current.Rights.setStickers(set)
		c.setPeer(chat, current)
	}
	c.mu.Unlock()
	s.bumpManagement(chat)
	s.changed()
	return nil
}
