// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

func adminRights(a tg.ChatAdminRights) model.AdminRights {
	var r model.AdminRights
	for i, on := range []bool{a.ChangeInfo, a.ManageWelcomeMessages, a.PostMessages, a.EditMessages, a.DeleteMessages, a.PostStories, a.EditStories, a.DeleteStories, a.InviteUsers, a.ManageCall, a.ManageDirectMessages, a.AddAdmins, a.BanUsers, a.Anonymous, a.ManageRanks, a.ManageTopics, a.PinMessages, a.ManageLinkedPeers, a.Other} {
		if on {
			r |= 1 << i
		}
	}
	return r
}

func (s *Store) CanManage(chat int64) bool {
	c := s.history
	c.mu.Lock()
	p := c.peers[chat]
	c.mu.Unlock()
	return p.Kind == "channel" && p.Rights.Broadcast && !p.Rights.Left && !p.Rights.Monoforum && (p.Rights.Admin || p.Rights.Creator)
}
func (s *Store) ManageRevision(chat int64) uint64 {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.manageRev[chat]
}
func (s *Store) ChannelManage(ctx context.Context, chat int64) (m model.ChannelManage, err error) {
	if !s.CanManage(chat) {
		return m, model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return m, err
	}
	defer done()
	res, err := api.ChannelsGetFullChannel(ctx, &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash})
	if err != nil {
		return m, err
	}
	s.rememberPeers(res.Users, res.Chats)
	f, ok := res.FullChat.(*tg.ChannelFull)
	if !ok || !s.CanManage(chat) {
		return m, model.ErrChatInaccessible
	}
	for _, raw := range res.Chats {
		ch, ok := raw.(*tg.Channel)
		if !ok || ch.ID != p.ID {
			continue
		}
		r := channelRights(ch)
		if ch.Min {
			r = p.Rights
		}
		m = model.ChannelManage{Creator: r.Creator, Rights: r.Management, Title: ch.Title, About: f.About, Username: ch.Username, Names: profileUsernames(ch.Username, ch.Usernames), Level: ch.Level, Signatures: ch.Signatures, SignatureProfiles: ch.SignatureProfiles, AutoTranslation: ch.Autotranslation, JoinRequest: ch.JoinRequest, NoForwards: ch.Noforwards, CanViewMembers: f.CanViewParticipants, Members: f.ParticipantsCount, Admins: f.AdminsCount, Kicked: f.KickedCount, Requests: f.RequestsPending}
		return m, nil
	}
	return m, model.ErrChatInaccessible
}
