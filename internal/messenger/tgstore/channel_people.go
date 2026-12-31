// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"strings"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

func telegramAdmin(r model.AdminRights) tg.ChatAdminRights {
	var a tg.ChatAdminRights
	for i, flag := range []*bool{&a.ChangeInfo, &a.ManageWelcomeMessages, &a.PostMessages, &a.EditMessages, &a.DeleteMessages, &a.PostStories, &a.EditStories, &a.DeleteStories, &a.InviteUsers, &a.ManageCall, &a.ManageDirectMessages, &a.AddAdmins, &a.BanUsers, &a.Anonymous, &a.ManageRanks, &a.ManageTopics, &a.PinMessages, &a.ManageLinkedPeers, &a.Other} {
		*flag = r&(1<<i) != 0
	}
	return a
}

// personChat is who id is, for a list of people: the account itself is there
// under its name, not as the Saved Messages its chat is.
func (s *Store) personChat(id int64) model.Chat {
	p := s.managePeer(id)
	c := model.Chat{ID: id, Title: p.Name, Kind: model.KindUser}
	if p.Kind == "channel" {
		c.Kind = model.KindChannel
		if !p.Rights.Broadcast {
			c.Kind = model.KindGroup
		}
	}
	c = p.withMetadata(c)
	if me := s.Me(); p.Rights.Self || id == me.ID {
		c.Kind, c.Title, c.Badges = model.KindUser, p.Name, me.Badges
		if c.Title == "" {
			c.Title = me.Name()
		}
	}
	return c
}

func (s *Store) participant(raw tg.ChannelParticipantClass) model.ChannelPerson {
	p := model.ChannelPerson{Member: true}
	var id, by int64
	switch x := raw.(type) {
	case *tg.ChannelParticipantCreator:
		id = x.UserID
		p.Rank = x.Rank
		p.Owner = true
		p.Admin = true
		p.Rights = adminRights(x.AdminRights)
	case *tg.ChannelParticipantAdmin:
		id = x.UserID
		p.Admin = true
		p.Rank = x.Rank
		p.Self = x.Self
		p.CanEdit = x.CanEdit
		p.Rights = adminRights(x.AdminRights)
		by = x.PromotedBy
	case *tg.ChannelParticipant:
		id = x.UserID
		p.Rank = x.Rank
		p.Date = x.Date
	case *tg.ChannelParticipantSelf:
		id = x.UserID
		p.Rank = x.Rank
		p.Self = true
	case *tg.ChannelParticipantLeft:
		id = peerID(x.Peer)
		p.Member = false
	case *tg.ChannelParticipantBanned:
		id = peerID(x.Peer)
		p.Rank, p.Date = x.Rank, x.Date
		p.Restrictions = groupRestrictions(x.BannedRights)
		p.Banned = x.BannedRights.ViewMessages
		p.Restricted = !p.Banned && p.Restrictions.Flags != 0
		p.Member = !p.Banned && !x.Left
		by = x.KickedBy
	}
	p.Self = p.Self || id == s.Me().ID
	p.Chat = s.personChat(id)
	if by != 0 {
		p.By = s.managePeer(by).Name
	}
	return p
}

func (s *Store) People(ctx context.Context, id int64, kind model.PeopleKind, q string, offset int) (page model.PeoplePage, err error) {
	m, ok := s.history.peopleAccess(id, kind == model.Subscribers)
	if ok && m.Kind == model.BasicGroup {
		return s.basicPeople(ctx, id, kind, q, offset)
	}
	if !ok || !m.CanList(kind) || offset < 0 {
		return page, model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return page, err
	}
	defer done()
	channel := &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}
	page.Max = 200
	if m.Group() {
		page.Max = 200000
	}
	if kind == model.Subscribers && offset == 0 && q == "" && m.CanAddMembers() && s.CanManage(id) {
		if cfg, e := api.HelpGetConfig(ctx); e == nil {
			if m.Group() && cfg.MegagroupSizeMax > 0 {
				page.Max = cfg.MegagroupSizeMax
			} else if !m.Group() && cfg.ChatSizeMax > 0 {
				page.Max = cfg.ChatSizeMax
			}
		}
	}
	var filter tg.ChannelParticipantsFilterClass = &tg.ChannelParticipantsRecent{}
	switch kind {
	case model.Administrators:
		filter = &tg.ChannelParticipantsAdmins{}
	case model.Exceptions:
		filter = &tg.ChannelParticipantsBanned{Q: q}
	case model.Blacklist:
		filter = &tg.ChannelParticipantsKicked{Q: q}
	default:
		if q != "" {
			filter = &tg.ChannelParticipantsSearch{Q: q}
		}
	}
	var seen = map[int64]bool{}
	if kind != model.Invite {
		limit := 200
		if offset == 0 {
			limit = 16
		}
		res, e := api.ChannelsGetParticipants(ctx, &tg.ChannelsGetParticipantsRequest{Channel: channel, Filter: filter, Limit: limit, Offset: offset})
		if e != nil {
			return page, e
		}
		if data, ok := res.(*tg.ChannelsChannelParticipants); ok {
			s.rememberPeers(data.Users, data.Chats)
			page.Offset = offset + len(data.Participants)
			page.More = page.Offset > offset
			for _, part := range data.Participants {
				item := s.participant(part)
				seen[item.Chat.ID] = true
				if item.Chat.ID == 0 || kind == model.Administrators && !strings.Contains(strings.ToLower(item.Chat.Title), strings.ToLower(q)) {
					continue
				}
				page.People = append(page.People, item)
			}
		}
	}
	if offset == 0 && (kind == model.Promote || kind == model.Invite) && (!m.Group() || m.CanAddMembers()) {
		if q == "" && kind == model.Invite {
			for _, c := range s.Chats() {
				if c.Kind == model.KindUser && c.ID != s.Me().ID {
					page.People = append(page.People, model.ChannelPerson{Chat: c})
				}
			}
		} else if q != "" {
			res, e := api.ContactsSearch(ctx, &tg.ContactsSearchRequest{Q: q, Limit: 50})
			if e != nil {
				return page, e
			}
			s.rememberPeers(res.Users, res.Chats)
			for _, raw := range res.Users {
				if u, ok := raw.(*tg.User); ok && !u.Self && !u.Deleted && !seen[u.ID] {
					page.People = append(page.People, model.ChannelPerson{Chat: s.personChat(u.ID)})
				}
			}
		}
	}
	return page, nil
}

func (s *Store) ChannelPerson(ctx context.Context, id int64, c model.Chat) (person model.ChannelPerson, err error) {
	m, ok := s.managePeer(id).management()
	if !ok || m.Group() && !m.CanAddMembers() && !m.Can(model.AdminGrant) {
		return person, model.ErrChatInaccessible
	}
	return s.lookupParticipant(ctx, id, c, m)
}

func (s *Store) lookupParticipant(ctx context.Context, id int64, c model.Chat, m model.ChannelManage) (person model.ChannelPerson, err error) {
	peer := s.managePeer(c.ID)
	if m.Kind == model.BasicGroup {
		people, e := s.basicPeople(ctx, id, model.Subscribers, "", 0)
		if e != nil {
			return person, e
		}
		for _, item := range people.People {
			if item.Chat.ID == c.ID {
				return item, nil
			}
		}
		if peer.Kind != "user" {
			return person, model.ErrChatInaccessible
		}
		return model.ChannelPerson{Chat: c, Self: peer.Rights.Self || c.ID == s.Me().ID}, nil
	}
	if peer.ID == 0 {
		return person, model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return person, err
	}
	defer done()
	res, err := api.ChannelsGetParticipant(ctx, &tg.ChannelsGetParticipantRequest{Channel: &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}, Participant: peer.input()})
	if tgerr.Is(err, "USER_NOT_PARTICIPANT") {
		return model.ChannelPerson{Chat: c}, nil
	}
	if err != nil {
		return person, err
	}
	s.rememberPeers(res.Users, res.Chats)
	return s.participant(res.Participant), nil
}

func (s *Store) ChangePerson(ctx context.Context, id int64, person model.ChannelPerson, a model.PersonAction, r model.AdminRights) error {
	c, ok := s.managePeer(id).management()
	peer := s.managePeer(person.Chat.ID)
	if !ok || !c.Allows(person, a) || peer.ID == 0 || peer.Rights.Self || person.Chat.ID == s.Me().ID {
		return model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return err
	}
	defer done()
	if c.Kind == model.BasicGroup {
		return s.changeBasicPerson(ctx, api, id, p, peer, person, a, r)
	}
	ch := &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}
	var updates tg.UpdatesClass
	switch a {
	case model.GrantAdmin, model.RemoveAdmin:
		var flags tg.ChatAdminRights
		if a == model.GrantAdmin {
			flags = telegramAdmin(c.AdminGrantFor(person, r))
		}
		req := &tg.ChannelsEditAdminRequest{Channel: ch, UserID: peer.inputUser(), AdminRights: flags}
		if c.Group() && a == model.RemoveAdmin {
			req.SetRank("")
		}
		updates, err = api.ChannelsEditAdmin(ctx, req)
	case model.BanSubscriber, model.UnbanSubscriber, model.ClearException:
		ban := tg.ChatBannedRights{ViewMessages: a == model.BanSubscriber}
		if c.Group() && a == model.BanSubscriber {
			restrictions := person.Restrictions
			restrictions.Flags |= model.RestrictView
			restrictions.Until = 0 // Removal is permanent, even after a timed restriction.
			ban = telegramRestrictions(restrictions)
		}
		updates, err = api.ChannelsEditBanned(ctx, &tg.ChannelsEditBannedRequest{Channel: ch, Participant: peer.input(), BannedRights: ban})
	case model.InviteSubscriber:
		res, e := api.ChannelsInviteToChannel(ctx, &tg.ChannelsInviteToChannelRequest{Channel: ch, Users: []tg.InputUserClass{peer.inputUser()}})
		if e != nil {
			return e
		}
		if err = s.channelChanged(ctx, id, res.Updates, nil); err != nil {
			return err
		}
		if len(res.MissingInvitees) > 0 {
			return model.ErrInviteMissing
		}
		return nil
	}
	return s.channelChanged(ctx, id, updates, err)
}

func (s *Store) SetGroupOption(ctx context.Context, id int64, k model.GroupOption, on bool) error {
	m, ok := s.history.peopleAccess(id, false)
	m.Limits = s.manageLimits()
	if !ok || !m.CanSetGroupOption(k, on) {
		return model.ErrChatInaccessible
	}
	ctx, api, peer, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return err
	}
	defer done()
	ch := &tg.InputChannel{ChannelID: peer.ID, AccessHash: peer.Hash}
	var updates tg.UpdatesClass
	switch k {
	case model.HideMembers:
		updates, err = api.ChannelsToggleParticipantsHidden(ctx, &tg.ChannelsToggleParticipantsHiddenRequest{Channel: ch, Enabled: on})
	case model.AggressiveAntiSpam:
		updates, err = api.ChannelsToggleAntiSpam(ctx, &tg.ChannelsToggleAntiSpamRequest{Channel: ch, Enabled: on})
	default:
		return model.ErrChatInaccessible
	}
	if err = s.channelChanged(ctx, id, updates, err); err != nil {
		return err
	}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if v, ok := c.manageView[id]; ok {
		if k == model.HideMembers {
			v.hidden = on
		} else {
			v.antiSpam = on
		}
		c.manageView[id] = v
	}
	return nil
}

// SetMemberTag rechecks the target (an admin may have been promoted while
// the editor was open) and our own rights before issuing the write.
func (s *Store) SetMemberTag(ctx context.Context, id int64, a model.ChannelPerson, tag string) error {
	group := s.managePeer(id)
	m, manage := group.management()
	self := a.Chat.ID == s.Me().ID && a.Chat.ID != 0
	if !group.groupMember() || (!self && !manage) || a.Self != self || !m.CanEditTag(a) || tag != strings.TrimSpace(model.FilterMemberTag(tag)) {
		return model.ErrChatInaccessible
	}
	var target model.ChannelPerson
	var err error
	if self {
		target, err = s.ownParticipant(ctx, id, m)
	} else {
		target, err = s.lookupParticipant(ctx, id, a.Chat, m)
	}
	if err != nil {
		return err
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return err
	}
	defer done()
	group = s.managePeer(id)
	m, manage = group.management()
	if !group.groupMember() || (!self && !manage) || target.Chat.ID != a.Chat.ID || target.Self != self || !m.CanEditTag(target) {
		return model.ErrChatInaccessible
	}
	var participant tg.InputPeerClass = &tg.InputPeerSelf{}
	if !self {
		peer := s.managePeer(a.Chat.ID)
		if peer.Kind != "user" || peer.ID == 0 || peer.Rights.Self {
			return model.ErrChatInaccessible
		}
		participant = peer.input()
	}
	updates, err := api.MessagesEditChatParticipantRank(ctx, &tg.MessagesEditChatParticipantRankRequest{
		Peer: p.input(), Participant: participant, Rank: tag,
	})
	if err = s.channelChanged(ctx, id, updates, err); err != nil {
		return err
	}
	if m.Kind == model.BasicGroup {
		s.bumpManagement(id)
	}
	return nil
}
