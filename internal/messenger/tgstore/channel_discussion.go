// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func (s *Store) managePeer(id int64) peerRecord {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.peers[id]
}

func discussionGroup(raw tg.ChatClass) (g model.DiscussionGroup) {
	g.Chat.Kind = model.KindGroup
	switch ch := raw.(type) {
	case *tg.Chat:
		g.Basic = true
		g.Chat.ID = peerID(&tg.PeerChat{ChatID: ch.ID})
		g.Chat.Title = ch.Title
	case *tg.Channel:
		g.Chat.ID = peerID(&tg.PeerChannel{ChannelID: ch.ID})
		g.Chat.Title, g.Username, g.Forum = ch.Title, ch.Username, ch.Forum
	}
	return
}

func (s *Store) channelLinks(ctx context.Context, api *tg.Client, ch *tg.Channel, f *tg.ChannelFull, chats []tg.ChatClass, m *model.ChannelManage) error {
	m.Direct.Enabled = ch.BroadcastMessagesAllowed
	found := false
	for _, raw := range chats {
		other, ok := raw.(*tg.Channel)
		if !ok {
			continue
		}
		if other.ID == f.LinkedChatID {
			m.Discussion = discussionGroup(other)
		}
		if other.ID == ch.LinkedMonoforumID && m.Direct.Enabled {
			m.Direct.Price = int(other.SendPaidMessagesStars)
			found = true
		}
	}
	if f.LinkedChatID != 0 && m.Discussion.Chat.ID == 0 {
		id := peerID(&tg.PeerChannel{ChannelID: f.LinkedChatID})
		m.Discussion.Chat = model.Chat{ID: id, Kind: model.KindGroup, Title: s.managePeer(id).Name}
	}
	if m.Direct.Enabled && !found && ch.LinkedMonoforumID != 0 {
		p := s.managePeer(peerID(&tg.PeerChannel{ChannelID: ch.LinkedMonoforumID}))
		data, err := api.ChannelsGetFullChannel(ctx, &tg.InputChannel{ChannelID: ch.LinkedMonoforumID, AccessHash: p.Hash})
		if err != nil {
			return err
		}
		s.rememberPeers(data.Users, data.Chats)
		if full, ok := data.FullChat.(*tg.ChannelFull); ok {
			m.Direct.Price = int(full.SendPaidMessagesStars)
		}
		for _, raw := range data.Chats {
			if other, ok := raw.(*tg.Channel); ok && other.ID == ch.LinkedMonoforumID && other.SendPaidMessagesStars != 0 {
				m.Direct.Price = int(other.SendPaidMessagesStars)
			}
		}
	}
	return nil
}

func (s *Store) DiscussionGroups(ctx context.Context, id int64) ([]model.DiscussionGroup, error) {
	if !s.canEditChannel(id, model.AdminInfo) {
		return nil, model.ErrChatInaccessible
	}
	ctx, api, _, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return nil, err
	}
	defer done()
	res, err := api.ChannelsGetGroupsForDiscussion(ctx)
	if err != nil {
		return nil, err
	}
	s.rememberPeers(nil, res.GetChats())
	var groups []model.DiscussionGroup
	for _, raw := range res.GetChats() {
		if g := discussionGroup(raw); g.Chat.ID != 0 {
			groups = append(groups, g)
		}
	}
	return groups, nil
}

func (s *Store) DiscussionDetails(ctx context.Context, id int64, g model.DiscussionGroup) (model.DiscussionGroup, error) {
	if !s.canEditChannel(id, model.AdminInfo) {
		return g, model.ErrChatInaccessible
	}
	if g.Basic || g.Forum {
		return g, nil
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, g.Chat.ID)
	if err != nil {
		return g, err
	}
	defer done()
	res, err := api.ChannelsGetFullChannel(ctx, &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash})
	if err != nil {
		return g, err
	}
	s.rememberPeers(res.Users, res.Chats)
	full, ok := res.FullChat.(*tg.ChannelFull)
	if !ok {
		return g, model.ErrChatInaccessible
	}
	g.Hidden = full.HiddenPrehistory
	for _, raw := range res.Chats {
		if ch, ok := raw.(*tg.Channel); ok && ch.ID == p.ID {
			g.Forum = ch.Forum
		}
	}
	return g, nil
}

// PrepareDiscussion performs one confirmed change. The caller retains the
// upgraded peer even if the subsequent link request fails.
func (s *Store) PrepareDiscussion(ctx context.Context, id int64, g model.DiscussionGroup) (model.DiscussionGroup, error) {
	if !s.canEditChannel(id, model.AdminInfo) || g.Forum {
		return g, model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, g.Chat.ID)
	if err != nil {
		return g, err
	}
	defer done()
	if g.Basic && p.Kind == "chat" {
		updates, err := api.MessagesMigrateChat(ctx, p.ID)
		if err = s.channelChanged(ctx, g.Chat.ID, updates, err); err != nil {
			return g, err
		}
		var chats []tg.ChatClass
		switch u := updates.(type) {
		case *tg.Updates:
			chats = u.Chats
		case *tg.UpdatesCombined:
			chats = u.Chats
		}
		for _, raw := range chats {
			if ch, ok := raw.(*tg.Channel); ok && ch.Megagroup {
				upgraded := discussionGroup(ch)
				upgraded.Hidden = true
				return upgraded, nil
			}
		}
	} else if g.Hidden && p.Kind == "channel" && !p.Rights.Broadcast {
		updates, err := api.ChannelsTogglePreHistoryHidden(ctx, &tg.ChannelsTogglePreHistoryHiddenRequest{Channel: &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}, Enabled: false})
		if err = s.channelChanged(ctx, g.Chat.ID, updates, err); err != nil {
			return g, err
		}
		g.Hidden = false
		return g, nil
	}
	return g, model.ErrChatInaccessible
}
