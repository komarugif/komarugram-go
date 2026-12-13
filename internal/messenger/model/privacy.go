// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
	"slices"
)

type PrivacyKey string

const (
	PrivacyPhone     PrivacyKey = "phone"
	PrivacyDiscovery PrivacyKey = "discovery"
	PrivacyLastSeen  PrivacyKey = "last_seen"
	PrivacyPhoto     PrivacyKey = "photo"
	PrivacyForwards  PrivacyKey = "forwards"
	PrivacyCalls     PrivacyKey = "calls"
	PrivacyP2P       PrivacyKey = "p2p"
	PrivacyVoice     PrivacyKey = "voice"
	PrivacyMessages  PrivacyKey = "messages"
	PrivacyBirthday  PrivacyKey = "birthday"
	PrivacyGifts     PrivacyKey = "gifts"
	PrivacyBio       PrivacyKey = "bio"
	PrivacyMusic     PrivacyKey = "music"
	PrivacyInvites   PrivacyKey = "invites"
)

type PrivacyAudience string

const (
	PrivacyEveryone     PrivacyAudience = "everyone"
	PrivacyContacts     PrivacyAudience = "contacts"
	PrivacyNobody       PrivacyAudience = "nobody"
	PrivacyCloseFriends PrivacyAudience = "close_friends"
	PrivacyRestricted   PrivacyAudience = "restricted"
	PrivacyPaid         PrivacyAudience = "paid"
)

type PrivacyRule struct {
	Audience PrivacyAudience
	// Allow and Deny contain dialog IDs. A group exception applies to its members.
	Allow, Deny                                     []int64
	AllowPremium, AllowBots, DenyBots, DenyContacts bool
}

func (r PrivacyRule) Equal(other PrivacyRule) bool {
	return r.Audience == other.Audience && slices.Equal(r.Allow, other.Allow) &&
		slices.Equal(r.Deny, other.Deny) && r.AllowPremium == other.AllowPremium &&
		r.AllowBots == other.AllowBots && r.DenyBots == other.DenyBots && r.DenyContacts == other.DenyContacts
}

type PrivacyGiftsSettings struct {
	ShowButton                                                                  bool
	BlockUnlimited, BlockLimited, BlockCollectible, BlockPremium, BlockChannels bool
}

type PrivacySettings struct {
	Rule PrivacyRule
	// The subsidiary options use separate Telegram keys or global fields.
	Discovery    PrivacyAudience
	HideReadTime bool
	Stars        int64
	Gifts        PrivacyGiftsSettings
	Peers        []Chat
}

type PrivacyCapabilities struct {
	Premium, RestrictMessagesWithoutPremium bool
	MaxMessageStars                         int64
}

var ErrPrivacyRequiresPremium = errors.New("privacy setting requires Telegram Premium")

type PrivacyStore interface {
	PrivacyCapabilities() PrivacyCapabilities
	ReadPrivacySummary(context.Context, PrivacyKey) (PrivacyRule, error)
	ReadPrivacy(context.Context, PrivacyKey) (PrivacySettings, error)
	SavePrivacy(context.Context, PrivacyKey, PrivacySettings, PrivacySettings) error
	PrivacyContacts(context.Context) ([]Chat, error)
}

// PrivacySync exposes changes from Telegram to any open settings window.
type PrivacySync interface {
	PrivacyChanges(since uint64) (revision uint64, keys []PrivacyKey)
	RefreshGlobalPrivacy(context.Context) error
}
