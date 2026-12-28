// SPDX-License-Identifier: Unlicense OR MIT

package settingrules

import (
	"slices"
	"strconv"
	"strings"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// GiftOptions are the switches of the gifts taken, whose texts are
// "privacy.rules." and the option.
var GiftOptions = []string{"gift_button", "gift_unlimited", "gift_limited", "gift_collectible", "gift_premium", "gift_channels"}

// PrivacyKeys are the rules of Telegram's privacy the settings list.
var PrivacyKeys = [...]model.PrivacyKey{
	model.PrivacyPhone, model.PrivacyLastSeen, model.PrivacyPhoto,
	model.PrivacyForwards, model.PrivacyCalls, model.PrivacyVoice,
	model.PrivacyMessages, model.PrivacyBirthday, model.PrivacyGifts,
	model.PrivacyBio, model.PrivacyMusic, model.PrivacyInvites,
}

// PrivacyTitle names a rule.
func PrivacyTitle(l localization.Catalog, key model.PrivacyKey) string {
	return l.T("privacy.rules." + string(key))
}

// PrivacyAudienceLabel names whom a rule lets.
func PrivacyAudienceLabel(l localization.Catalog, audience model.PrivacyAudience) string {
	return l.T("privacy.rules.audience." + string(audience))
}

// PrivacySummary is a rule in a few words: whom it lets, and how many
// exceptions it has.
func PrivacySummary(l localization.Catalog, r model.PrivacyRule) string {
	text := PrivacyAudienceLabel(l, r.Audience)
	var extras []string
	if n := len(r.Deny); n != 0 {
		extras = append(extras, "−"+strconv.Itoa(n))
	}
	if n := len(r.Allow); n != 0 {
		extras = append(extras, "+"+strconv.Itoa(n))
	}
	if len(extras) != 0 {
		text += " (" + strings.Join(extras, ", ") + ")"
	}
	return text
}

// PrivacyOptions are whom the rule key can let, when it is current's now.
func PrivacyOptions(key model.PrivacyKey, current model.PrivacyAudience, caps model.PrivacyCapabilities) []model.PrivacyAudience {
	options := []model.PrivacyAudience{model.PrivacyEveryone, model.PrivacyContacts, model.PrivacyNobody}
	if key == model.PrivacyMessages {
		options = []model.PrivacyAudience{model.PrivacyEveryone, model.PrivacyRestricted}
		if caps.MaxMessageStars > 0 || current == model.PrivacyPaid {
			options = append(options, model.PrivacyPaid)
		}
	}
	if current == model.PrivacyCloseFriends {
		options = append(options, model.PrivacyCloseFriends)
	}
	return options
}

// PrivacyLocked reports whether option takes Premium, which the account has
// not.
func PrivacyLocked(key model.PrivacyKey, option, current model.PrivacyAudience, caps model.PrivacyCapabilities) bool {
	return option != current && !caps.Premium && (key == model.PrivacyVoice && option != model.PrivacyEveryone ||
		option == model.PrivacyRestricted && !caps.RestrictMessagesWithoutPremium || option == model.PrivacyPaid)
}

// PrivacySuggested is s as the settings start to change it: Telegram Desktop
// suggests exceptions for when the audience is narrowed.
func PrivacySuggested(key model.PrivacyKey, s model.PrivacySettings) model.PrivacySettings {
	if s.Rule.Audience == model.PrivacyEveryone {
		switch key {
		case model.PrivacyInvites:
			s.Rule.AllowPremium = true
		case model.PrivacyGifts:
			s.Rule.AllowBots = true
		}
	}
	return s
}

// PrivacyAllows reports whether r may let more than its audience.
func PrivacyAllows(r model.PrivacyRule) bool {
	switch r.Audience {
	case model.PrivacyContacts, model.PrivacyNobody, model.PrivacyCloseFriends, model.PrivacyPaid:
		return true
	}
	return false
}

// PrivacyDenies reports whether the rule r of key may leave out some of its
// audience.
func PrivacyDenies(key model.PrivacyKey, r model.PrivacyRule) bool {
	switch r.Audience {
	case model.PrivacyEveryone:
		return key != model.PrivacyMessages
	case model.PrivacyContacts, model.PrivacyCloseFriends:
		return true
	}
	return false
}

// PrivacyPersisted is draft as it is saved over base: without what its
// audience has no place for.
func PrivacyPersisted(key model.PrivacyKey, base, draft model.PrivacySettings) model.PrivacySettings {
	out, same := draft, draft.Rule.Audience == base.Rule.Audience
	if !PrivacyAllows(draft.Rule) {
		out.Rule.Allow, out.Rule.AllowPremium, out.Rule.AllowBots = nil, false, false
		if same {
			out.Rule.Allow, out.Rule.AllowPremium, out.Rule.AllowBots = base.Rule.Allow, base.Rule.AllowPremium, base.Rule.AllowBots
		}
	}
	if !PrivacyDenies(key, draft.Rule) {
		out.Rule.Deny, out.Rule.DenyBots, out.Rule.DenyContacts = nil, false, false
		if same {
			out.Rule.Deny, out.Rule.DenyBots, out.Rule.DenyContacts = base.Rule.Deny, base.Rule.DenyBots, base.Rule.DenyContacts
		}
	}
	if key == model.PrivacyLastSeen && out.Rule.Audience == model.PrivacyEveryone && len(out.Rule.Deny) == 0 {
		out.HideReadTime = base.HideReadTime
	}
	return out
}

// PrivacyChanged reports whether draft, as it is saved, differs from base. The
// price of messages is not looked at.
func PrivacyChanged(key model.PrivacyKey, base, draft model.PrivacySettings) bool {
	draft = PrivacyPersisted(key, base, draft)
	return !draft.Rule.Equal(base.Rule) || draft.Discovery != base.Discovery || draft.HideReadTime != base.HideReadTime || draft.Gifts != base.Gifts
}

// PrivacyExceptionTitle names the exceptions of key: those let with allow, or
// else those left out.
func PrivacyExceptionTitle(l localization.Catalog, key model.PrivacyKey, allow bool) string {
	switch key {
	case model.PrivacyMessages:
		return l.T("privacy.rules.free")
	case model.PrivacyLastSeen, model.PrivacyPhoto, model.PrivacyBio, model.PrivacyMusic, model.PrivacyBirthday:
		if allow {
			return l.T("privacy.rules.always_share")
		}
		return l.T("privacy.rules.never_share")
	}
	if allow {
		return l.T("privacy.rules.allow")
	}
	return l.T("privacy.rules.deny")
}

// PrivacyExceptionCount is how many exceptions r has, in words.
func PrivacyExceptionCount(l localization.Catalog, r model.PrivacyRule, allow bool) string {
	n := len(r.Deny)
	kinds := []bool{r.DenyBots}
	if allow {
		n, kinds = len(r.Allow), []bool{r.AllowPremium, r.AllowBots}
	}
	for _, on := range kinds {
		if on {
			n++
		}
	}
	if n == 0 {
		return l.T("privacy.rules.add_exceptions")
	}
	return strconv.Itoa(n)
}

// PrivacyExceptionKinds are the kinds of people the exceptions of key offer
// beside the chats: Premium users and bots.
func PrivacyExceptionKinds(key model.PrivacyKey, r model.PrivacyRule, allow bool) (premium, bots bool) {
	return allow && (key == model.PrivacyInvites || r.AllowPremium), key == model.PrivacyGifts || allow && r.AllowBots || !allow && r.DenyBots
}

// SetPrivacyExceptions makes ids the exceptions of r: one is not let and left
// out at once.
func SetPrivacyExceptions(r *model.PrivacyRule, allow bool, ids []int64) {
	other := func(from []int64) []int64 {
		return slices.DeleteFunc(slices.Clone(from), func(id int64) bool { return slices.Contains(ids, id) })
	}
	if allow {
		r.Allow, r.Deny = slices.Clone(ids), other(r.Deny)
	} else {
		r.Deny, r.Allow = slices.Clone(ids), other(r.Allow)
	}
}

// SetPrivacyBots makes bots an exception of r, or not.
func SetPrivacyBots(r *model.PrivacyRule, allow, on bool) {
	if allow {
		r.AllowBots, r.DenyBots = on, r.DenyBots && !on
	} else {
		r.DenyBots, r.AllowBots = on, r.AllowBots && !on
	}
}

// PrivacyPrice is the price of a message the settings start from, and the
// highest one.
func PrivacyPrice(base model.PrivacySettings, caps model.PrivacyCapabilities) (price, highest int64) {
	if price = base.Stars; price < 1 {
		price = max(1, min(10, caps.MaxMessageStars))
	}
	return price, max(caps.MaxMessageStars, base.Stars)
}

// GiftsTaken are the switches of GiftOptions as g has them.
func GiftsTaken(g model.PrivacyGiftsSettings) [6]bool {
	return [6]bool{g.ShowButton, !g.BlockUnlimited, !g.BlockLimited, !g.BlockCollectible, !g.BlockPremium, !g.BlockChannels}
}

// GiftsOf is what the switches of GiftOptions say.
func GiftsOf(taken [6]bool) model.PrivacyGiftsSettings {
	return model.PrivacyGiftsSettings{ShowButton: taken[0], BlockUnlimited: !taken[1], BlockLimited: !taken[2],
		BlockCollectible: !taken[3], BlockPremium: !taken[4], BlockChannels: !taken[5]}
}
