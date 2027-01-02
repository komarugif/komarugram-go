// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"strings"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

func basicReactions(f *tg.ChatFull, max int) model.AllowedReactions {
	a := managedReactions(&tg.ChannelFull{AvailableReactions: f.AvailableReactions, ReactionsLimit: f.ReactionsLimit}, max)
	a.Paid = false
	return a
}

func (s *Store) readBasicGroup(ctx context.Context, api *tg.Client, id, chat int64, membersOnly bool) (model.GroupRoster, error) {
	var result model.GroupRoster
	rev := s.ManageRevision(id)
	data, err := api.MessagesGetFullChat(ctx, chat)
	if err != nil {
		return result, err
	}
	s.rememberPeers(data.Users, data.Chats)
	f, ok := data.FullChat.(*tg.ChatFull)
	if !ok || f.ID != chat {
		return result, model.ErrChatInaccessible
	}
	p := s.managePeer(id)
	m, ok := p.management()
	if membersOnly {
		ok = p.groupMember()
	}
	if !ok {
		return result, model.ErrChatInaccessible
	}
	m.Limits = s.manageLimits()
	m.About, m.Requests, m.CanSetUsername = f.About, f.RequestsPending, f.CanSetUsername
	m.Reactions = basicReactions(f, m.Limits.ReactionMax)
	access := memberAccess{revision: rev}
	var participants []tg.ChatParticipantClass
	switch list := f.Participants.(type) {
	case *tg.ChatParticipants:
		if list.ChatID == chat {
			participants = list.Participants
			m.CanViewMembers, access.view = true, true
			m.Members = len(participants)
		}
	case *tg.ChatParticipantsForbidden:
		if list.ChatID == chat && list.SelfParticipant != nil {
			participants = []tg.ChatParticipantClass{list.SelfParticipant}
		}
	}
	for _, raw := range participants {
		a := model.ChannelPerson{Member: true}
		var user, by int64
		switch v := raw.(type) {
		case *tg.ChatParticipantCreator:
			user, a.Rank, a.Admin, a.Owner, a.Rights = v.UserID, v.Rank, true, true, model.BasicAdminRights|model.AdminGrant
		case *tg.ChatParticipantAdmin:
			user, a.Rank, a.Date, by = v.UserID, v.Rank, v.Date, v.InviterID
			a.Admin, a.CanEdit, a.Rights = true, m.Creator, model.BasicAdminRights
		case *tg.ChatParticipant:
			user, a.Rank, a.Date = v.UserID, v.Rank, v.Date
		default:
			continue
		}
		a.Chat = s.personChat(user)
		a.Self = user == s.Me().ID || s.managePeer(user).Rights.Self
		if a.Admin {
			m.Admins++
		}
		if by != 0 {
			a.By = s.managePeer(by).Name
		}
		if a.Self {
			result.Self = a
		}
		if access.view {
			access.basic = append(access.basic, a)
		}
	}
	c := s.history
	c.mu.Lock()
	if c.manageView == nil {
		c.manageView = map[int64]memberAccess{}
	}
	c.manageView[id] = access
	c.mu.Unlock()
	if !membersOnly {
		s.manageInvites(ctx, api, p, f.ExportedInvite, &m)
	}
	result.Group = m
	return result, nil
}

// The basic roster is a single snapshot. Typing in search never fetches a
// page of participants or searches Telegram's global directory.
func (s *Store) basicPeople(ctx context.Context, id int64, kind model.PeopleKind, q string, offset int) (model.PeoplePage, error) {
	page := model.PeoplePage{Max: 200}
	if offset < 0 {
		return page, model.ErrChatInaccessible
	}
	c := s.history
	c.mu.Lock()
	access, loaded := c.manageView[id]
	stale := !loaded || access.revision != c.manageRev[id]
	c.mu.Unlock()
	if stale {
		var err error
		if kind == model.Subscribers {
			_, err = s.GroupRoster(ctx, id)
		} else {
			_, err = s.ChannelManage(ctx, id)
		}
		if err != nil {
			return page, err
		}
		c.mu.Lock()
		access = c.manageView[id]
		c.mu.Unlock()
	}
	m, ok := c.peopleAccess(id, kind == model.Subscribers)
	if !ok || !m.CanList(kind) {
		return page, model.ErrChatInaccessible
	}
	if offset != 0 {
		return page, nil
	}
	q = strings.ToLower(strings.TrimSpace(q))
	matches := func(chat model.Chat) bool {
		return strings.Contains(strings.ToLower(chat.Title), q) || q != "" && strings.Contains(strings.ToLower(s.Username(chat.ID)), q)
	}
	seen := make(map[int64]bool)
	for _, a := range access.basic {
		seen[a.Chat.ID] = true
		if kind != model.Invite && (kind != model.Administrators || a.Admin) && matches(a.Chat) {
			page.People = append(page.People, a)
		}
	}
	if kind == model.Invite || kind == model.Promote && q != "" {
		for _, chat := range s.Chats() {
			if chat.Kind == model.KindUser && !seen[chat.ID] && chat.ID != s.Me().ID && matches(chat) {
				page.People = append(page.People, model.ChannelPerson{Chat: chat})
			}
		}
	}
	page.Offset = len(page.People)
	return page, ctx.Err()
}

func (s *Store) changeBasicPerson(ctx context.Context, api *tg.Client, id int64, chat, peer peerRecord, a model.ChannelPerson, action model.PersonAction, r model.AdminRights) error {
	if peer.Kind != "user" {
		return model.ErrChatInaccessible
	}
	allowed := func(k model.PersonAction) bool {
		m, ok := s.managePeer(id).management()
		return ok && m.Kind == model.BasicGroup && m.Allows(a, k)
	}
	add := func() error {
		if !allowed(model.InviteSubscriber) {
			return model.ErrChatInaccessible
		}
		added, err := api.MessagesAddChatUser(ctx, &tg.MessagesAddChatUserRequest{ChatID: chat.ID, UserID: peer.inputUser()})
		if err != nil {
			return err
		}
		if err = s.channelChanged(ctx, id, added.Updates, nil); err != nil {
			return err
		}
		s.bumpManagement(id)
		if len(added.MissingInvitees) != 0 {
			return model.ErrInviteMissing
		}
		a.Member = true
		return nil
	}
	if !allowed(action) {
		return model.ErrChatInaccessible
	}
	var updates tg.UpdatesClass
	var err error
	switch action {
	case model.InviteSubscriber:
		return add()
	case model.BanSubscriber:
		updates, err = api.MessagesDeleteChatUser(ctx, &tg.MessagesDeleteChatUserRequest{ChatID: chat.ID, UserID: peer.inputUser()})
	case model.GrantAdmin, model.RemoveAdmin:
		if action == model.GrantAdmin && r|model.AdminOther != model.BasicAdminRights {
			return model.ErrChatInaccessible
		}
		req := &tg.MessagesEditChatAdminRequest{ChatID: chat.ID, UserID: peer.inputUser(), IsAdmin: action == model.GrantAdmin}
		_, err = api.MessagesEditChatAdmin(ctx, req)
		if req.IsAdmin && tgerr.Is(err, "USER_NOT_PARTICIPANT") {
			a.Member = false
			if err = add(); err != nil {
				return err
			}
			if !allowed(action) {
				return model.ErrChatInaccessible
			}
			_, err = api.MessagesEditChatAdmin(ctx, req)
		}
	default:
		return model.ErrChatInaccessible
	}
	if err = s.channelChanged(ctx, id, updates, err); err != nil {
		return err
	}
	s.bumpManagement(id)
	return nil
}
