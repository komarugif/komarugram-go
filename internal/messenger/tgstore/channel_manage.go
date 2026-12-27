// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"komarugram/internal/messenger/model"
	"strings"
	"unicode/utf8"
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
		m = model.ChannelManage{Limits: s.manageLimits(), Creator: r.Creator, Rights: r.Management, Title: ch.Title, About: f.About, Username: ch.Username, Names: profileUsernames(ch.Username, ch.Usernames), Level: ch.Level, Signatures: ch.Signatures, SignatureProfiles: ch.SignatureProfiles, AutoTranslation: ch.Autotranslation, JoinRequest: ch.JoinRequest, NoForwards: ch.Noforwards, CanViewMembers: f.CanViewParticipants, Members: f.ParticipantsCount, Admins: f.AdminsCount, Kicked: f.KickedCount, Requests: f.RequestsPending}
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
