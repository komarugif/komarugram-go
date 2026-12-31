// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

var _ model.CommunityManager = (*Store)(nil)

func (p peerRecord) communityInput() *tg.InputChannel {
	return &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}
}

func (p peerRecord) communityOwnerChat() bool {
	m, ok := p.management()
	return ok && m.CanLinkCommunity()
}

func (s *Store) JoinedCommunities(ctx context.Context, chat int64) ([]model.Community, error) {
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return nil, err
	}
	defer done()
	if !p.communityOwnerChat() || p.Community != 0 {
		return nil, model.ErrChatInaccessible
	}
	res, err := api.CommunitiesGetJoinedCommunities(ctx)
	if err != nil {
		return nil, err
	}
	s.rememberPeers(nil, res.GetChats())
	var out []model.Community
	for _, raw := range res.GetChats() {
		if c, ok := raw.(*tg.Community); ok && !c.Left {
			out = append(out, s.Community(peerID(&tg.PeerChannel{ChannelID: c.ID})))
		}
	}
	return out, nil
}

func validCommunityTitle(title string) bool {
	return title != "" && utf8.RuneCountInString(title) <= 128
}

func (s *Store) CreateCommunity(ctx context.Context, chat int64, title string, hidden bool) (int64, error) {
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return 0, err
	}
	defer done()
	title = strings.TrimSpace(title)
	if !p.communityOwnerChat() || p.Community != 0 || !validCommunityTitle(title) {
		return 0, model.ErrChatInaccessible
	}
	u, err := api.CommunitiesCreate(ctx, &tg.CommunitiesCreateRequest{Peer: p.input(), Title: title, Hidden: hidden})
	if err != nil {
		return 0, err
	}
	_ = s.Handle(ctx, u)
	if data, ok := u.(interface{ GetChats() []tg.ChatClass }); ok {
		for _, raw := range data.GetChats() {
			if c, ok := raw.(*tg.Community); ok && c.Creator {
				id := peerID(&tg.PeerChannel{ChannelID: c.ID})
				s.communityLinkChanged(ctx, id, chat, false)
				return id, nil
			}
		}
	}
	return 0, errNoCommunity
}

func (s *Store) LinkCommunity(ctx context.Context, id, chat int64, hidden bool) (bool, error) {
	return s.toggleCommunityLink(ctx, id, chat, hidden, false)
}

func (s *Store) UnlinkCommunity(ctx context.Context, id, chat int64) error {
	_, err := s.toggleCommunityLink(ctx, id, chat, false, true)
	return err
}

func (s *Store) toggleCommunityLink(ctx context.Context, id, chat int64, hidden, remove bool) (bool, error) {
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return false, err
	}
	defer done()
	c, err := s.communityPeer(ctx, api, id)
	if err != nil {
		return false, err
	}
	if remove {
		d := s.Community(id)
		listed := p.Community == 0 && slices.ContainsFunc(d.Peers, func(row model.CommunityPeer) bool { return row.Chat.ID == chat })
		if (p.Community != id && !listed) || !(p.communityOwnerChat() || d.Can(model.AdminLinked)) {
			return false, model.ErrChatInaccessible
		}
	} else if c.Rights.Left || !c.Rights.Known || p.Community != 0 || !(p.communityOwnerChat() || p.Rights.Bot && p.OwnedBot) {
		return false, model.ErrChatInaccessible
	}
	ok, err := api.CommunitiesTogglePeerLink(ctx, &tg.CommunitiesTogglePeerLinkRequest{
		Community: c.communityInput(), Peer: p.input(), Visible: !remove && !hidden, Hidden: !remove && hidden, Deleted: remove,
	})
	if !remove && tgerr.Is(err, "COMMUNITY_REQUEST_CREATED") {
		s.refreshCommunity(id)
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if !ok {
		return false, model.ErrChatInaccessible
	}
	s.communityLinkChanged(ctx, id, chat, remove)
	return false, nil
}

// togglePeerLink returns Bool, so update both peer and dialog snapshots even
// when Telegram sends no update. Deleting a community leaves its chats intact.
func (s *Store) communityLinkChanged(ctx context.Context, id, chat int64, remove bool) {
	target := id
	if remove {
		target = 0
	}
	match := func(key, linked int64) bool { return chat != 0 && key == chat || chat == 0 && linked == id }
	h := s.history
	h.mu.Lock()
	for key, p := range h.peers {
		if match(key, p.Community) {
			p.Community = target
			h.setPeer(key, p)
		}
	}
	if chat == 0 {
		p := h.peers[id]
		p.Collapsed = false
		p.Rights = peerRights{Left: true, Muted: true}
		h.setPeer(id, p)
	}
	h.mu.Unlock()
	s.publish(func() {
		rows := slices.Clone(s.chats)
		for i, c := range rows {
			if match(c.ID, c.Community) {
				rows[i].Community = target
			}
		}
		if chat == 0 {
			rows = model.WithCommunityShown(rows, model.Chat{ID: id}, false)
		}
		s.chats = rows
	})
	if chat == 0 {
		st := &s.communities
		st.mu.Lock()
		delete(st.read, id)
		delete(st.reload, id)
		st.mu.Unlock()
	} else {
		s.bumpManagement(chat)
		s.refreshCommunity(id)
	}
	_ = s.persistDialogs(ctx)
}

func (s *Store) CommunityCandidates(ctx context.Context, id int64) ([]model.Chat, error) {
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return nil, err
	}
	defer done()
	if p.Kind != "community" || p.Rights.Left {
		return nil, model.ErrChatInaccessible
	}
	res, err := api.ChannelsGetAdminedPublicChannels(ctx, &tg.ChannelsGetAdminedPublicChannelsRequest{ForCommunityPeer: true})
	if err != nil {
		return nil, err
	}
	s.rememberPeers(nil, res.GetChats())
	seen := map[int64]bool{}
	var out []model.Chat
	add := func(key int64) {
		p := s.managePeer(key)
		if !seen[key] && p.Community == 0 && (p.communityOwnerChat() || p.OwnedBot) {
			c := s.personChat(key)
			if p.Rights.Bot {
				c.Kind = model.KindBot
			}
			out = append(out, c)
			seen[key] = true
		}
	}
	for _, c := range s.Chats() {
		if c.Kind == model.KindGroup || c.Kind == model.KindChannel {
			add(c.ID)
		}
	}
	for _, raw := range res.GetChats() {
		if ch, ok := raw.(*tg.Channel); ok {
			add(peerID(&tg.PeerChannel{ChannelID: ch.ID}))
		}
	}
	bots, err := api.BotsGetAdminedBots(ctx)
	if err != nil {
		return out, nil
	}
	s.rememberPeers(bots, nil)
	for _, raw := range bots {
		if bot, ok := raw.(*tg.User); ok && bot.Bot && !bot.Deleted {
			h := s.history
			h.mu.Lock()
			b := h.peers[bot.ID]
			b.OwnedBot = true
			h.setPeer(bot.ID, b)
			h.mu.Unlock()
			add(bot.ID)
		}
	}
	return out, nil
}

func (s *Store) CreateCommunityChat(ctx context.Context, id int64, group bool, title, about string) (model.Chat, error) {
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return model.Chat{}, err
	}
	defer done()
	title = strings.TrimSpace(title)
	if p.Kind != "community" || p.Rights.Left || !validCommunityTitle(title) {
		return model.Chat{}, model.ErrChatInaccessible
	}
	u, err := api.ChannelsCreateChannel(ctx, &tg.ChannelsCreateChannelRequest{Broadcast: !group, Megagroup: group, Title: title, About: strings.TrimSpace(about)})
	if err != nil {
		return model.Chat{}, err
	}
	_ = s.Handle(ctx, u)
	if data, ok := u.(interface{ GetChats() []tg.ChatClass }); ok {
		for _, raw := range data.GetChats() {
			if c, ok := raw.(*tg.Channel); ok && c.Creator && c.Megagroup == group {
				key := peerID(&tg.PeerChannel{ChannelID: c.ID})
				s.setMembership(ctx, key, false, false)
				return s.personChat(key), nil
			}
		}
	}
	return model.Chat{}, errors.New("tgstore: new chat missing from updates")
}

func (s *Store) SaveCommunity(ctx context.Context, id int64, title string, onlyAdmins bool) error {
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return err
	}
	defer done()
	title = strings.TrimSpace(title)
	if p.Kind != "community" || !p.Rights.ChangeInfo || !validCommunityTitle(title) {
		return model.ErrChatInaccessible
	}
	if title != p.Name {
		u, err := api.ChannelsEditTitle(ctx, &tg.ChannelsEditTitleRequest{Channel: p.communityInput(), Title: title})
		if err = s.channelChanged(ctx, id, u, err); err != nil {
			return err
		}
	}
	p = s.managePeer(id)
	var defaults tg.ChatBannedRights
	if p.CommunityDefaults != nil {
		defaults = *p.CommunityDefaults
	}
	if onlyAdmins != defaults.ManageLinkedPeers {
		if !p.Rights.ChangeInfo {
			return model.ErrChatInaccessible
		}
		defaults.Flags = 0
		defaults.ManageLinkedPeers = onlyAdmins
		u, err := api.MessagesEditChatDefaultBannedRights(ctx, &tg.MessagesEditChatDefaultBannedRightsRequest{Peer: p.input(), BannedRights: defaults})
		if err = s.channelChanged(ctx, id, u, err); err != nil {
			return err
		}
	}
	s.refreshCommunity(id)
	_ = s.persistDialogs(ctx)
	return nil
}

func (s *Store) DeleteCommunity(ctx context.Context, id int64) error {
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return err
	}
	defer done()
	if p.Kind != "community" || !p.Rights.Creator {
		return model.ErrChatInaccessible
	}
	u, err := api.ChannelsDeleteChannel(ctx, p.communityInput())
	if err != nil {
		return err
	}
	_ = s.Handle(ctx, u)
	s.communityLinkChanged(ctx, id, 0, true)
	return nil
}
