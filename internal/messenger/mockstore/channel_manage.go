// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"

	"komarugram/internal/messenger/model"
)

func (s *Store) CanManage(id int64) bool     { return id == 8 }
func (s *Store) ManageRevision(int64) uint64 { return 0 }
func (s *Store) ChannelManage(ctx context.Context, id int64) (model.ChannelManage, error) {
	if id != 8 {
		return model.ChannelManage{}, model.ErrChatInaccessible
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.managed == nil {
		s.managed = &model.ChannelManage{
			Style: model.ChannelStyle{Reply: model.ChannelColor{Index: 3},
				Profile: model.ChannelColor{Index: 2}},
			Reactions: model.AllowedReactions{All: true, Enabled: true, Limit: 11},
			Permanent: "https://t.me/+demoMaterial", Limits: model.DefaultChannelLimits(),
			Title: "Material Design", About: "Design systems, components and motion.",
			Creator: true, Rights: model.AdminVisible, Level: 6, Members: 15320, Admins: 2,
			Requests: 2, Kicked: 18, Links: 4, CanViewMembers: true, Signatures: true,
		}
	}
	s.initInvites()
	m := *s.managed
	m.Names = slices.Clone(s.channelUsernames(id))
	for _, n := range m.Names {
		if !n.Collectible && n.Active {
			m.Username = n.Name
		}
	}
	return m, ctx.Err()
}

func (s *Store) SaveChannel(ctx context.Context, id int64, k model.ChannelEdit, b model.ChannelManage) error {
	if _, err := s.ChannelManage(ctx, id); err != nil {
		return err
	}
	if k == model.ChannelPhoto {
		return s.SetProfilePhoto(ctx, id, b.Photo, nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.managed.Accept(k, b)
	switch k {
	case model.ChannelToggleName:
		for i, n := range s.usernames[id] {
			if n.Name == b.Toggle.Name {
				s.usernames[id][i] = b.Toggle
			}
		}
	case model.ChannelDeactivate, model.ChannelOrder:
		s.usernames[id] = slices.Clone(b.Names)
	case model.ChannelUsername:
		names := slices.DeleteFunc(s.usernames[id], func(n model.Username) bool { return !n.Collectible })
		if b.Username != "" {
			names = slices.Insert(names, 0, model.Username{Name: b.Username, Active: true})
		}
		s.usernames[id] = names
	}
	if k == model.ChannelTitle {
		for i := range s.chats {
			if s.chats[i].ID == id {
				s.chats[i].Title = b.Title
			}
		}
	}
	return nil
}

func (s *Store) CheckChannelName(ctx context.Context, id int64, name string) error {
	switch name {
	case "taken":
		return model.ErrUsernameTaken
	case "invalid":
		return model.ErrUsernameInvalid
	case "fragment":
		return model.ErrNameForSale
	case "toomany":
		return model.ErrPublicLimit
	}
	return ctx.Err()
}

func (s *Store) PublicChannels(ctx context.Context, id int64) ([]model.PublicChannel, error) {
	return []model.PublicChannel{{Chat: model.Chat{ID: 8, Title: "Material Design", Kind: model.KindChannel}, Username: "material_design"}}, ctx.Err()
}

func (s *Store) HasChannelInvites(ctx context.Context, id int64) (bool, error) {
	return true, ctx.Err()
}

func (s *Store) AllowedReactions(ctx context.Context, id int64) (model.AllowedReactions, error) {
	m, err := s.ChannelManage(ctx, id)
	a := m.Reactions
	a.Standard, _, _ = s.ChatReactions(id)
	if a.All {
		a.Selected = slices.Clone(a.Standard)
	}
	return a, err
}

func (s *Store) SetAllowedReactions(ctx context.Context, id int64, a model.AllowedReactions) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a.Selected = slices.Clone(a.Selected)
	s.managed.Reactions = a
	return ctx.Err()
}
