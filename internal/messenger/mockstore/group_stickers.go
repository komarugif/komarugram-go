// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"

	"komarugram/internal/messenger/model"
)

func (s *Store) GroupStickers(chat int64) (model.GroupStickerSet, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if chat <= forumThreadBase {
		chat = (forumThreadBase - chat) / 1000
	}
	if m := s.managed[chat]; m != nil {
		return m.Stickers, m.CanSetStickers
	}
	return model.GroupStickerSet{}, chat == 3 || chat == DemoForum
}

func (s *Store) SetGroupStickers(ctx context.Context, chat int64, set model.GroupStickerSet) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.managed[chat]
	if m == nil || !m.CanSetStickers || m.Kind != model.Supergroup {
		return model.ErrChatInaccessible
	}
	m.Stickers = set
	return nil
}

func (s *Store) GroupEmoji(chat int64) (model.GroupStickerSet, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if chat <= forumThreadBase {
		chat = (forumThreadBase - chat) / 1000
	}
	if m := s.managed[chat]; m != nil {
		return m.EmojiSet, m.Kind == model.Supergroup && m.CanEditLook()
	}
	return model.GroupStickerSet{}, false
}

func (s *Store) SetGroupEmoji(ctx context.Context, chat int64, set model.GroupStickerSet) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.managed[chat]
	if m == nil || m.Kind != model.Supergroup || !m.CanEditLook() {
		return model.ErrChatInaccessible
	}
	if set.Ref.ID != 0 && m.Level < m.Limits.EmojiPack {
		return model.ChannelLevelRequired(m.Limits.EmojiPack)
	}
	m.EmojiSet = set
	return nil
}
