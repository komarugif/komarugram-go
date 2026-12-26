// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

func privacyKey(key model.PrivacyKey) tg.InputPrivacyKeyClass {
	switch key {
	case model.PrivacyPhone:
		return &tg.InputPrivacyKeyPhoneNumber{}
	case model.PrivacyDiscovery:
		return &tg.InputPrivacyKeyAddedByPhone{}
	case model.PrivacyLastSeen:
		return &tg.InputPrivacyKeyStatusTimestamp{}
	case model.PrivacyPhoto:
		return &tg.InputPrivacyKeyProfilePhoto{}
	case model.PrivacyForwards:
		return &tg.InputPrivacyKeyForwards{}
	case model.PrivacyCalls:
		return &tg.InputPrivacyKeyPhoneCall{}
	case model.PrivacyP2P:
		return &tg.InputPrivacyKeyPhoneP2P{}
	case model.PrivacyVoice:
		return &tg.InputPrivacyKeyVoiceMessages{}
	case model.PrivacyMessages:
		return &tg.InputPrivacyKeyNoPaidMessages{}
	case model.PrivacyBirthday:
		return &tg.InputPrivacyKeyBirthday{}
	case model.PrivacyGifts:
		return &tg.InputPrivacyKeyStarGiftsAutoSave{}
	case model.PrivacyBio:
		return &tg.InputPrivacyKeyAbout{}
	case model.PrivacyMusic:
		return &tg.InputPrivacyKeySavedMusic{}
	case model.PrivacyInvites:
		return &tg.InputPrivacyKeyChatInvite{}
	}
	return nil
}

func updatedPrivacyKey(key tg.PrivacyKeyClass) model.PrivacyKey {
	switch key.(type) {
	case *tg.PrivacyKeyPhoneNumber, *tg.PrivacyKeyAddedByPhone:
		return model.PrivacyPhone
	case *tg.PrivacyKeyStatusTimestamp:
		return model.PrivacyLastSeen
	case *tg.PrivacyKeyProfilePhoto:
		return model.PrivacyPhoto
	case *tg.PrivacyKeyForwards:
		return model.PrivacyForwards
	case *tg.PrivacyKeyPhoneCall:
		return model.PrivacyCalls
	case *tg.PrivacyKeyPhoneP2P:
		return model.PrivacyP2P
	case *tg.PrivacyKeyVoiceMessages:
		return model.PrivacyVoice
	case *tg.PrivacyKeyNoPaidMessages:
		return model.PrivacyMessages
	case *tg.PrivacyKeyBirthday:
		return model.PrivacyBirthday
	case *tg.PrivacyKeyStarGiftsAutoSave:
		return model.PrivacyGifts
	case *tg.PrivacyKeyAbout:
		return model.PrivacyBio
	case *tg.PrivacyKeySavedMusic:
		return model.PrivacyMusic
	case *tg.PrivacyKeyChatInvite:
		return model.PrivacyInvites
	}
	return ""
}

func (s *Store) PrivacyChanges(since uint64) (uint64, []model.PrivacyKey) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if since == s.privacyRevision {
		return since, nil
	}
	var keys []model.PrivacyKey
	for key, revision := range s.privacyRevisions {
		if revision > since {
			keys = append(keys, key)
		}
	}
	return s.privacyRevision, keys
}

func (s *Store) notePrivacyChanges(keys ...model.PrivacyKey) {
	if len(keys) == 0 || keys[0] == "" {
		return
	}
	s.publish(func() {
		if s.privacyRevisions == nil {
			s.privacyRevisions = make(map[model.PrivacyKey]uint64)
		}
		s.privacyRevision++
		for _, key := range keys {
			s.privacyRevisions[key] = s.privacyRevision
		}
	})
}

func (s *Store) RefreshGlobalPrivacy(ctx context.Context) error {
	api, err := s.privacyAPI()
	if err != nil {
		return err
	}
	_, err = s.readGlobalPrivacy(ctx, api)
	return err
}

func (s *Store) readGlobalPrivacy(ctx context.Context, api *tg.Client) (*tg.GlobalPrivacySettings, error) {
	s.archiveMuteMu.Lock()
	defer s.archiveMuteMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	g, err := api.AccountGetGlobalPrivacySettings(ctx)
	if err == nil {
		s.observeGlobalPrivacy(g)
	}
	return g, err
}

// observeGlobalPrivacy is called with archiveMuteMu held, in RPC order.
func (s *Store) observeGlobalPrivacy(g *tg.GlobalPrivacySettings) {
	prev := s.globalPrivacy
	s.globalPrivacy = g
	s.setOwnGiftButton(g.DisplayGiftsButton)
	if prev == nil {
		return
	}
	var keys []model.PrivacyKey
	if prev.HideReadMarks != g.HideReadMarks {
		keys = append(keys, model.PrivacyLastSeen)
	}
	if prev.NewNoncontactPeersRequirePremium != g.NewNoncontactPeersRequirePremium || prev.NoncontactPeersPaidStars != g.NoncontactPeersPaidStars {
		keys = append(keys, model.PrivacyMessages)
	}
	if prev.DisplayGiftsButton != g.DisplayGiftsButton || prev.DisallowedGifts != g.DisallowedGifts {
		keys = append(keys, model.PrivacyGifts)
	}
	s.notePrivacyChanges(keys...)
}

func (s *Store) privacyAPI() (*tg.Client, error) {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	if s.history.api == nil || s.history.closing {
		return nil, errNotConnected
	}
	return s.history.api, nil
}

func (s *Store) PrivacyCapabilities() model.PrivacyCapabilities {
	s.mu.RLock()
	defer s.mu.RUnlock()
	caps := s.privacyCapabilities
	caps.Premium = s.me.Premium
	return caps
}

func (s *Store) ReadPrivacySummary(ctx context.Context, key model.PrivacyKey) (model.PrivacyRule, error) {
	// The audience for messages is itself stored in the global settings.
	if key == model.PrivacyMessages {
		settings, err := s.ReadPrivacy(ctx, key)
		return settings.Rule, err
	}
	api, err := s.privacyAPI()
	if err != nil {
		return model.PrivacyRule{}, err
	}
	rule, _, err := s.readPrivacyRule(ctx, api, key)
	return rule, err
}

func (s *Store) ReadPrivacy(ctx context.Context, key model.PrivacyKey) (model.PrivacySettings, error) {
	var settings model.PrivacySettings
	api, err := s.privacyAPI()
	if err != nil {
		return settings, err
	}
	if key == model.PrivacyLastSeen || key == model.PrivacyMessages || key == model.PrivacyGifts {
		global, err := s.readGlobalPrivacy(ctx, api)
		if err != nil {
			return settings, err
		}
		switch key {
		case model.PrivacyLastSeen:
			settings.HideReadTime = global.HideReadMarks
		case model.PrivacyGifts:
			g := global.DisallowedGifts
			settings.Gifts = model.PrivacyGiftsSettings{
				ShowButton: global.DisplayGiftsButton, BlockUnlimited: g.DisallowUnlimitedStargifts,
				BlockLimited: g.DisallowLimitedStargifts, BlockCollectible: g.DisallowUniqueStargifts,
				BlockPremium: g.DisallowPremiumGifts, BlockChannels: g.DisallowStargiftsFromChannels,
			}
		case model.PrivacyMessages:
			settings.Stars = global.NoncontactPeersPaidStars
			switch {
			case settings.Stars > 0:
				settings.Rule.Audience = model.PrivacyPaid
				rule, peers, err := s.readPrivacyRule(ctx, api, key)
				settings.Rule.Allow, settings.Peers = rule.Allow, peers
				return settings, err
			case global.NewNoncontactPeersRequirePremium:
				settings.Rule.Audience = model.PrivacyRestricted
			default:
				settings.Rule.Audience = model.PrivacyEveryone
			}
			return settings, nil
		}
	}
	settings.Rule, settings.Peers, err = s.readPrivacyRule(ctx, api, key)
	if err != nil {
		return settings, err
	}
	if key == model.PrivacyPhone {
		discovery, _, err := s.readPrivacyRule(ctx, api, model.PrivacyDiscovery)
		if err != nil {
			return settings, err
		}
		settings.Discovery = discovery.Audience
		// Telegram only offers Everybody and My Contacts for phone discovery.
		if settings.Discovery != model.PrivacyContacts {
			settings.Discovery = model.PrivacyEveryone
		}
	}
	return settings, nil
}

func (s *Store) readPrivacyRule(ctx context.Context, api *tg.Client, key model.PrivacyKey) (model.PrivacyRule, []model.Chat, error) {
	input := privacyKey(key)
	if input == nil {
		return model.PrivacyRule{}, nil, fmt.Errorf("unknown privacy key %q", key)
	}
	answer, err := api.AccountGetPrivacy(ctx, input)
	if err != nil {
		return model.PrivacyRule{}, nil, err
	}
	return s.privacyRule(answer)
}

func (s *Store) privacyRule(answer *tg.AccountPrivacyRules) (model.PrivacyRule, []model.Chat, error) {
	peers := s.peerList(answer.Users, answer.Chats)
	groups := make(map[int64]int64, len(answer.Chats))
	for _, chat := range answer.Chats {
		switch c := chat.(type) {
		case *tg.Chat:
			groups[c.ID] = peerID(&tg.PeerChat{ChatID: c.ID})
		case *tg.ChatForbidden:
			groups[c.ID] = peerID(&tg.PeerChat{ChatID: c.ID})
		case *tg.Channel:
			if groups[c.ID] == 0 {
				groups[c.ID] = peerID(&tg.PeerChannel{ChannelID: c.ID})
			}
		case *tg.ChannelForbidden:
			if groups[c.ID] == 0 {
				groups[c.ID] = peerID(&tg.PeerChannel{ChannelID: c.ID})
			}
		}
	}
	groupIDs := func(ids []int64) []int64 {
		out := make([]int64, 0, len(ids))
		for _, id := range ids {
			if channel := groups[id]; channel != 0 {
				out = append(out, channel)
			} else {
				out = append(out, peerID(&tg.PeerChat{ChatID: id}))
			}
		}
		return out
	}
	var rule model.PrivacyRule
	setAudience := func(option model.PrivacyAudience) {
		if rule.Audience == "" {
			rule.Audience = option
		}
	}
	seen := make(map[int64]bool)
	addPeers := func(target *[]int64, ids []int64) {
		for _, id := range ids {
			if !seen[id] {
				*target = append(*target, id)
				seen[id] = true
			}
		}
	}
	for _, value := range answer.Rules {
		switch v := value.(type) {
		case *tg.PrivacyValueAllowUsers:
			addPeers(&rule.Allow, v.Users)
		case *tg.PrivacyValueDisallowUsers:
			addPeers(&rule.Deny, v.Users)
		case *tg.PrivacyValueAllowChatParticipants:
			addPeers(&rule.Allow, groupIDs(v.Chats))
		case *tg.PrivacyValueDisallowChatParticipants:
			addPeers(&rule.Deny, groupIDs(v.Chats))
		case *tg.PrivacyValueAllowAll:
			setAudience(model.PrivacyEveryone)
		case *tg.PrivacyValueAllowContacts:
			setAudience(model.PrivacyContacts)
		case *tg.PrivacyValueDisallowAll:
			setAudience(model.PrivacyNobody)
		case *tg.PrivacyValueAllowCloseFriends:
			setAudience(model.PrivacyCloseFriends)
		case *tg.PrivacyValueAllowPremium:
			rule.AllowPremium = true
		case *tg.PrivacyValueAllowBots:
			rule.AllowBots = true
		case *tg.PrivacyValueDisallowBots:
			rule.DenyBots = true
		case *tg.PrivacyValueDisallowContacts:
			rule.DenyContacts = true
		default:
			return model.PrivacyRule{}, nil, fmt.Errorf("unsupported Telegram privacy rule %T", value)
		}
	}
	if rule.Audience == "" {
		// MTProto denies by default. Some responses omit the final DisallowAll.
		rule.Audience = model.PrivacyNobody
	}
	var chats []model.Chat
	for _, ids := range [][]int64{rule.Allow, rule.Deny} {
		for _, id := range ids {
			chats = append(chats, s.chatFor(id, peers))
		}
	}
	return rule, chats, nil
}

func (s *Store) PrivacyContacts(ctx context.Context) ([]model.Chat, error) {
	api, err := s.privacyAPI()
	if err != nil {
		return nil, err
	}
	answer, err := api.ContactsGetContacts(ctx, 0)
	if err != nil {
		return nil, err
	}
	contacts, ok := answer.(*tg.ContactsContacts)
	if !ok {
		return nil, nil
	}
	peers := s.peerList(contacts.Users, nil)
	chats := make([]model.Chat, 0, len(contacts.Contacts))
	for _, contact := range contacts.Contacts {
		chats = append(chats, s.chatFor(contact.UserID, peers))
	}
	return chats, nil
}

func (s *Store) privacyExceptions(ids []int64) ([]tg.InputUserClass, []int64, error) {
	h := s.history
	h.mu.Lock()
	defer h.mu.Unlock()
	var users []tg.InputUserClass
	var chats []int64
	for _, id := range ids {
		switch peer := chatPeer(id).(type) {
		case *tg.PeerUser:
			p := h.peers[id]
			if p.Kind != "user" || p.Hash == 0 || p.Rights.Self {
				return nil, nil, fmt.Errorf("privacy exception user %d is unavailable", id)
			}
			users = append(users, p.inputUser())
		case *tg.PeerChat:
			chats = append(chats, peer.ChatID)
		case *tg.PeerChannel:
			chats = append(chats, peer.ChannelID)
		default:
			return nil, nil, errors.New("invalid privacy exception")
		}
	}
	return users, chats, nil
}

func (s *Store) privacyInput(rule model.PrivacyRule) ([]tg.InputPrivacyRuleClass, error) {
	var out []tg.InputPrivacyRuleClass
	if rule.Audience != model.PrivacyEveryone {
		users, chats, err := s.privacyExceptions(rule.Allow)
		if err != nil {
			return nil, err
		}
		if len(users) != 0 {
			out = append(out, &tg.InputPrivacyValueAllowUsers{Users: users})
		}
		if len(chats) != 0 {
			out = append(out, &tg.InputPrivacyValueAllowChatParticipants{Chats: chats})
		}
		if rule.AllowPremium {
			out = append(out, &tg.InputPrivacyValueAllowPremium{})
		}
		if rule.AllowBots {
			out = append(out, &tg.InputPrivacyValueAllowBots{})
		}
	}
	if rule.Audience != model.PrivacyNobody {
		users, chats, err := s.privacyExceptions(rule.Deny)
		if err != nil {
			return nil, err
		}
		if len(users) != 0 {
			out = append(out, &tg.InputPrivacyValueDisallowUsers{Users: users})
		}
		if len(chats) != 0 {
			out = append(out, &tg.InputPrivacyValueDisallowChatParticipants{Chats: chats})
		}
		if rule.DenyBots {
			out = append(out, &tg.InputPrivacyValueDisallowBots{})
		}
		if rule.DenyContacts {
			out = append(out, &tg.InputPrivacyValueDisallowContacts{})
		}
	}
	var base tg.InputPrivacyRuleClass
	switch rule.Audience {
	case model.PrivacyEveryone:
		base = &tg.InputPrivacyValueAllowAll{}
	case model.PrivacyContacts:
		base = &tg.InputPrivacyValueAllowContacts{}
	case model.PrivacyNobody:
		base = &tg.InputPrivacyValueDisallowAll{}
	case model.PrivacyCloseFriends:
		base = &tg.InputPrivacyValueAllowCloseFriends{}
	default:
		return nil, fmt.Errorf("invalid privacy audience %q", rule.Audience)
	}
	return append(out, base), nil
}

func (s *Store) setPrivacyRule(ctx context.Context, api *tg.Client, key model.PrivacyKey, rule model.PrivacyRule) error {
	input := privacyKey(key)
	if input == nil {
		return fmt.Errorf("unknown privacy key %q", key)
	}
	rules, err := s.privacyInput(rule)
	if err != nil {
		return err
	}
	answer, err := api.AccountSetPrivacy(ctx, &tg.AccountSetPrivacyRequest{Key: input, Rules: rules})
	if tgerr.Is(err, "PREMIUM_ACCOUNT_REQUIRED", "PREMIUM_REQUIRED") {
		return model.ErrPrivacyRequiresPremium
	}
	if err != nil {
		return err
	}
	s.rememberPeers(answer.Users, answer.Chats)
	return nil
}

func (s *Store) SavePrivacy(ctx context.Context, key model.PrivacyKey, before, after model.PrivacySettings) error {
	api, err := s.privacyAPI()
	if err != nil {
		return err
	}
	// Other windows share this store. Also reconcile writes that partly succeed.
	defer s.notePrivacyChanges(key)
	if key == model.PrivacyMessages {
		return s.saveMessagesPrivacy(ctx, api, before, after)
	}
	if !before.Rule.Equal(after.Rule) {
		if err := s.setPrivacyRule(ctx, api, key, after.Rule); err != nil {
			return err
		}
	}
	switch key {
	case model.PrivacyPhone:
		if after.Rule.Audience == model.PrivacyNobody && before.Discovery != after.Discovery {
			return s.setPrivacyRule(ctx, api, model.PrivacyDiscovery, model.PrivacyRule{Audience: after.Discovery})
		}
	case model.PrivacyLastSeen:
		if before.HideReadTime != after.HideReadTime {
			return s.changeGlobalPrivacy(ctx, api, func(g *tg.GlobalPrivacySettings) {
				g.SetHideReadMarks(after.HideReadTime)
			})
		}
	case model.PrivacyGifts:
		if before.Gifts != after.Gifts {
			return s.changeGlobalPrivacy(ctx, api, func(g *tg.GlobalPrivacySettings) {
				prev, next := before.Gifts, after.Gifts
				if prev.ShowButton != next.ShowButton {
					g.SetDisplayGiftsButton(next.ShowButton)
				}
				if prev.BlockUnlimited != next.BlockUnlimited || prev.BlockLimited != next.BlockLimited ||
					prev.BlockCollectible != next.BlockCollectible || prev.BlockPremium != next.BlockPremium ||
					prev.BlockChannels != next.BlockChannels {
					d := g.DisallowedGifts
					if prev.BlockUnlimited != next.BlockUnlimited {
						d.DisallowUnlimitedStargifts = next.BlockUnlimited
					}
					if prev.BlockLimited != next.BlockLimited {
						d.DisallowLimitedStargifts = next.BlockLimited
					}
					if prev.BlockCollectible != next.BlockCollectible {
						d.DisallowUniqueStargifts = next.BlockCollectible
					}
					if prev.BlockPremium != next.BlockPremium {
						d.DisallowPremiumGifts = next.BlockPremium
					}
					if prev.BlockChannels != next.BlockChannels {
						d.DisallowStargiftsFromChannels = next.BlockChannels
					}
					g.SetDisallowedGifts(d)
				}
			})
		}
	}
	return nil
}

func (s *Store) saveMessagesPrivacy(ctx context.Context, api *tg.Client, before, after model.PrivacySettings) error {
	mode := after.Rule.Audience
	var stars int64
	switch mode {
	case model.PrivacyPaid:
		stars = after.Stars
		if stars < 1 {
			return errors.New("paid messages require a positive price")
		}
		if before.Rule.Audience != mode || !before.Rule.Equal(after.Rule) {
			rule := model.PrivacyRule{Audience: model.PrivacyContacts, Allow: after.Rule.Allow}
			if err := s.setPrivacyRule(ctx, api, model.PrivacyMessages, rule); err != nil {
				return err
			}
		}
	case model.PrivacyRestricted, model.PrivacyEveryone:
	default:
		return fmt.Errorf("invalid message privacy audience %q", mode)
	}
	if before.Rule.Audience == mode && before.Stars == stars {
		return nil
	}
	return s.changeGlobalPrivacy(ctx, api, func(g *tg.GlobalPrivacySettings) {
		g.SetNewNoncontactPeersRequirePremium(mode == model.PrivacyRestricted)
		g.SetNoncontactPeersPaidStars(stars)
	})
}

// Global settings are replaced as a whole by Telegram. Share the archive
// settings' lock and carry forward every field the current edit leaves alone.
func (s *Store) changeGlobalPrivacy(ctx context.Context, api *tg.Client, apply func(*tg.GlobalPrivacySettings)) error {
	s.archiveMuteMu.Lock()
	defer s.archiveMuteMu.Unlock()
	g, err := api.AccountGetGlobalPrivacySettings(ctx)
	if err != nil {
		return err
	}
	apply(g)
	updated, err := api.AccountSetGlobalPrivacySettings(ctx, *g)
	if err == nil {
		s.observeGlobalPrivacy(updated)
	}
	if tgerr.Is(err, "PREMIUM_ACCOUNT_REQUIRED", "PREMIUM_REQUIRED") {
		return model.ErrPrivacyRequiresPremium
	}
	return err
}
