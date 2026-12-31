// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"

	"komarugram/internal/messenger/model"
)

func demoChannelPalette() model.ChannelPalette {
	p := model.ChannelPalette{Backgrounds: []int64{1, 2, 3}, Statuses: []int64{1, 2, 3}, Restricted: []int64{4}, Fallback: map[int64]string{1: "💎", 2: "🌱", 3: "🔥"}}
	for i, rgb := range []uint32{0xb64269, 0xb2752f, 0x457dd7, 0x459959, 0x8c52bd, 0x1f8d9f, 0xd64638, 0xc45c95} {
		opt := model.ColorOption{Color: model.PeerColor{Index: i, Colors: []uint32{rgb}}, Level: max(0, i*2-5)}
		p.Profile = append(p.Profile, opt)
		p.Reply = append(p.Reply, opt)
	}
	return p
}

func (s *Store) ChannelPalette(ctx context.Context, id int64) (model.ChannelPalette, error) {
	m, err := s.ChannelManage(ctx, id)
	if err != nil {
		return model.ChannelPalette{}, err
	}
	if !m.CanEditLook() {
		return model.ChannelPalette{}, model.ErrChatInaccessible
	}
	p := demoChannelPalette()
	if m.Group() {
		p.Reply = nil
	}
	return p, nil
}

func (s *Store) SetChannelStyle(ctx context.Context, id int64, k model.StylePart, b model.ChannelStyle, required int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[id]
	if state == nil || !state.CanEditLook() || state.Group() && k == model.ReplyStyle {
		return model.ErrChatInaccessible
	}
	if state.Level < required {
		return model.ChannelLevelRequired(required)
	}
	switch k {
	case model.ReplyStyle:
		state.Style.Reply = b.Reply
	case model.ProfileStyle:
		state.Style.Profile = b.Profile
	case model.StatusStyle:
		state.Style.Status, state.Style.Gift = b.Status, b.Gift
		s.chats = slices.Clone(s.chats)
		for i := range s.chats {
			if s.chats[i].ID == id {
				s.chats[i].Badges.EmojiStatus = b.Status
				break
			}
		}
	default:
		return model.ErrChatInaccessible
	}
	return nil
}

func (s *Store) SetChannelWallpaper(ctx context.Context, id int64, w model.WallpaperChoice) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.managed[id]
	if m == nil || !m.CanEditLook() {
		return model.ErrChatInaccessible
	}
	level := 0
	if w.Theme != "" {
		level = m.Limits.Wallpaper
	} else if w.Paper != nil || len(w.File) > 0 {
		level = m.Limits.CustomWallpaper
	}
	if level > m.Level {
		return model.ChannelLevelRequired(level)
	}
	if len(w.File) > 0 {
		w.Paper = &model.ChatWallpaper{Image: w.File}
	}
	if s.channelPaper == nil {
		s.channelPaper = make(map[int64]model.WallpaperChoice)
		s.paperRevision = make(map[int64]uint64)
	}
	s.channelPaper[id] = w
	s.paperRevision[id]++
	return nil
}

func (s *Store) ChatThemeRevision(chat int64) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.paperRevision[chat]
}
