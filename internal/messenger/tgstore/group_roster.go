// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// Membership allows asking Telegram about visibility. It does not grant
// access to a list or to any of the management operations.
func (p peerRecord) groupMember() bool {
	r := p.Rights
	return r.Known && !r.Left && !p.Migrated && (p.Kind == "chat" || p.Kind == "channel" && r.Megagroup && !r.Broadcast && !r.Monoforum)
}

func (s *Store) HasGroupRoster(id int64) bool { return s.managePeer(id).groupMember() }

func (s *Store) GroupRoster(ctx context.Context, id int64) (model.GroupRoster, error) {
	var roster model.GroupRoster
	if !s.HasGroupRoster(id) {
		return roster, model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return roster, err
	}
	defer done()
	if p.Kind == "chat" {
		return s.readBasicGroup(ctx, api, id, p.ID, true)
	}
	full, err := api.ChannelsGetFullChannel(ctx, &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash})
	if err != nil {
		return roster, err
	}
	s.rememberPeers(full.Users, full.Chats)
	f, ok := full.FullChat.(*tg.ChannelFull)
	current := s.managePeer(id)
	if !ok || f.ID != p.ID || !current.groupMember() {
		return roster, model.ErrChatInaccessible
	}
	s.history.rememberGroupInfo(id, f)
	m, _ := s.managePeer(id).management()
	m.Members, m.CanViewMembers, m.MembersHidden, m.AntiSpam = f.ParticipantsCount, f.CanViewParticipants, f.ParticipantsHidden, f.Antispam
	s.history.rememberMemberAccess(id, m)
	roster.Group = m
	// Telegram may omit the account from recent participants or hide the
	// whole list. Ask only for ourselves, without enumerating hidden members.
	roster.Self, err = s.readSelfParticipant(ctx, api, p)
	if err != nil && !m.CanList(model.Subscribers) {
		return roster, err
	}
	return roster, nil
}

func (s *Store) ownParticipant(ctx context.Context, id int64, m model.ChannelManage) (model.ChannelPerson, error) {
	if m.Kind == model.BasicGroup {
		r, err := s.GroupRoster(ctx, id)
		return r.Self, err
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return model.ChannelPerson{}, err
	}
	defer done()
	return s.readSelfParticipant(ctx, api, p)
}

func (s *Store) readSelfParticipant(ctx context.Context, api *tg.Client, p peerRecord) (model.ChannelPerson, error) {
	res, err := api.ChannelsGetParticipant(ctx, &tg.ChannelsGetParticipantRequest{Channel: &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}, Participant: &tg.InputPeerSelf{}})
	if err != nil {
		return model.ChannelPerson{}, err
	}
	s.rememberPeers(res.Users, res.Chats)
	a := s.participant(res.Participant)
	if !a.Member || !a.Self || a.Chat.ID != s.Me().ID {
		return model.ChannelPerson{}, model.ErrChatInaccessible
	}
	return a, nil
}
