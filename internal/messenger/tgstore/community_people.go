// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func (s *Store) CommunityRequests(ctx context.Context, id int64, offset string) (model.CommunityRequests, error) {
	var page model.CommunityRequests
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return page, err
	}
	defer done()
	if !s.Community(id).Can(model.AdminLinked) {
		return page, model.ErrChatInaccessible
	}
	res, err := api.CommunitiesGetPeerLinkRequests(ctx, &tg.CommunitiesGetPeerLinkRequestsRequest{Community: p.communityInput(), Offset: offset, Limit: 50})
	if err != nil {
		return page, err
	}
	s.rememberPeers(res.Users, res.Chats)
	page.Next, page.Total = res.NextOffset, res.TotalCount
	for _, req := range res.Requests {
		c := s.personChat(peerID(req.Peer))
		if s.managePeer(c.ID).Rights.Bot {
			c.Kind = model.KindBot
		}
		page.Requests = append(page.Requests, model.CommunityRequest{Chat: c, By: s.personChat(req.RequestedBy).Title, Hidden: !req.Visible})
	}
	return page, nil
}

func (s *Store) DecideCommunityRequest(ctx context.Context, id, chat int64, reject bool) error {
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return err
	}
	defer done()
	if !s.Community(id).Can(model.AdminLinked) {
		return model.ErrChatInaccessible
	}
	var ok bool
	if chat == 0 {
		ok, err = api.CommunitiesToggleAllPeerLinkRequestApproval(ctx, &tg.CommunitiesToggleAllPeerLinkRequestApprovalRequest{Community: p.communityInput(), Reject: reject})
	} else {
		peer := s.managePeer(chat)
		if peer.ID == 0 {
			return model.ErrChatInaccessible
		}
		ok, err = api.CommunitiesTogglePeerLinkRequestApproval(ctx, &tg.CommunitiesTogglePeerLinkRequestApprovalRequest{Community: p.communityInput(), Peer: peer.input(), Reject: reject})
	}
	if err != nil {
		return err
	}
	if !ok {
		return model.ErrChatInaccessible
	}
	if !reject && chat != 0 {
		s.communityLinkChanged(ctx, id, chat, false)
	} else {
		s.refreshCommunity(id)
	}
	return nil
}

func (s *Store) CommunityPeople(ctx context.Context, id int64, kind model.PeopleKind, query string, offset int) (model.PeoplePage, error) {
	var page model.PeoplePage
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return page, err
	}
	defer done()
	c := s.Community(id)
	var filter tg.ChannelParticipantsFilterClass
	switch {
	case kind == model.Administrators && c.Admin:
		filter = &tg.ChannelParticipantsAdmins{}
	case kind == model.Blacklist && c.Can(model.AdminBlock):
		filter = &tg.ChannelParticipantsKicked{Q: query}
	case kind == model.Promote && c.Can(model.AdminGrant), kind == model.RestrictionPicker && c.Can(model.AdminBlock):
		filter = &tg.ChannelParticipantsRecent{}
		if query != "" {
			filter = &tg.ChannelParticipantsSearch{Q: query}
		}
	default:
		return page, model.ErrChatInaccessible
	}
	res, err := api.ChannelsGetParticipants(ctx, &tg.ChannelsGetParticipantsRequest{Channel: p.communityInput(), Filter: filter, Limit: 50, Offset: offset})
	if err != nil {
		return page, err
	}
	if data, ok := res.(*tg.ChannelsChannelParticipants); ok {
		s.rememberPeers(data.Users, data.Chats)
		page.Offset = offset + len(data.Participants)
		page.More = page.Offset > offset && page.Offset < data.Count
		for _, part := range data.Participants {
			page.People = append(page.People, s.participant(part))
		}
	}
	return page, nil
}

func (s *Store) SetCommunityAdmin(ctx context.Context, id int64, person model.ChannelPerson, rights model.AdminRights) error {
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return err
	}
	defer done()
	c := s.Community(id)
	user := s.managePeer(person.Chat.ID)
	if !c.CanEditCommunityAdmin(person) || user.Kind != "user" || user.Rights.Self || person.Chat.ID == s.Me().ID {
		return model.ErrChatInaccessible
	}
	if rights != 0 {
		rights = person.Rights ^ ((rights ^ person.Rights) & c.CommunityGrant())
	}
	u, err := api.ChannelsEditAdmin(ctx, &tg.ChannelsEditAdminRequest{Channel: p.communityInput(), UserID: user.inputUser(), AdminRights: telegramAdmin(rights)})
	if err = s.channelChanged(ctx, id, u, err); err != nil {
		return err
	}
	s.refreshCommunity(id)
	return nil
}

func (s *Store) SetCommunityBan(ctx context.Context, id, user int64, ban bool) error {
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return err
	}
	defer done()
	peer := s.managePeer(user)
	if !s.Community(id).Can(model.AdminBlock) || peer.Kind != "user" || peer.Rights.Self || user == s.Me().ID {
		return model.ErrChatInaccessible
	}
	ok, err := api.CommunitiesToggleParticipantBanned(ctx, &tg.CommunitiesToggleParticipantBannedRequest{Community: p.communityInput(), Participant: peer.input(), Unban: !ban})
	if err != nil {
		return err
	}
	if !ok {
		return model.ErrChatInaccessible
	}
	s.refreshCommunity(id)
	return nil
}

func (s *Store) CommunityBanImpact(ctx context.Context, id, user int64) (model.CommunityBanImpact, error) {
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return model.CommunityBanImpact{}, err
	}
	defer done()
	if !s.Community(id).Can(model.AdminBlock) {
		return model.CommunityBanImpact{}, model.ErrChatInaccessible
	}
	res, err := api.CommunitiesGetParticipantJoinedChats(ctx, &tg.CommunitiesGetParticipantJoinedChatsRequest{Community: p.communityInput(), Participant: s.managePeer(user).input()})
	if err != nil {
		return model.CommunityBanImpact{}, err
	}
	return model.CommunityBanImpact{Joined: len(res.JoinedChatIDs), Owned: len(res.CreatorChatIDs)}, nil
}
