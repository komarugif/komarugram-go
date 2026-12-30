// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"math"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

var _ model.BoostStore = (*Store)(nil)

const (
	// boostersFirst and boostersMore are how many boosts a page has, as
	// Telegram Desktop asks for them.
	boostersFirst = 10
	boostersMore  = 40
	// boostWallpapers is how many wallpapers there are to choose from when
	// Telegram does not tell.
	boostWallpapers = 8
)

// boostConfig is what the client configuration tells of boosts.
type boostConfig struct {
	channel, group model.BoostLevels
	// perGift is how many boosts gifting Premium earns, perPremium how many a
	// subscription given away does.
	perGift, perPremium int
}

func boostConfigFrom(config map[string]any) *boostConfig {
	c := &boostConfig{channel: model.DefaultBoostLevels(false), group: model.DefaultBoostLevels(true), perPremium: 4}
	for key, dst := range map[string][]*int{
		"channel_restrict_sponsored_level_min": {&c.channel.NoAds, &c.group.NoAds},
		"channel_custom_wallpaper_level_min":   {&c.channel.CustomWallpaper},
		"channel_wallpaper_level_min":          {&c.channel.Wallpaper},
		"channel_emoji_status_level_min":       {&c.channel.EmojiStatus},
		"channel_profile_bg_icon_level_min":    {&c.channel.ProfileIcon},
		"channel_bg_icon_level_min":            {&c.channel.LinkIcon},
		"channel_autotranslation_level_min":    {&c.channel.Translation},
		"group_custom_wallpaper_level_min":     {&c.group.CustomWallpaper},
		"group_wallpaper_level_min":            {&c.group.Wallpaper},
		"group_emoji_status_level_min":         {&c.group.EmojiStatus},
		"group_profile_bg_icon_level_min":      {&c.group.ProfileIcon},
		"group_transcribe_level_min":           {&c.group.Transcription},
		"group_emoji_stickers_level_min":       {&c.group.EmojiPack},
		"boosts_per_sent_gift":                 {&c.perGift},
		"giveaway_boosts_per_premium":          {&c.perPremium},
	} {
		if v, ok := config[key].(float64); ok && v >= 0 && v <= 1000 {
			for _, n := range dst {
				*n = int(v)
			}
		}
	}
	return c
}

func (s *Store) boostConfig() boostConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.boosts == nil {
		return *boostConfigFrom(nil)
	}
	return *s.boosts
}

func (s *Store) BoostTarget(chat int64) model.Chat {
	_, p, real := s.chatPeer(chat)
	if p.ID == 0 {
		return model.Chat{}
	}
	return s.personChat(real)
}

func (s *Store) BoostOffered(chat int64) bool {
	_, p, _ := s.chatPeer(chat)
	return p.Kind == "channel" && p.Rights.Known && !p.Rights.Monoforum && s.Freeze() == (model.Freeze{})
}

func (s *Store) BoostsAvailable(chat int64) bool {
	_, p, real := s.chatPeer(chat)
	r := p.Rights
	return real == chat && p.Kind == "channel" && !r.Left && !r.Monoforum && r.Admin &&
		(r.CanViewStats || r.Creator || r.Management&model.AdminPostStories != 0)
}

func boostError(err error) error {
	if wait, ok := tgerr.AsFloodWait(err); ok {
		return model.StatsWait{Delay: wait}
	}
	if tgerr.Is(err, "CHANNEL_PRIVATE", "CHAT_ADMIN_REQUIRED", "PEER_ID_INVALID") {
		return model.ErrChatInaccessible
	}
	return err
}

func (s *Store) BoostStatus(ctx context.Context, chat int64) (out model.BoostStatus, err error) {
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return out, err
	}
	defer done()
	config := s.boostConfig()
	b, err := api.PremiumGetBoostsStatus(ctx, p.input())
	if err != nil {
		return out, boostError(err)
	}
	out = model.BoostStatus{
		BoostCounters: model.BoostCounters{Level: max(b.Level, 0), Boosts: max(b.Boosts, b.CurrentLevelBoosts), This: b.CurrentLevelBoosts, Next: b.NextLevelBoosts, Mine: len(b.MyBoostSlots)},
		Link:          b.BoostURL, PerGift: config.perGift,
	}
	if audience, ok := b.GetPremiumAudience(); ok {
		out.Premium = max(0, int(math.Round(audience.Part)))
		out.Members = max(out.Premium, int(math.Round(audience.Total)))
	}
	for _, raw := range b.PrepaidGiveaways {
		switch g := raw.(type) {
		case *tg.PrepaidGiveaway:
			out.Prepaid = append(out.Prepaid, model.PrepaidGiveaway{ID: g.ID, Months: g.Months, Winners: g.Quantity, Boosts: g.Quantity * config.perPremium, Date: time.Unix(int64(g.Date), 0)})
		case *tg.PrepaidStarsGiveaway:
			out.Prepaid = append(out.Prepaid, model.PrepaidGiveaway{ID: g.ID, Stars: g.Stars, Winners: g.Quantity, Boosts: g.Boosts, Date: time.Unix(int64(g.Date), 0)})
		}
	}
	return out, nil
}

func (s *Store) BoostFeatures(ctx context.Context, chat int64) (out model.BoostFeatures, err error) {
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return out, err
	}
	defer done()
	config := s.boostConfig()
	out = model.BoostFeatures{Group: !p.Rights.Broadcast, BoostLevels: config.channel, Wallpapers: boostWallpapers}
	if out.Group {
		out.BoostLevels = config.group
	}
	names, err := api.HelpGetPeerColors(ctx, 0)
	if err != nil {
		return out, boostError(err)
	}
	profiles, err := api.HelpGetPeerProfileColors(ctx, 0)
	if err != nil {
		return out, boostError(err)
	}
	out.NameColors, out.LinkStyles = colorLevels(names, out.Group)
	out.ProfileColors = profileLevels(profiles, out.Group)
	// How many wallpapers there are is not worth failing for.
	if raw, err := api.AccountGetChatThemes(ctx, 0); err == nil {
		if themes, ok := raw.(*tg.AccountThemes); ok && len(themes.Themes) > 0 {
			out.Wallpapers = len(themes.Themes)
		}
	}
	return out, nil
}

func minLevel(c tg.HelpPeerColorOption, group bool) (int, bool) {
	if group {
		return c.GetGroupMinLevel()
	}
	return c.GetChannelMinLevel()
}

// colorLevels counts the colors of names and the styles of links that each
// level adds: a color of stripes is a style of links alone.
func colorLevels(raw tg.HelpPeerColorsClass, group bool) (names, links map[int]int) {
	names, links = map[int]int{}, map[int]int{}
	list, ok := raw.(*tg.HelpPeerColors)
	if !ok {
		return names, links
	}
	for _, c := range list.Colors {
		level, ok := minLevel(c, group)
		if !ok {
			continue
		}
		links[level]++
		if set, ok := c.Colors.(*tg.HelpPeerColorSet); !ok || len(set.Colors) < 2 {
			names[level]++
		}
	}
	return names, links
}

// profileLevels counts the colors of a cover that each level adds. The ones
// free of a level come with the first that adds any.
func profileLevels(raw tg.HelpPeerColorsClass, group bool) map[int]int {
	out := map[int]int{}
	list, ok := raw.(*tg.HelpPeerColors)
	if !ok {
		return out
	}
	free, first := 0, 0
	for _, c := range list.Colors {
		level, _ := minLevel(c, group)
		if level <= 0 {
			free++
			continue
		}
		out[level]++
		if first == 0 || level < first {
			first = level
		}
	}
	if free > 0 {
		out[first] += free
	}
	return out
}

func (s *Store) MyBoosts(ctx context.Context, chat int64) (out model.MyBoosts, err error) {
	ctx, api, _, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return out, err
	}
	defer done()
	out.Premium = s.Premium().Active
	mine, err := api.PremiumGetMyBoosts(ctx)
	if tgerr.Is(err, "BOOSTS_EMPTY") {
		return out, nil
	}
	if err != nil {
		return out, boostError(err)
	}
	s.rememberPeers(mine.Users, mine.Chats)
	now := time.Now()
	for _, b := range mine.MyBoosts {
		slot := model.BoostSlot{ID: b.Slot, Expires: time.Unix(int64(b.Expires), 0)}
		if b.CooldownUntilDate > 0 {
			slot.Cooldown = time.Unix(int64(b.CooldownUntilDate), 0)
		}
		if b.Peer != nil {
			slot.Chat = s.personChat(peerID(b.Peer))
		}
		switch {
		case slot.Chat.ID == 0 && slot.Wait(now) == 0:
			out.Free = append(out.Free, b.Slot)
		case slot.Chat.ID == chat:
			out.Here = append(out.Here, b.Slot)
		default:
			out.Other = append(out.Other, slot)
		}
	}
	return out, nil
}

func (s *Store) ApplyBoosts(ctx context.Context, chat int64, slots []int) error {
	if !s.BoostOffered(chat) {
		return model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	r := &tg.PremiumApplyBoostRequest{Peer: p.input()}
	r.SetSlots(slots)
	mine, err := api.PremiumApplyBoost(ctx, r)
	if err != nil {
		return boostError(err)
	}
	s.rememberPeers(mine.Users, mine.Chats)
	if !p.Rights.Broadcast {
		// Boosts may let the account write where the group's members may not.
		_ = s.RefreshSendPermissions(ctx, chat)
	}
	return nil
}

func (s *Store) Boosters(ctx context.Context, chat int64, gifts bool, offset string) (out model.BoostPage, err error) {
	if !s.BoostsAvailable(chat) {
		return out, model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return out, err
	}
	defer done()
	limit := boostersMore
	if offset == "" {
		limit = boostersFirst
	}
	list, err := api.PremiumGetBoostsList(ctx, &tg.PremiumGetBoostsListRequest{Gifts: gifts, Peer: p.input(), Offset: offset, Limit: limit})
	if err != nil {
		return out, boostError(err)
	}
	s.rememberPeers(list.Users, nil)
	out.Total, out.Next = list.Count, list.NextOffset
	for _, b := range list.Boosts {
		boost := model.Boost{
			ID: b.ID, Date: time.Unix(int64(b.Date), 0), Expires: time.Unix(int64(b.Expires), 0),
			Multiplier: max(1, b.Multiplier), Stars: b.Stars, Gift: b.Gift, Giveaway: b.Giveaway, Unclaimed: b.Unclaimed,
		}
		if b.UserID != 0 {
			boost.User = s.personChat(peerID(&tg.PeerUser{UserID: b.UserID}))
		}
		out.Boosts = append(out.Boosts, boost)
	}
	return out, nil
}

func (s *Store) BoostRules(ctx context.Context, chat int64) (out model.BoostRules, err error) {
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return out, err
	}
	defer done()
	if p.Kind != "channel" || p.Rights.Broadcast {
		return out, model.ErrChatInaccessible
	}
	res, err := api.ChannelsGetFullChannel(ctx, &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash})
	if err != nil {
		return out, boostError(err)
	}
	s.rememberPeers(res.Users, res.Chats)
	full, ok := res.FullChat.(*tg.ChannelFull)
	if !ok {
		return out, model.ErrChatInaccessible
	}
	out.ToLift = min(full.BoostsUnrestrict, model.MaxBoostsToLift)
	for _, raw := range res.Chats {
		if ch, ok := raw.(*tg.Channel); ok && ch.ID == p.ID {
			out.Can = ch.Creator || ch.AdminRights.BanUsers
			out.Limited = ch.SlowmodeEnabled || (model.ChannelManage{Restrictions: groupRestrictions(ch.DefaultBannedRights), SlowMode: full.SlowmodeSeconds}).HasSendRestrictions()
		}
	}
	return out, nil
}

func (s *Store) SetBoostsToLift(ctx context.Context, chat int64, boosts int) error {
	if boosts < 0 || boosts > model.MaxBoostsToLift {
		return model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	if m, ok := p.management(); !ok || m.Kind != model.Supergroup || !m.CanEditPermissions() {
		return model.ErrChatInaccessible
	}
	updates, err := api.ChannelsSetBoostsToUnblockRestrictions(ctx, &tg.ChannelsSetBoostsToUnblockRestrictionsRequest{Channel: &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}, Boosts: boosts})
	if tgerr.Is(err, "CHAT_NOT_MODIFIED") {
		return nil
	}
	if err != nil {
		return boostError(err)
	}
	return s.Handle(ctx, updates)
}
