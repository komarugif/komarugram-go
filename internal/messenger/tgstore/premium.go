// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// Premium implements model.PremiumSource.
func (s *Store) Premium() model.Premium {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.premium.Limits == nil {
		return model.PremiumFromConfig(s.me.Premium, nil)
	}
	return s.premium
}

// Wallet implements model.WalletSource.
func (s *Store) Wallet() model.WalletConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.wallet.BotUsername == "" {
		return walletFromConfig(nil)
	}
	return s.wallet
}

// walletFromConfig reads wallet_available and old_wallet_bot_username from
// Telegram's appConfig, matching Telegram Desktop's AppConfig defaults.
func walletFromConfig(config map[string]any) model.WalletConfig {
	w := model.WalletConfig{Available: true, BotUsername: "wallet", MinimumTransfer: 100_000_000, GaslessMinimum: 100_000_000}
	if config == nil {
		return w
	}
	if v, ok := config["wallet_available"].(bool); ok {
		w.Available = v
	}
	if v, ok := config["wallet_transfer_min_nanos"].(float64); ok && v >= 1 && v < 1<<63 {
		w.MinimumTransfer = uint64(v)
	}
	if v, ok := config["wallet_gasless_min_nanos"].(float64); ok && v >= 1 && v <= 1<<53 && v == float64(uint64(v)) {
		w.GaslessMinimum = uint64(v)
	}
	if v, ok := config["old_wallet_bot_username"].(string); ok {
		if u := strings.TrimPrefix(strings.TrimSpace(v), "@"); u != "" {
			w.BotUsername = u
		}
	}
	return w
}

// loadAppConfig reads the client configuration for the limits Premium
// raises and whether the account is frozen. Without it the fallback values
// stand, so a failure is only logged.
func (s *Store) loadAppConfig(ctx context.Context, api *tg.Client, active bool) {
	var config map[string]any
	answer, err := api.HelpGetAppConfig(ctx, 0)
	if err != nil {
		log.Printf("tgstore: client configuration: %v", err)
	} else if c, ok := answer.(*tg.HelpAppConfig); ok {
		config, _ = jsonValue(c.Config).(map[string]any)
	}
	premium := model.PremiumFromConfig(active, config)
	if err != nil {
		s.publish(func() { s.premium = premium })
		return
	}
	caps := model.PrivacyCapabilities{}
	caps.RestrictMessagesWithoutPremium, _ = config["new_noncontact_peers_require_premium_without_ownpremium"].(bool)
	if available, _ := config["stars_paid_messages_available"].(bool); available {
		caps.MaxMessageStars = 10_000
		if limit, ok := config["stars_paid_message_amount_max"].(float64); ok && limit >= 1 && limit <= 1<<31-1 {
			caps.MaxMessageStars = int64(limit)
		}
	}
	freeze := freezeFromConfig(config)
	wallet := walletFromConfig(config)
	period := time.Hour
	if seconds, ok := config["chatlist_update_period"].(float64); ok && seconds >= 1 && seconds < float64((1<<63-1)/time.Second) {
		period = time.Duration(seconds) * time.Second
	}
	s.publish(func() {
		s.premium, s.freeze, s.folderUpdatePeriod, s.wallet = premium, freeze, period, wallet
		limits := channelLimits(config)
		s.channelLimits = &limits
		s.boosts = boostConfigFrom(config)
		s.speech.configure(config, time.Now())
		s.newsAccess, _ = config["news_feed"].(string)
		staking, _ := config["wallet_staking"].(bool)
		s.walletStaking.Store(staking)
		s.newsTranslation.posts, _ = config["feed_translations_mode_nopremium"].(bool)
		s.newsTranslation.channels, _ = config["feed_translations_neighbors_nopremium"].(bool)
		s.giftConvertPeriod = 0
		if seconds, ok := config["stargifts_convert_period_max"].(float64); ok && seconds >= 1 && seconds <= 1<<31-1 {
			s.giftConvertPeriod = time.Duration(seconds) * time.Second
		}
		s.pinnedGifts = 0
		if limit, ok := config["stargifts_pinned_to_top_limit"].(float64); ok && limit >= 1 && limit <= 100 {
			s.pinnedGifts = int(limit)
		}
		s.giftMessageLimit = 0
		if limit, ok := config["stargifts_message_length_max"].(float64); ok && limit >= 1 && limit <= 4096 {
			s.giftMessageLimit = int(limit)
		}
		s.giftMarketTerms = giftMarketFromConfig(config)
		s.privacyCapabilities = caps
	})
}

// jsonValue turns Telegram's JSON into what encoding/json would decode it to.
func jsonValue(v tg.JSONValueClass) any {
	switch v := v.(type) {
	case *tg.JSONBool:
		return v.Value
	case *tg.JSONNumber:
		return v.Value
	case *tg.JSONString:
		return v.Value
	case *tg.JSONArray:
		values := make([]any, len(v.Value))
		for i, item := range v.Value {
			values[i] = jsonValue(item)
		}
		return values
	case *tg.JSONObject:
		values := make(map[string]any, len(v.Value))
		for _, field := range v.Value {
			values[field.Key] = jsonValue(field.Value)
		}
		return values
	}
	return nil
}

// emojiStatus is the custom emoji a user shows beside the name, 0 for none
// or one that has expired.
func emojiStatus(status tg.EmojiStatusClass, now time.Time) int64 {
	var id int64
	var until int
	switch s := status.(type) {
	case *tg.EmojiStatus:
		id, until = s.DocumentID, s.Until
	case *tg.EmojiStatusCollectible:
		id, until = s.DocumentID, s.Until
	}
	if until != 0 && time.Unix(int64(until), 0).Before(now) {
		return 0
	}
	return id
}

// userBadges are the marks beside u's name.
func userBadges(u *tg.User, now time.Time) model.Badges {
	return model.Badges{
		Premium: u.Premium, EmojiStatus: emojiStatus(u.EmojiStatus, now),
		Verified: u.Verified, Scam: u.Scam, Fake: u.Fake, BotVerification: u.BotVerificationIcon,
		User: u.ID,
	}
}

// channelBadges are the marks beside c's title. A channel has no Premium of
// its own, but may have an emoji status.
func channelBadges(c *tg.Channel, now time.Time) model.Badges {
	return model.Badges{
		EmojiStatus: emojiStatus(c.EmojiStatus, now), Channel: c.ID,
		Verified: c.Verified, Scam: c.Scam, Fake: c.Fake, BotVerification: c.BotVerificationIcon,
	}
}
