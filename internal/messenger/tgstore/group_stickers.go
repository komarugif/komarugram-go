// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func groupStickerSet(full *tg.ChannelFull) model.GroupStickerSet {
	return groupPack(full.Stickerset, false)
}

func groupEmojiSet(full *tg.ChannelFull) model.GroupStickerSet {
	return groupPack(full.Emojiset, true)
}

func groupPack(set tg.StickerSet, emoji bool) model.GroupStickerSet {
	if set.ID == 0 || set.Emojis != emoji || set.Masks {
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

func (r *peerRights) setGroupEmoji(set model.GroupStickerSet) {
	r.EmojiSet = nil
	if set.Ref.ID != 0 {
		r.EmojiSet = &set
	}
}

func (s *Store) GroupEmoji(chat int64) (model.GroupStickerSet, bool) {
	p := s.managePeer(s.realChat(chat))
	if p.Kind != "channel" || !p.groupMember() {
		return model.GroupStickerSet{}, false
	}
	m, managed := p.management()
	edit := managed && m.CanEditLook()
	if p.Rights.EmojiSet == nil {
		return model.GroupStickerSet{}, edit
	}
	return *p.Rights.EmojiSet, edit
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
	return s.setGroupPack(ctx, chat, set, false)
}

func (s *Store) SetGroupEmoji(ctx context.Context, chat int64, set model.GroupStickerSet) error {
	return s.setGroupPack(ctx, chat, set, true)
}

func (s *Store) setGroupPack(ctx context.Context, chat int64, set model.GroupStickerSet, emoji bool) error {
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	allowed := p.Rights.CanSetStickers
	if emoji {
		m, managed := p.management()
		allowed = managed && m.CanEditLook()
	}
	if p.Kind != "channel" || !p.groupMember() || !allowed {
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
	ch := &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}
	var ok bool
	if emoji {
		if level := s.boostConfig().group.EmojiPack; set.Ref.ID != 0 && level > 0 {
			if err := requireChannelLevel(ctx, api, p, level); err != nil {
				return err
			}
		}
		ok, err = api.ChannelsSetEmojiStickers(ctx, &tg.ChannelsSetEmojiStickersRequest{Channel: ch, Stickerset: input})
	} else {
		ok, err = api.ChannelsSetStickers(ctx, &tg.ChannelsSetStickersRequest{Channel: ch, Stickerset: input})
	}
	if err != nil {
		return err
	}
	if !ok {
		return model.ErrChatInaccessible
	}
	c := s.history
	c.mu.Lock()
	if current, known := c.peers[chat]; known && current.groupMember() {
		if emoji {
			current.Rights.setGroupEmoji(set)
		} else {
			current.Rights.setStickers(set)
		}
		c.setPeer(chat, current)
	}
	c.mu.Unlock()
	s.bumpManagement(chat)
	s.changed()
	return nil
}
