// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func (s *Store) invite(raw tg.ExportedChatInviteClass) model.ChannelInvite {
	link, ok := raw.(*tg.ChatInviteExported)
	if !ok {
		return model.ChannelInvite{}
	}
	return model.ChannelInvite{
		URL: link.Link, Title: link.Title, Admin: link.AdminID,
		By: s.managePeer(link.AdminID).Name, Date: link.Date, Expires: link.ExpireDate,
		Limit: link.UsageLimit, Used: link.Usage, Requested: link.Requested,
		Price: int(link.SubscriptionPricing.Amount), Approval: link.RequestNeeded,
		Permanent: link.Permanent, Revoked: link.Revoked,
	}
}

func (s *Store) inviteOwner(id, admin int64) tg.InputUserClass {
	if !s.canEditChannel(id, model.AdminAdd) {
		return nil
	}
	if admin == 0 || admin == s.Me().ID {
		return &tg.InputUserSelf{}
	}
	if s.canEditChannel(id, 0) {
		if p := s.managePeer(admin); p.Kind == "user" {
			return p.inputUser()
		}
	}
	return nil
}

func (s *Store) Invites(ctx context.Context, id, admin int64, revoked bool, last model.ChannelInvite) (out model.InviteList, err error) {
	owner := s.inviteOwner(id, admin)
	if owner == nil {
		return out, model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return out, err
	}
	defer done()
	limit := 10
	if last.URL != "" {
		limit = 50
	}
	res, err := api.MessagesGetExportedChatInvites(ctx, &tg.MessagesGetExportedChatInvitesRequest{Peer: p.input(), AdminID: owner, Revoked: revoked, OffsetDate: last.Date, OffsetLink: last.URL, Limit: limit})
	if err != nil {
		return out, err
	}
	s.rememberPeers(res.Users, nil)
	for _, raw := range res.Invites {
		if link := s.invite(raw); link.URL != "" {
			out.Links = append(out.Links, link)
		}
	}
	out.More = len(out.Links) >= limit
	return out, nil
}

func editInviteRequest(peer tg.InputPeerClass, b model.ChannelInvite) *tg.MessagesEditExportedChatInviteRequest {
	r := &tg.MessagesEditExportedChatInviteRequest{Peer: peer, Link: b.URL}
	r.SetTitle(b.Title)
	if b.Price == 0 {
		r.SetExpireDate(b.Expires)
		if !b.Approval {
			r.SetUsageLimit(b.Limit)
		}
		if b.Approval || b.Limit == 0 {
			r.SetRequestNeeded(b.Approval)
		}
	}
	return r
}

func (s *Store) EditInvite(ctx context.Context, id int64, k model.InviteEdit, b model.ChannelInvite) (out model.ChannelInvite, err error) {
	owner := s.inviteOwner(id, b.Admin)
	if owner == nil || b.Price != 0 && !s.managePeer(id).Rights.Broadcast {
		return out, model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return out, err
	}
	defer done()
	switch k {
	case model.ClearInvites:
		_, err = api.MessagesDeleteRevokedExportedChatInvites(ctx, &tg.MessagesDeleteRevokedExportedChatInvitesRequest{Peer: p.input(), AdminID: owner})
	case model.DeleteInvite:
		_, err = api.MessagesDeleteExportedChatInvite(ctx, &tg.MessagesDeleteExportedChatInviteRequest{Peer: p.input(), Link: b.URL})
	case model.CreateInvite:
		r := &tg.MessagesExportChatInviteRequest{Peer: p.input(), Title: b.Title, ExpireDate: b.Expires, RequestNeeded: b.Approval}
		if !b.Approval {
			r.UsageLimit = b.Limit
		}
		if b.Price != 0 {
			if b.Approval || b.Price < 1 || b.Price > s.manageLimits().SubscriptionMax {
				return out, model.ErrChatInaccessible
			}
			r.SetSubscriptionPricing(tg.StarsSubscriptionPricing{Period: 30 * 86400, Amount: int64(b.Price)})
		}
		raw, e := api.MessagesExportChatInvite(ctx, r)
		out, err = s.invite(raw), e
	case model.UpdateInvite, model.RevokeInvite:
		r := editInviteRequest(p.input(), b)
		if k == model.RevokeInvite {
			r = &tg.MessagesEditExportedChatInviteRequest{Peer: p.input(), Link: b.URL, Revoked: true}
		}
		res, e := api.MessagesEditExportedChatInvite(ctx, r)
		err = e
		switch v := res.(type) {
		case *tg.MessagesExportedChatInvite:
			s.rememberPeers(v.Users, nil)
			out = s.invite(v.Invite)
		case *tg.MessagesExportedChatInviteReplaced:
			s.rememberPeers(v.Users, nil)
			out = s.invite(v.NewInvite)
		}
	default:
		return out, model.ErrChatInaccessible
	}
	return out, s.channelChanged(ctx, id, nil, err)
}

func (s *Store) Importers(ctx context.Context, id int64, link string, requested bool, q string, last model.ChannelPerson) (out model.PeoplePage, err error) {
	if !s.canEditChannel(id, model.AdminAdd) {
		return out, model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return out, err
	}
	defer done()
	var user tg.InputUserClass = &tg.InputUserEmpty{}
	limit := 16
	if last.Chat.ID != 0 {
		user = s.managePeer(last.Chat.ID).inputUser()
		limit = 200
	}
	res, err := api.MessagesGetChatInviteImporters(ctx, &tg.MessagesGetChatInviteImportersRequest{Peer: p.input(), Link: link, Requested: requested, Q: q, OffsetDate: last.Date, OffsetUser: user, Limit: limit})
	if err != nil {
		return out, err
	}
	s.rememberPeers(res.Users, nil)
	for _, i := range res.Importers {
		out.People = append(out.People, model.ChannelPerson{Chat: s.personChat(i.UserID), By: i.About, Date: i.Date})
	}
	out.More = len(out.People) >= limit
	return out, nil
}

func (s *Store) JoinRequest(ctx context.Context, id, user int64, approve bool) error {
	u := s.managePeer(user)
	if !s.canEditChannel(id, model.AdminAdd) || u.Kind != "user" {
		return model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return err
	}
	defer done()
	updates, err := api.MessagesHideChatJoinRequest(ctx, &tg.MessagesHideChatJoinRequestRequest{Peer: p.input(), UserID: u.inputUser(), Approved: approve})
	return s.channelChanged(ctx, id, updates, err)
}
