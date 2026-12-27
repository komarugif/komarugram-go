// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"komarugram/internal/messenger/model"
	"slices"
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
		s.managed = &model.ChannelManage{Limits: model.DefaultChannelLimits(), Title: "Material Design", About: "Design systems, components and motion.", Creator: true, Rights: model.AdminVisible, Level: 6, Members: 15320, Admins: 2, Requests: 2, Kicked: 1, Links: 4, CanViewMembers: true, Signatures: true}
	}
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
	if k == model.ChannelTitle {
		for i := range s.chats {
			if s.chats[i].ID == id {
				s.chats[i].Title = b.Title
			}
		}
	}
	return nil
}
