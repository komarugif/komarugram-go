// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"
	"strconv"

	"komarugram/internal/messenger/model"
)

const DemoBasicGroup int64 = 14
const DemoUpgradedGroup int64 = 1000015

type managedChat struct {
	welcome     []model.Message
	welcomeRev  uint64
	nextWelcome int
	model.ChannelManage
	linksDemo    []model.ChannelInvite
	requestsDemo []model.ChannelPerson
	nextInvite   int
	roster       []model.ChannelPerson
}

func (s *Store) ManageKind(id int64) (model.ChatKind, bool) {
	switch id {
	case 8:
		return model.KindChannel, true
	case DemoBasicGroup, DemoUpgradedGroup:
		s.mu.Lock()
		defer s.mu.Unlock()
		return model.KindGroup, (s.managed[DemoUpgradedGroup] != nil) == (id == DemoUpgradedGroup)
	case DemoLargeGroup, DemoGigaAdmin, DemoGigaMember:
		s.mu.Lock()
		defer s.mu.Unlock()
		state := s.managed[id]
		return model.KindGroup, state != nil && state.Admin
	case 3, DemoForum:
		return model.KindGroup, true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.managed[id]; m != nil && m.Creator {
		if m.Group() {
			return model.KindGroup, true
		}
		return model.KindChannel, true
	}
	return 0, false
}

func (s *Store) CanManage(id int64) bool {
	_, ok := s.ManageKind(id)
	return ok
}

func (s *Store) MigratedFrom(id int64) int64 {
	if id == DemoUpgradedGroup && s.MigratedGroup(DemoBasicGroup) == id {
		return DemoBasicGroup
	}
	return 0
}

func (s *Store) MigratedGroup(id int64) int64 {
	if id != DemoBasicGroup {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.managed[DemoUpgradedGroup] != nil {
		return DemoUpgradedGroup
	}
	return 0
}

func (s *Store) MigrateGroup(ctx context.Context, id int64) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if id != DemoBasicGroup {
		return 0, model.ErrChatInaccessible
	}
	if s.managed[DemoUpgradedGroup] != nil {
		return DemoUpgradedGroup, nil
	}
	state := s.managed[id]
	if state == nil || !state.CanEdit(model.ChannelMigrate) {
		return 0, model.ErrChatInaccessible
	}
	for i, chat := range s.chats {
		if chat.ID != id {
			continue
		}
		s.initRoster(state)
		state.Kind = model.Supergroup
		state.PaidMessagesAvailable = true
		state.Style.Reply.Index, state.Style.Profile.Index = -1, -1
		state.Limits.SetGroupAppearance(model.DefaultBoostLevels(true))
		state.Rights = state.AdminMask()
		state.HiddenHistory = true
		s.managed[DemoUpgradedGroup] = state
		delete(s.managed, id)
		chat.ID = DemoUpgradedGroup
		chat.Last, chat.ReadInbox, chat.ReadOutbox, chat.Unread = model.Preview{}, 0, 0, 0
		if chat.Draft != nil {
			d := *chat.Draft
			d.ReplyTo = 0
			chat.Draft = &d
		}
		s.chats = slices.Clone(s.chats)
		s.chats[i] = chat
		if s.histories == nil {
			s.histories = make(map[int64]model.History)
		}
		s.histories[chat.ID] = model.History{Revision: 1}
		return chat.ID, nil
	}
	return 0, model.ErrChatInaccessible
}

func (s *Store) ManageRevision(id int64) uint64 {
	if id == DemoLargeGroup {
		s.mu.Lock()
		defer s.mu.Unlock()
		if state := s.managed[id]; state != nil && state.Gigagroup {
			return 1
		}
		return 0
	}
	return uint64(s.MigratedGroup(id))
}

func (s *Store) ChannelManage(ctx context.Context, id int64) (model.ChannelManage, error) {
	if !s.CanManage(id) {
		return model.ChannelManage{}, model.ErrChatInaccessible
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.managed == nil {
		s.managed = make(map[int64]*managedChat)
	}
	state := s.managed[id]
	if state == nil {
		state = new(managedChat)
		if id == 8 {
			state.ChannelManage = model.ChannelManage{
				Style: model.ChannelStyle{Reply: model.ChannelColor{Index: 3},
					Profile: model.ChannelColor{Index: 2}},
				Reactions: model.AllowedReactions{All: true, Enabled: true, Limit: 11},
				Permanent: "https://t.me/+demoMaterial", Limits: model.DefaultChannelLimits(),
				Title: "Material Design", About: "Design systems, components and motion.",
				Creator: true, Rights: model.AdminVisible, Level: 6, Members: 15320, Admins: 2,
				Requests: 2, Kicked: 18, Links: 4, CanViewMembers: true, Signatures: true,
			}
		} else {
			for _, c := range s.chats {
				if c.ID == id {
					state.ChannelManage = model.ChannelManage{
						Kind: model.Supergroup, Creator: true, Admin: true, Title: c.Title, Members: c.Members, Admins: 2, Requests: 2,
						PaidMessagesAvailable: id != DemoBasicGroup, Forum: c.Forum, CanViewMembers: true, Limits: model.DefaultChannelLimits(),
						About:     "Здесь обсуждаем задачи, делимся идеями и планируем релизы.",
						Reactions: model.AllowedReactions{All: true, Enabled: true},
						Permanent: "https://t.me/+demoGroup" + strconv.FormatInt(id, 10),
					}
					state.Style.Reply.Index, state.Style.Profile.Index = -1, -1
					state.Limits.SetGroupAppearance(model.DefaultBoostLevels(true))
					state.Rights = state.AdminMask()
					state.Kicked = 19
					state.Restricted = 3
					state.Restrictions.Flags = model.RestrictPolls
					if id == DemoBasicGroup {
						state.Kind = model.BasicGroup
						state.Restricted, state.Kicked = 0, 0
						state.HiddenHistory = true
						state.Rights = model.BasicAdminRights | model.AdminGrant
					}
					if id == 3 {
						for _, channel := range s.chats {
							if channel.ID == 4 {
								state.Discussion.Chat = channel
								state.Linked, state.JoinToSend = true, true
								break
							}
						}
					}
					if c.Forum {
						state.StarsPerMessage = 25
						state.ForumTabs = true
						state.Restrictions.Flags = model.RestrictInfo | model.RestrictPin | model.RestrictInvite
					}
					break
				}
			}
			if state.Title == "" {
				return model.ChannelManage{}, model.ErrChatInaccessible
			}
		}
		state.CanSetStickers = state.Kind == model.Supergroup && state.Creator
		s.managed[id] = state
		s.initInvites(state)
	}
	m := state.ChannelManage
	if m.Kind == model.Supergroup {
		m.BoostsToLift = s.boosted().toLift[id]
		if status := s.boosted().chats[id]; status != nil {
			m.Level, state.Level = status.Level, status.Level
		}
	}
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
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[id]
	if state == nil || k == model.ChannelMigrate || !state.CanEdit(k) {
		return model.ErrChatInaccessible
	}
	switch k {
	case model.ChannelLink:
		if state.Group() && b.Discussion.Chat.ID != 0 {
			return model.ErrChatInaccessible
		}
	case model.ChannelPermissions:
		r, ok := state.MergePermissions(state.Restrictions, b.Restrictions, false)
		if !ok {
			return model.ErrChatInaccessible
		}
		b.Restrictions = r
	case model.ChannelGroupPrice:
		if b.StarsPerMessage < 0 || b.StarsPerMessage > state.Limits.PriceMax {
			return model.ErrChatInaccessible
		}
	case model.ChannelSlowMode:
		if !model.ValidSlowMode(b.SlowMode) {
			return model.ErrChatInaccessible
		}
	case model.ChannelBoosts:
		if b.BoostsToLift < 0 || b.BoostsToLift > model.MaxBoostsToLift {
			return model.ErrChatInaccessible
		}
		s.boosted().toLift[id] = b.BoostsToLift
	}
	state.Accept(k, b)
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
	if k == model.ChannelTitle || k == model.ChannelForum {
		s.chats = slices.Clone(s.chats)
		for i := range s.chats {
			if s.chats[i].ID == id {
				s.chats[i].Title = state.Title
				s.chats[i].Forum = state.Forum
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
	if a.All && !m.Group() {
		a.Selected = slices.Clone(a.Standard)
	}
	return a, err
}

func (s *Store) SetAllowedReactions(ctx context.Context, id int64, a model.AllowedReactions) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a.Selected = slices.Clone(a.Selected)
	state := s.managed[id]
	if state == nil || !state.Can(model.AdminInfo) || state.Group() && a.Paid {
		return model.ErrChatInaccessible
	}
	state.Reactions = a
	return ctx.Err()
}
