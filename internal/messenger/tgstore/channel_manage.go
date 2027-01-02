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

// management is built from the current peer, never from a caller's draft.
func (p peerRecord) management() (model.ChannelManage, bool) {
	r := p.Rights
	m := model.ChannelManage{
		Creator: r.Creator, Admin: r.Admin, Rights: r.Management, ChangeInfo: r.ChangeInfo,
		Forum: r.Forum, Gigagroup: r.Gigagroup, JoinToSend: r.JoinToSend, Linked: r.HasDiscussion,
	}
	if p.Kind == "chat" {
		m.Kind, m.Title, m.Members, m.HiddenHistory, m.NoForwards = model.BasicGroup, p.Name, p.Metadata.Members, true, r.NoForwards
		m.Restrictions = model.GroupRestrictions{Flags: r.GroupDefaults, Until: r.GroupDefaultsUntil}
		return m, r.Known && !r.Left && !p.Migrated && (m.CanEditInfo() || m.CanEditPermissions() || m.Can(model.AdminWelcome))
	}
	if p.Kind != "channel" || r.Left || r.Monoforum {
		return m, false
	}
	if r.Broadcast {
		return m, r.Admin || r.Creator
	}
	m.Kind = model.Supergroup
	m.PaidMessagesAvailable = r.PaidMessagesAvailable
	m.HasGeo, m.ForumTabs, m.ForumSidebar = r.HasGeo, r.ForumTabs, r.ForumSidebar
	m.HiddenHistory, m.CanSetUsername = r.HiddenHistory, r.CanSetUsername
	m.Username, m.Members = p.Username, p.Metadata.Members
	m.TagBlocked = r.TagBlocked
	m.InviteBlocked, m.Unrestricted = r.InviteBlocked, r.Unrestricted
	m.Restrictions = model.GroupRestrictions{Flags: r.GroupDefaults, Until: r.GroupDefaultsUntil}
	return m, r.Megagroup && r.Known && (m.Admin || m.CanEditInfo())
}

func (s *Store) ManageKind(chat int64) (model.ChatKind, bool) {
	m, ok := s.managePeer(chat).management()
	if m.Group() {
		return model.KindGroup, ok
	}
	return model.KindChannel, ok
}

func (s *Store) CanManage(chat int64) bool {
	_, ok := s.ManageKind(chat)
	return ok
}

func (s *Store) bumpManagement(chat int64) {
	s.fullChannels.drop(chat)
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.manageRev == nil {
		c.manageRev = map[int64]uint64{}
	}
	c.manageRev[chat]++
}

func (s *Store) ManageRevision(chat int64) uint64 {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.manageRev[chat]
}

func (s *Store) ChannelManage(ctx context.Context, chat int64) (m model.ChannelManage, err error) {
	if !s.CanManage(chat) {
		// A recovered migrated_to may contain just the id and access hash.
		if s.MigratedFrom(chat) == 0 || s.managePeer(chat).Rights.Known {
			return m, model.ErrChatInaccessible
		}
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return m, err
	}
	defer done()
	if p.Kind == "chat" {
		r, err := s.readBasicGroup(ctx, api, chat, p.ID, false)
		return r.Group, err
	}
	res, err := s.fullChannel(ctx, api, &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash})
	if err != nil {
		return m, err
	}
	s.rememberPeers(res.Users, res.Chats)
	f, ok := res.FullChat.(*tg.ChannelFull)
	if !ok {
		return m, model.ErrChatInaccessible
	}
	s.rememberPredecessor(p, f)
	for _, raw := range res.Chats {
		ch, ok := raw.(*tg.Channel)
		if !ok || ch.ID != p.ID {
			continue
		}
		m, ok = s.managePeer(chat).management()
		if !ok {
			return m, model.ErrChatInaccessible
		}
		m.Limits = s.manageLimits()
		m.Title, m.About, m.Username = ch.Title, f.About, ch.Username
		m.Names, m.Level = profileUsernames(ch.Username, ch.Usernames), ch.Level
		m.JoinRequest, m.NoForwards = ch.JoinRequest, ch.Noforwards
		m.CanViewMembers = f.CanViewParticipants
		m.Members, m.Admins, m.Kicked, m.Requests = f.ParticipantsCount, f.AdminsCount, f.KickedCount, f.RequestsPending
		if m.Group() {
			setGigagroupOffer(&m, ch, f)
			// ChannelFull.SendPaidMessagesStars is the personal price and
			// can be zero for an admin even when the group charges members.
			m.PaidMessagesAvailable = f.PaidMessagesAvailable
			m.StarsPerMessage = int(ch.SendPaidMessagesStars)
			m.SlowMode, m.BoostsToLift = f.SlowmodeSeconds, f.BoostsUnrestrict
			m.MembersHidden, m.AntiSpam = f.ParticipantsHidden, f.Antispam
			m.Restricted = f.BannedCount
			m.CanViewMembers = m.CanList(model.Subscribers)
			m.HiddenHistory, m.CanSetUsername = f.HiddenPrehistory, f.CanSetUsername
			m.Stickers, m.CanSetStickers = groupStickerSet(f), f.CanSetStickers
			m.EmojiSet = groupEmojiSet(f)
			m.Limits.SetGroupAppearance(s.boostConfig().group)
			id := s.history.rememberGroupInfo(chat, f)
			m.Linked = id != 0
			if m.Linked {
				m.Discussion.Chat = model.Chat{ID: id, Kind: model.KindChannel, Title: s.managePeer(id).Name}
			}
		} else {
			m.Signatures, m.SignatureProfiles, m.AutoTranslation = ch.Signatures, ch.SignatureProfiles, ch.Autotranslation
		}
		s.history.rememberMemberAccess(chat, m)
		if !m.Group() {
			if err = s.channelLinks(ctx, api, ch, f, res.Chats, &m); err != nil {
				return m, err
			}
		}
		m.Style = channelStyle(ch)
		m.Reactions = managedReactions(f, m.Limits.ReactionMax)
		if m.Group() {
			m.Reactions.Paid = false
		}
		s.manageInvites(ctx, api, p, f.ExportedInvite, &m)
		return m, nil
	}
	return m, model.ErrChatInaccessible
}

func (s *Store) manageInvites(ctx context.Context, api *tg.Client, p peerRecord, invite tg.ExportedChatInviteClass, m *model.ChannelManage) {
	if m.Group() && !m.Can(model.AdminAdd) {
		return
	}
	if link, ok := invite.(*tg.ChatInviteExported); ok {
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
}

type memberAccess struct {
	basic                  []model.ChannelPerson
	revision               uint64
	view, hidden, antiSpam bool
}

func (c *conversation) rememberMemberAccess(chat int64, m model.ChannelManage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.manageView == nil {
		c.manageView = map[int64]memberAccess{}
	}
	c.manageView[chat] = memberAccess{view: m.CanViewMembers, hidden: m.MembersHidden, antiSpam: m.AntiSpam}
	if m.Group() && m.Members > 0 {
		peer := c.peers[chat]
		peer.Metadata.rememberCount(m.Members, true)
		c.setPeer(chat, peer)
	}
}

// Check the current rights even when the list was opened before an update.
func (c *conversation) peopleAccess(chat int64, roster bool) (model.ChannelManage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok := c.peers[chat].management()
	if roster && c.peers[chat].groupMember() {
		ok = true
	}
	v := c.manageView[chat]
	m.CanViewMembers, m.MembersHidden, m.AntiSpam = v.view, v.hidden, v.antiSpam
	return m, ok
}

// A full response can supply the linked channel even when the accompanying
// peer has no link flag. Use it on every read in the group editor.
func (c *conversation) rememberGroupInfo(chat int64, f *tg.ChannelFull) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	peer := c.peers[chat]
	peer.Rights.setGroupInfo(f)
	c.setPeer(chat, peer)
	return peer.Rights.DiscussionID
}

func channelLimits(config map[string]any) model.ChannelLimits {
	l := model.DefaultChannelLimits()
	for key, dst := range map[string]*int{
		"hidden_members_group_size_min":    &l.HideMembersMin,
		"telegram_antispam_group_size_min": &l.AntiSpamMin,
		"ephemeral_welcome_messages_max":   &l.WelcomeMax,
		"forum_upgrade_participants_min":   &l.ForumMin,
	} {
		if v, ok := config[key].(float64); ok && v >= 0 && v <= 1<<31-1 && v == float64(int(v)) {
			*dst = int(v)
		}
	}
	for key, dst := range map[string]*int{"channel_autotranslation_level_min": &l.Translation, "channel_bg_icon_level_min": &l.ReplyIcon, "channel_profile_bg_icon_level_min": &l.Pattern, "channel_emoji_status_level_min": &l.Status, "channel_wallpaper_level_min": &l.Wallpaper, "channel_custom_wallpaper_level_min": &l.CustomWallpaper} {
		if v, ok := config[key].(float64); ok && v >= 0 && v <= 10000 {
			*dst = int(v)
		}
	}
	for key, dst := range map[string]*int{"stars_paid_message_amount_max": &l.PriceMax, "stars_paid_messages_channel_amount_default": &l.PriceDefault, "stars_paid_message_commission_permille": &l.Commission} {
		if v, ok := config[key].(float64); ok && v >= 0 && v <= 1<<31-1 && v == float64(int(v)) {
			*dst = int(v)
		}
	}
	if v, ok := config["stars_usd_withdraw_rate_x1000"].(float64); ok && v > 0 && v <= 1<<31-1 && v == float64(int(v)) {
		l.WithdrawRate = int(v)
	}
	if l.Commission > 1000 {
		l.Commission = model.DefaultChannelLimits().Commission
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
	l := model.DefaultChannelLimits()
	if s.channelLimits != nil {
		l = *s.channelLimits
	}
	if s.megagroupMax > 0 {
		l.MegagroupMax = s.megagroupMax
	}
	return l
}

func (s *Store) canEditChannel(id int64, right model.AdminRights) bool {
	m, ok := s.managePeer(id).management()
	return ok && (m.Creator || right != 0 && m.Can(right))
}

func (s *Store) canEditBroadcast(id int64) bool {
	m, ok := s.managePeer(id).management()
	return ok && !m.Group() && m.Can(model.AdminInfo)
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
	s.fullChannels.drop(id)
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
	m, ok := s.managePeer(id).management()
	if k == model.ChannelForum {
		m.Limits = s.manageLimits()
	}
	if !ok || k == model.ChannelMigrate || !m.CanEdit(k) {
		return model.ErrChatInaccessible
	}
	if k == model.ChannelBoosts {
		return s.SetBoostsToLift(ctx, id, b.BoostsToLift)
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
	case model.ChannelJoinToSend:
		updates, err = api.ChannelsToggleJoinToSend(ctx, &tg.ChannelsToggleJoinToSendRequest{Channel: ch, Enabled: b.JoinToSend})
	case model.ChannelHistory:
		updates, err = api.ChannelsTogglePreHistoryHidden(ctx, &tg.ChannelsTogglePreHistoryHiddenRequest{Channel: ch, Enabled: b.HideHistory()})
	case model.ChannelForum:
		updates, err = api.ChannelsToggleForum(ctx, &tg.ChannelsToggleForumRequest{
			Channel: ch, Enabled: b.Forum, Tabs: m.ForumTabs, Sidebar: m.ForumSidebar,
		})
	case model.ChannelProtect:
		updates, err = api.MessagesToggleNoForwards(ctx, &tg.MessagesToggleNoForwardsRequest{Peer: p.input(), Enabled: b.NoForwards})
	case model.ChannelPermissions:
		r, allowed := m.MergePermissions(m.Restrictions, b.Restrictions, false)
		if !allowed {
			return model.ErrChatInaccessible
		}
		updates, err = api.MessagesEditChatDefaultBannedRights(ctx, &tg.MessagesEditChatDefaultBannedRightsRequest{
			Peer: p.input(), BannedRights: telegramRestrictions(r),
		})
		if err = s.channelChanged(ctx, id, updates, err); err != nil {
			return err
		}
		s.history.rememberGroupDefaults(id, r)
		return nil
	case model.ChannelSlowMode:
		if !model.ValidSlowMode(b.SlowMode) {
			return model.ErrChatInaccessible
		}
		updates, err = api.ChannelsToggleSlowMode(ctx, &tg.ChannelsToggleSlowModeRequest{Channel: ch, Seconds: b.SlowMode})
	case model.ChannelGroupPrice:
		if b.StarsPerMessage < 0 || b.StarsPerMessage > s.manageLimits().PriceMax {
			return model.ErrChatInaccessible
		}
		updates, err = api.ChannelsUpdatePaidMessagesPrice(ctx, &tg.ChannelsUpdatePaidMessagesPriceRequest{
			Channel: ch, SendPaidMessagesStars: int64(b.StarsPerMessage),
		})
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
		if m.Group() {
			// A discussion group may only detach itself. Choosing a group
			// is an operation on the broadcast, with the arguments reversed.
			if b.Discussion.Chat.ID != 0 {
				return model.ErrChatInaccessible
			}
			_, err = api.ChannelsSetDiscussionGroup(ctx, &tg.ChannelsSetDiscussionGroupRequest{Broadcast: &tg.InputChannelEmpty{}, Group: ch})
			break
		}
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
		if m.Kind == model.BasicGroup {
			updates, err = api.MessagesEditChatTitle(ctx, &tg.MessagesEditChatTitleRequest{ChatID: p.ID, Title: b.Title})
		} else {
			updates, err = api.ChannelsEditTitle(ctx, &tg.ChannelsEditTitleRequest{Channel: ch, Title: b.Title})
		}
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
	if err = s.channelChanged(ctx, id, updates, err); err != nil {
		return err
	}
	if m.Group() {
		s.history.acceptGroupEdit(id, k, b)
		if k == model.ChannelForum {
			s.refreshDialogMetadata(id)
			s.changed()
		}
	}
	return nil
}

// Several edits return only a Bool or updates without the changed flag.
// The next step checks the acknowledged state, including after a retry.
func (c *conversation) acceptGroupEdit(id int64, k model.ChannelEdit, b model.ChannelManage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.peers[id]
	switch k {
	case model.ChannelLink:
		linked := p.Rights.DiscussionID
		if other, ok := c.peers[linked]; ok && other.Rights.DiscussionID == id {
			other.Rights.setDiscussion(0)
			c.setPeer(linked, other)
		}
		p.Rights.setDiscussion(0)
	case model.ChannelDeactivate, model.ChannelToggleName:
		// Deactivating collectibles does not remove the editable name.
		// A new editable name has its own request later in the queue.
		if k == model.ChannelToggleName && b.Toggle.Active {
			if p.Username == "" {
				p.Username = b.Toggle.Name
			}
			p.Rights.HiddenHistory = false
		} else {
			for _, name := range b.Names {
				if name.Collectible && name.Name == p.Username && (k == model.ChannelDeactivate || name.Name == b.Toggle.Name) {
					b.Username = ""
					p.Username = b.PublicName()
					break
				}
			}
		}
	case model.ChannelUsername:
		p.Username = b.Username
		if p.Username == "" {
			p.Username = b.PublicName()
		}
		if p.Username != "" {
			p.Rights.HiddenHistory = false
		}
	case model.ChannelHistory:
		p.Rights.HiddenHistory = b.HideHistory()
	case model.ChannelForum:
		p.Metadata.Forum, p.Rights.Forum = b.Forum, b.Forum
		if b.Forum {
			p.Rights.HiddenHistory = false
		}
	case model.ChannelJoinToSend:
		p.Rights.JoinToSend = b.JoinToSend
	case model.ChannelJoin:
		p.Rights.JoinRequest = b.JoinRequest
	default:
		return
	}
	c.setPeer(id, p)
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
	var ch tg.InputChannelClass = &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}
	if p.Kind == "chat" {
		ch = &tg.InputChannelEmpty{}
	}
	ok, err := api.ChannelsCheckUsername(ctx, &tg.ChannelsCheckUsernameRequest{Channel: ch, Username: name})
	if err == nil && !ok {
		return model.ErrUsernameTaken
	}
	return channelNameError(err)
}

func (s *Store) PublicChannels(ctx context.Context, id int64) ([]model.PublicChannel, error) {
	if !s.canEditChannel(id, 0) {
		return nil, model.ErrChatInaccessible
	}
	ctx, api, peer, _, done, err := s.peerOperation(ctx, id)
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
		ch, ok := raw.(*tg.Channel)
		if !ok || !ch.Creator || ch.Username == "" || ch.Monoforum {
			continue
		}
		kind := model.KindChannel
		if !ch.Broadcast {
			if peer.Rights.Broadcast || !ch.Megagroup {
				continue
			}
			kind = model.KindGroup
		}
		out = append(out, model.PublicChannel{Chat: model.Chat{ID: peerID(&tg.PeerChannel{ChannelID: ch.ID}), Title: ch.Title, Kind: kind}, Username: ch.Username})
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
