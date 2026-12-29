// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"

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
	return demoChannelPalette(), ctx.Err()
}

func (s *Store) SetChannelStyle(ctx context.Context, id int64, k model.StylePart, b model.ChannelStyle, required int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[id]
	if state == nil || state.Group() {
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
	}
	return ctx.Err()
}

func (s *Store) SetChannelWallpaper(ctx context.Context, id int64, w model.WallpaperChoice) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(w.File) > 0 {
		w.Paper = &model.ChatWallpaper{Image: w.File}
	}
	s.channelPaper = w
	return ctx.Err()
}
