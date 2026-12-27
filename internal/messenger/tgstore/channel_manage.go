// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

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
		m = model.ChannelManage{
			Limits: s.manageLimits(), Creator: r.Creator, Rights: r.Management,
			Title: ch.Title, About: f.About, Username: ch.Username,
			Names: profileUsernames(ch.Username, ch.Usernames), Level: ch.Level,
			Signatures: ch.Signatures, SignatureProfiles: ch.SignatureProfiles,
			AutoTranslation: ch.Autotranslation, JoinRequest: ch.JoinRequest,
			NoForwards: ch.Noforwards, CanViewMembers: f.CanViewParticipants,
			Members: f.ParticipantsCount, Admins: f.AdminsCount, Kicked: f.KickedCount,
			Requests: f.RequestsPending,
		}
		s.history.mu.Lock()
		if s.history.manageView == nil {
			s.history.manageView = map[int64]bool{}
		}
		s.history.manageView[chat] = m.CanViewMembers
		s.history.mu.Unlock()
		if err = s.channelLinks(ctx, api, ch, f, res.Chats, &m); err != nil {
			return m, err
		}
		m.Style = channelStyle(ch)
		m.Reactions = managedReactions(f, m.Limits.ReactionMax)
		if link, ok := f.ExportedInvite.(*tg.ChatInviteExported); ok {
			m.Permanent = link.Link
		}
		if !m.Creator && m.Can(model.AdminAdd) {
			// Only the owner is told how many links each admin has.
			if own, e := api.MessagesGetExportedChatInvites(ctx, &tg.MessagesGetExportedChatInvitesRequest{Peer: p.input(), AdminID: &tg.InputUserSelf{}, Limit: 1}); e == nil {
				m.Links = own.Count
			}
		}
		if m.Creator {
			if invites, e := api.MessagesGetAdminsWithInvites(ctx, p.input()); e == nil {
				s.rememberPeers(invites.Users, nil)
				for _, owner := range invites.Admins {
					if owner.AdminID == s.Me().ID {
						m.Links = owner.InvitesCount
					} else {
						m.Owners = append(m.Owners, model.InviteOwner{Chat: s.personChat(owner.AdminID), Count: owner.InvitesCount})
					}
				}
			}
		}
		return m, nil
	}
	return m, model.ErrChatInaccessible
}

func channelLimits(config map[string]any) model.ChannelLimits {
	l := model.DefaultChannelLimits()
	for key, dst := range map[string]*int{"channel_autotranslation_level_min": &l.Translation, "channel_bg_icon_level_min": &l.ReplyIcon, "channel_profile_bg_icon_level_min": &l.Pattern, "channel_emoji_status_level_min": &l.Status, "channel_wallpaper_level_min": &l.Wallpaper, "channel_custom_wallpaper_level_min": &l.CustomWallpaper} {
		if v, ok := config[key].(float64); ok && v >= 0 && v <= 10000 {
			*dst = int(v)
		}
	}
	for key, dst := range map[string]*int{"stars_paid_message_amount_max": &l.PriceMax, "stars_paid_messages_channel_amount_default": &l.PriceDefault, "stars_paid_message_commission_permille": &l.Commission} {
		if v, ok := config[key].(float64); ok && v >= 0 && v <= 1<<31-1 {
			*dst = int(v)
		}
	}
	if l.PriceMax <= 0 {
		l.PriceMax = 10000
	}
	if v, ok := config["stars_subscription_amount_max"].(float64); ok && v >= 1 && v <= 1<<31-1 {
		l.SubscriptionMax = int(v)
	}
	if v, ok := config["reactions_uniq_max"].(float64); ok && v >= 1 && v <= 1000 {
		l.ReactionMax = int(v)
	}
	return l
}

func (s *Store) manageLimits() model.ChannelLimits {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.channelLimits != nil {
		return *s.channelLimits
	}
	return model.DefaultChannelLimits()
}

func (s *Store) canEditChannel(id int64, right model.AdminRights) bool {
	if !s.CanManage(id) {
		return false
	}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.peers[id].Rights
	return r.Creator || right != 0 && r.Management&right == right
}

func (s *Store) channelChanged(ctx context.Context, id int64, updates tg.UpdatesClass, err error) error {
	if err != nil && !tgerr.Is(err, "CHAT_NOT_MODIFIED", "CHAT_ABOUT_NOT_MODIFIED", "CHAT_TITLE_NOT_MODIFIED", "USERNAME_NOT_MODIFIED") {
		return err
	}
	if updates != nil {
		if err := s.Handle(ctx, updates); err != nil {
			return err
		}
	}
	if cache := s.historyCache(); cache != nil {
		_ = cache.DeleteKey(ctx, profileKey(id))
	}
	s.changed()
	return nil
}

func requireChannelLevel(ctx context.Context, api *tg.Client, p peerRecord, level int) error {
	status, err := api.PremiumGetBoostsStatus(ctx, p.input())
	if err != nil {
		return err
	}
	if status.Level < level {
		return model.ChannelLevelRequired(level)
	}
	return nil
}

func (s *Store) SaveChannel(ctx context.Context, id int64, k model.ChannelEdit, b model.ChannelManage) error {
	right := model.AdminInfo
	if k >= model.ChannelDeactivate && k <= model.ChannelProtect {
		right = 0
	}
	if !s.canEditChannel(id, right) {
		return model.ErrChatInaccessible
	}
	if k == model.ChannelPhoto {
		return s.SetProfilePhoto(ctx, id, b.Photo, nil)
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return err
	}
	defer done()
	ch := &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}
	var updates tg.UpdatesClass
	switch k {
	case model.ChannelDeactivate:
		_, err = api.ChannelsDeactivateAllUsernames(ctx, ch)
	case model.ChannelToggleName:
		_, err = api.ChannelsToggleUsername(ctx, &tg.ChannelsToggleUsernameRequest{Channel: ch, Username: b.Toggle.Name, Active: b.Toggle.Active})
		err = usernameError(err)
	case model.ChannelOrder:
		_, err = api.ChannelsReorderUsernames(ctx, &tg.ChannelsReorderUsernamesRequest{Channel: ch, Order: b.ActiveNames()})
	case model.ChannelUsername:
		_, err = api.ChannelsUpdateUsername(ctx, &tg.ChannelsUpdateUsernameRequest{Channel: ch, Username: b.Username})
		err = channelNameError(err)
	case model.ChannelJoin:
		updates, err = api.ChannelsToggleJoinRequest(ctx, &tg.ChannelsToggleJoinRequestRequest{Channel: ch, Enabled: b.JoinRequest, ApplyToInvites: b.ApplyToInvites})
	case model.ChannelProtect:
		updates, err = api.MessagesToggleNoForwards(ctx, &tg.MessagesToggleNoForwardsRequest{Peer: p.input(), Enabled: b.NoForwards})
	case model.ChannelDirect:
		price := int64(-1)
		if b.Direct.Enabled {
			price = int64(b.Direct.Price)
			if price < 0 {
				return model.ErrChatInaccessible
			}
		}
		updates, err = api.ChannelsUpdatePaidMessagesPrice(ctx, &tg.ChannelsUpdatePaidMessagesPriceRequest{Channel: ch, BroadcastMessagesAllowed: b.Direct.Enabled, SendPaidMessagesStars: price})
	case model.ChannelLink:
		var group tg.InputChannelClass = &tg.InputChannelEmpty{}
		if gid := b.Discussion.Chat.ID; gid != 0 {
			gp := s.managePeer(gid)
			if gp.Kind != "channel" || gp.Rights.Broadcast || b.Discussion.Forum || b.Discussion.Hidden || b.Discussion.Basic {
				return model.ErrChatInaccessible
			}
			group = &tg.InputChannel{ChannelID: gp.ID, AccessHash: gp.Hash}
		}
		_, err = api.ChannelsSetDiscussionGroup(ctx, &tg.ChannelsSetDiscussionGroupRequest{Broadcast: ch, Group: group})
	case model.ChannelTitle:
		if strings.TrimSpace(b.Title) == "" || utf8.RuneCountInString(b.Title) > 128 {
			return model.ErrChatInaccessible
		}
		updates, err = api.ChannelsEditTitle(ctx, &tg.ChannelsEditTitleRequest{Channel: ch, Title: b.Title})
	case model.ChannelAbout:
		if utf8.RuneCountInString(b.About) > 255 {
			return model.ErrChatInaccessible
		}
		_, err = api.MessagesEditChatAbout(ctx, &tg.MessagesEditChatAboutRequest{Peer: p.input(), About: b.About})
	case model.ChannelTranslation:
		if b.AutoTranslation {
			if e := requireChannelLevel(ctx, api, p, s.manageLimits().Translation); e != nil {
				return e
			}
		}
		updates, err = api.ChannelsToggleAutotranslation(ctx, &tg.ChannelsToggleAutotranslationRequest{Channel: ch, Enabled: b.AutoTranslation})
	case model.ChannelSignatures:
		updates, err = api.ChannelsToggleSignatures(ctx, &tg.ChannelsToggleSignaturesRequest{Channel: ch, SignaturesEnabled: b.Signatures, ProfilesEnabled: b.Signatures && b.SignatureProfiles})
	default:
		return model.ErrChatInaccessible
	}
	return s.channelChanged(ctx, id, updates, err)
}

func channelNameError(err error) error {
	switch {
	case tgerr.Is(err, "USERNAME_PURCHASE_AVAILABLE"):
		return model.ErrNameForSale
	case tgerr.Is(err, "CHANNELS_ADMIN_PUBLIC_TOO_MUCH"):
		return model.ErrPublicLimit
	case tgerr.Is(err, "CHANNEL_PUBLIC_GROUP_NA"):
		return model.ErrPublicDisabled
	case tgerr.Is(err, "USERNAMES_UNAVAILABLE"):
		return model.ErrUsernameInvalid
	}
	return profileError(err)
}

func (s *Store) CheckChannelName(ctx context.Context, id int64, name string) error {
	if !s.canEditChannel(id, 0) {
		return model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return err
	}
	defer done()
	ok, err := api.ChannelsCheckUsername(ctx, &tg.ChannelsCheckUsernameRequest{Channel: &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}, Username: name})
	if err == nil && !ok {
		return model.ErrUsernameTaken
	}
	return channelNameError(err)
}

func (s *Store) PublicChannels(ctx context.Context, id int64) ([]model.PublicChannel, error) {
	if !s.canEditChannel(id, 0) {
		return nil, model.ErrChatInaccessible
	}
	ctx, api, _, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return nil, err
	}
	defer done()
	list, err := api.ChannelsGetAdminedPublicChannels(ctx, &tg.ChannelsGetAdminedPublicChannelsRequest{})
	if err != nil {
		return nil, err
	}
	s.rememberPeers(nil, list.GetChats())
	var out []model.PublicChannel
	for _, raw := range list.GetChats() {
		if ch, ok := raw.(*tg.Channel); ok && ch.Broadcast && ch.Creator && ch.Username != "" {
			out = append(out, model.PublicChannel{Chat: model.Chat{ID: peerID(&tg.PeerChannel{ChannelID: ch.ID}), Title: ch.Title, Kind: model.KindChannel}, Username: ch.Username})
		}
	}
	return out, nil
}

func (s *Store) HasChannelInvites(ctx context.Context, id int64) (bool, error) {
	if !s.canEditChannel(id, 0) {
		return false, model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return false, err
	}
	defer done()
	res, err := api.MessagesGetAdminsWithInvites(ctx, p.input())
	if err != nil {
		return false, err
	}
	s.rememberPeers(res.Users, nil)
	for _, a := range res.Admins {
		if a.InvitesCount > 0 {
			return true, nil
		}
	}
	return false, nil
}
