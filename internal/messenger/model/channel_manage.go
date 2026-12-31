// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// AdminRights also keeps the flags not offered by the channel editor.
type AdminRights uint32

const (
	AdminInfo AdminRights = 1 << iota
	AdminWelcome
	AdminPost
	AdminEditPosts
	AdminDeletePosts
	AdminPostStories
	AdminEditStories
	AdminDeleteStories
	AdminAdd
	AdminCalls
	AdminDirect
	AdminGrant
	AdminBlock
	AdminAnonymous
	AdminRanks
	AdminTopics
	AdminPinPosts
	AdminLinked
	AdminOther
	AdminVisible = AdminAnonymous - 1
)

// ManagedKind distinguishes the two kinds of group, which use different RPCs.
// The zero value keeps a channel snapshot a broadcast.
type ManagedKind uint8

const (
	Broadcast ManagedKind = iota
	Supergroup
	BasicGroup
)

// ChannelManage is a network snapshot. It never goes to the profile cache.
type ChannelManage struct {
	// StarsPerMessage is the group-wide price, independent of the current
	// account's exemption. Zero means that regular members can write for free.
	StarsPerMessage                                                         int
	PaidMessagesAvailable                                                   bool
	CanSetStickers                                                          bool
	Stickers, EmojiSet                                                      GroupStickerSet
	Kind                                                                    ManagedKind
	MembersHidden, AntiSpam, InviteBlocked, TagBlocked, Unrestricted        bool
	Admin, ChangeInfo, Forum, Gigagroup, JoinToSend, Linked                 bool
	HiddenHistory, HasGeo, CanSetUsername, ForumTabs, ForumSidebar          bool
	Restrictions                                                            GroupRestrictions
	SuggestGigagroup                                                        bool
	Restricted                                                              int
	SlowMode, BoostsToLift                                                  int
	Style                                                                   ChannelStyle
	Reactions                                                               AllowedReactions
	Owners                                                                  []InviteOwner
	Discussion                                                              DiscussionGroup
	Direct                                                                  ChannelMessages
	Permanent                                                               string
	ApplyToInvites                                                          bool
	Toggle                                                                  Username
	Limits                                                                  ChannelLimits
	Creator, CanViewMembers                                                 bool
	Rights                                                                  AdminRights
	Title, About, Username                                                  string
	Names                                                                   []Username
	JoinRequest, NoForwards, Signatures, SignatureProfiles, AutoTranslation bool
	Level, Admins, Members, Kicked, Requests, Links                         int
}

func (c ChannelManage) Can(r AdminRights) bool { return c.Creator || c.Rights&r == r }

func (c ChannelManage) Group() bool { return c.Kind != Broadcast }

func (c ChannelManage) CanEditInfo() bool {
	return c.Can(AdminInfo) || c.Group() && c.ChangeInfo
}

// CanEdit is also checked against the store's current rights for every step.
// Changing the group's information as a member grants no administrative rights.
func (c ChannelManage) CanEdit(k ChannelEdit) bool {
	if c.Kind == BasicGroup {
		switch k {
		case ChannelTitle, ChannelAbout:
			return c.CanEditInfo()
		case ChannelPermissions:
			return c.CanEditPermissions()
		case ChannelProtect, ChannelMigrate:
			return c.Creator
		}
		return false
	}
	switch k {
	case ChannelDeactivate, ChannelToggleName, ChannelOrder, ChannelUsername, ChannelProtect:
		return c.Creator
	case ChannelJoin:
		return c.Creator && (!c.Group() || c.CanApprove(c.PublicName() != ""))
	case ChannelGroupPrice:
		return c.Kind == Supergroup && c.PaidMessagesAvailable && c.CanEditPermissions()
	case ChannelPermissions, ChannelSlowMode, ChannelBoosts:
		return c.CanEditPermissions()
	case ChannelTitle, ChannelAbout:
		return c.CanEditInfo()
	case ChannelLink:
		if !c.Group() {
			return c.Can(AdminInfo)
		}
		return c.Kind == Supergroup && c.Linked && (c.Admin || c.Creator) && c.Can(AdminPinPosts) &&
			(!c.HiddenHistory || c.canChangeHistory())
	case ChannelHistory:
		return c.canChangeHistory() && c.privateHistory() && !c.Forum
	case ChannelForum:
		return c.ShowsForum() && (c.Forum || !c.Linked && c.Members >= c.Limits.ForumMin)
	case ChannelJoinToSend:
		return c.Kind == Supergroup && c.Creator && c.Linked
	case ChannelDirect, ChannelTranslation, ChannelSignatures:
		return !c.Group() && c.Can(AdminInfo)
	}
	return false
}

// EditorRules includes choices the owner can save by upgrading. The store
// checks CanEdit on the actual peer, never on this preview.
func (c ChannelManage) EditorRules() ChannelManage {
	if c.Kind == BasicGroup && c.Creator {
		c.Kind = Supergroup
	}
	return c
}

func (c ChannelManage) ShowsForum() bool {
	return c.Kind == Supergroup && c.Creator && !c.Gigagroup
}

func (c ChannelManage) canChangeHistory() bool {
	return c.Kind == Supergroup && c.Can(AdminBlock) && (c.PublicName() == "" && !c.HasGeo || c.Creator && c.CanSetUsername)
}

func (c ChannelManage) privateHistory() bool {
	return c.Kind == Supergroup && c.PublicName() == "" && !c.HasGeo && !c.Linked
}

// Keep the choice in the draft while topics hide it. Turning them back
// off before saving must not expose earlier messages.
func (c ChannelManage) HideHistory() bool {
	return c.HiddenHistory && !c.Forum
}

func (c ChannelManage) CanApprove(public bool) bool {
	if c.Group() {
		return !c.Linked || c.JoinToSend
	}
	return !public
}

// GroupMigration exposes the server-confirmed replacement. Looking it up
// never initiates a conversion.
type GroupMigration interface {
	MigratedGroup(int64) int64
	MigrateGroup(context.Context, int64) (int64, error)
}

// CanConvertToGigagroup follows the owner-only offer in Telegram Desktop
// and Android. The server may also send the offer with the full channel.
func (c ChannelManage) CanConvertToGigagroup() bool {
	const margin = 1000
	return c.Kind == Supergroup && c.Creator && !c.Gigagroup &&
		(c.SuggestGigagroup || c.Limits.MegagroupMax > margin && c.Members >= c.Limits.MegagroupMax-margin)
}

var ErrGroupTooSmall = errors.New("too few participants for a broadcast group")

// GigagroupConverter changes the existing supergroup in place. It is
// deliberately separate from SaveChannel and its retryable edit steps.
type GigagroupConverter interface {
	ConvertToGigagroup(context.Context, int64) error
}

type ChannelManager interface {
	ManageKind(int64) (ChatKind, bool)
	ChannelManage(context.Context, int64) (ChannelManage, error)
	ManageRevision(int64) uint64
	SaveChannel(context.Context, int64, ChannelEdit, ChannelManage) error
}

type ChannelLimits struct {
	HideMembersMin, AntiSpamMin, ForumMin, MegagroupMax                 int
	ReactionMax, WelcomeMax, EmojiPack                                  int
	SubscriptionMax                                                     int
	PriceMax, PriceDefault, Commission, WithdrawRate                    int
	Translation, ReplyIcon, Pattern, Status, Wallpaper, CustomWallpaper int
}

func DefaultChannelLimits() ChannelLimits {
	return ChannelLimits{WelcomeMax: 5, MegagroupMax: 200000, HideMembersMin: 100, AntiSpamMin: 100, ForumMin: 200, ReactionMax: 11, SubscriptionMax: 2500, PriceMax: 10000, PriceDefault: 10, Commission: 850, WithdrawRate: 1300, Translation: 3, ReplyIcon: 4, Pattern: 7, Status: 8, Wallpaper: 9, CustomWallpaper: 10}
}

type ChannelEdit int

const (
	ChannelClean ChannelEdit = iota
	ChannelDeactivate
	ChannelToggleName
	ChannelOrder
	ChannelUsername
	ChannelJoin
	ChannelProtect
	ChannelLink
	ChannelDirect
	ChannelTitle
	ChannelAbout
	ChannelTranslation
	ChannelSignatures
	ChannelPermissions
	ChannelSlowMode
	ChannelBoosts
	ChannelGroupPrice
	ChannelHistory
	ChannelForum
	ChannelJoinToSend
	ChannelMigrate
)

// NextEdit orders the RPCs. The caller advances only after acknowledgement.
func (a ChannelManage) NextEdit(b ChannelManage) ChannelEdit {
	switch {
	case a.Kind == BasicGroup && (b.PublicName() != "" || a.HiddenHistory != b.HiddenHistory || a.Forum != b.Forum || a.JoinRequest != b.JoinRequest || a.SlowMode != b.SlowMode || a.BoostsToLift != b.BoostsToLift):
		// Ask before sending even the ordinary edits in the same save.
		return ChannelMigrate
	case b.PublicName() == "" && len(a.ActiveNames()) > 0:
		return ChannelDeactivate
	case a.NameToggle(b).Name != "":
		return ChannelToggleName
	case !slices.Equal(a.ActiveNames(), b.ActiveNames()):
		return ChannelOrder
	case a.Username != b.Username:
		return ChannelUsername
	case a.Discussion.Chat.ID != b.Discussion.Chat.ID:
		return ChannelLink
	case a.Direct != b.Direct:
		return ChannelDirect
	case a.Title != b.Title:
		return ChannelTitle
	case a.About != b.About:
		return ChannelAbout
	case !a.Forum && b.privateHistory() && a.HiddenHistory != b.HideHistory():
		return ChannelHistory
	case a.Kind == Supergroup && a.Forum != b.Forum:
		return ChannelForum
	case a.AutoTranslation != b.AutoTranslation:
		return ChannelTranslation
	case a.Signatures != b.Signatures || a.SignatureProfiles != b.SignatureProfiles:
		return ChannelSignatures
	case a.Group() && a.Restrictions.Flags.Expanded() != b.Restrictions.Flags.Expanded():
		return ChannelPermissions
	case a.Group() && a.SlowMode != b.SlowMode:
		return ChannelSlowMode
	case a.Group() && a.BoostsToLift != b.BoostsToLift:
		return ChannelBoosts
	case a.Kind == Supergroup && a.StarsPerMessage != b.StarsPerMessage:
		return ChannelGroupPrice
	case a.NoForwards != b.NoForwards:
		return ChannelProtect
	case a.Kind == Supergroup && b.Linked && a.JoinToSend != b.JoinToSend:
		return ChannelJoinToSend
	case a.JoinRequest != b.JoinRequest:
		return ChannelJoin
	}
	return ChannelClean
}

func (a *ChannelManage) Accept(k ChannelEdit, b ChannelManage) {
	switch k {
	case ChannelDeactivate, ChannelOrder:
		a.Names = slices.Clone(b.Names)
	case ChannelToggleName:
		toggle := a.NameToggle(b)
		a.Names = slices.Clone(a.Names)
		for i, n := range a.Names {
			if n.Name == toggle.Name {
				a.Names[i] = toggle
			}
		}
	case ChannelUsername:
		a.Username = b.Username
	case ChannelJoin:
		a.JoinRequest = b.JoinRequest
	case ChannelJoinToSend:
		a.JoinToSend = b.JoinToSend
	case ChannelHistory:
		a.HiddenHistory = b.HideHistory()
	case ChannelForum:
		a.Forum = b.Forum
		if a.Forum {
			a.HiddenHistory = false
		}
	case ChannelPermissions:
		a.Restrictions = b.Restrictions
	case ChannelSlowMode:
		a.SlowMode = b.SlowMode
	case ChannelBoosts:
		a.BoostsToLift = b.BoostsToLift
	case ChannelGroupPrice:
		a.StarsPerMessage = b.StarsPerMessage
	case ChannelProtect:
		a.NoForwards = b.NoForwards
	case ChannelLink:
		a.Discussion = b.Discussion
		if a.Group() {
			a.Linked = b.Discussion.Chat.ID != 0
		}
	case ChannelDirect:
		a.Direct = b.Direct
	case ChannelTitle:
		a.Title = b.Title
	case ChannelAbout:
		a.About = b.About
	case ChannelTranslation:
		a.AutoTranslation = b.AutoTranslation
	case ChannelSignatures:
		a.Signatures, a.SignatureProfiles = b.Signatures, b.SignatureProfiles
	}
}

type ChannelLevelRequired int

func (ChannelLevelRequired) Error() string { return "channel level too low" }

func (c ChannelManage) ActiveNames() []string {
	var names []string
	for _, n := range c.Names {
		if n.Active {
			names = append(names, n.Name)
		}
	}
	return names
}

func (c ChannelManage) PublicName() string {
	for _, n := range c.Names {
		if n.Active {
			if n.Collectible {
				return n.Name
			}
			if c.Username != "" {
				return c.Username
			}
		}
	}
	return c.Username
}

func (a ChannelManage) NameToggle(b ChannelManage) Username {
	for _, n := range b.Names {
		if n.Collectible {
			for _, old := range a.Names {
				if old.Name == n.Name && old.Active != n.Active {
					return n
				}
			}
		}
	}
	return Username{}
}

type PublicChannel struct {
	Chat     Chat
	Username string
}

type ChannelNames interface {
	CheckChannelName(context.Context, int64, string) error
	PublicChannels(context.Context, int64) ([]PublicChannel, error)
	HasChannelInvites(context.Context, int64) (bool, error)
}

var (
	ErrNameForSale    = errors.New("username for sale")
	ErrPublicLimit    = errors.New("too many public channels")
	ErrPublicDisabled = errors.New("public channels unavailable")
)

type ChannelMessages struct {
	Enabled bool
	Price   int
}

type DiscussionGroup struct {
	Chat                 Chat
	Username             string
	Basic, Forum, Hidden bool
}

type ChannelDiscussions interface {
	DiscussionGroups(context.Context, int64) ([]DiscussionGroup, error)
	DiscussionDetails(context.Context, int64, DiscussionGroup) (DiscussionGroup, error)
	PrepareDiscussion(context.Context, int64, DiscussionGroup) (DiscussionGroup, error)
}

type AllowedReactions struct {
	Enabled, All, Paid bool
	Limit              int
	Selected, Standard []Reaction
}

func (a AllowedReactions) CustomCount() int {
	n := 0
	for _, r := range a.Selected {
		if r.DocumentID != 0 {
			n++
		}
	}
	return n
}

// OnlyStandard tells whether the reactions are all of Telegram's own, and no
// others: what Telegram has a setting of its own for.
func (a AllowedReactions) OnlyStandard() bool {
	return len(a.Standard) == 0 && a.All || a.EveryStandard() && len(a.Selected) == len(a.Standard)
}

// EveryStandard tells whether all of Telegram's own reactions are selected,
// whatever else is.
func (a AllowedReactions) EveryStandard() bool {
	for _, r := range a.Standard {
		if !a.Has(r) {
			return false
		}
	}
	return len(a.Standard) > 0
}

// sameChoice tells whether a and b are one reaction to choose: the same emoji
// may come with the selector of its colored form and without it.
func sameChoice(a, b Reaction) bool {
	return a.DocumentID == b.DocumentID && strings.TrimSuffix(a.Emoji, "\ufe0f") == strings.TrimSuffix(b.Emoji, "\ufe0f")
}

// Has tells whether r is selected.
func (a AllowedReactions) Has(r Reaction) bool {
	return slices.ContainsFunc(a.Selected, func(x Reaction) bool { return sameChoice(x, r) })
}

// Toggle selects r, after the others, or takes it off.
func (a *AllowedReactions) Toggle(r Reaction) {
	r.Chosen = false
	was := len(a.Selected)
	a.Selected = slices.DeleteFunc(slices.Clone(a.Selected), func(x Reaction) bool { return sameChoice(x, r) })
	if len(a.Selected) == was {
		a.Selected = append(a.Selected, r)
	}
}

// AddStandard selects all of Telegram's own reactions, ClearStandard none.
func (a *AllowedReactions) AddStandard() {
	for _, r := range a.Standard {
		if !a.Has(r) {
			a.Toggle(r)
		}
	}
}

func (a *AllowedReactions) ClearStandard() {
	a.Selected = slices.DeleteFunc(slices.Clone(a.Selected), func(x Reaction) bool { return x.DocumentID == 0 })
}

// Choices are the reactions to choose from: Telegram's own, those selected
// marked, and the custom ones selected.
func (a AllowedReactions) Choices() (standard, custom []Reaction) {
	for _, r := range a.Standard {
		r.Chosen = a.Has(r)
		standard = append(standard, r)
	}
	for _, r := range a.Selected {
		if r.DocumentID != 0 {
			custom = append(custom, r)
		} else if !slices.ContainsFunc(a.Standard, func(x Reaction) bool { return sameChoice(x, r) }) {
			// One Telegram no longer offers is there to be taken off.
			r.Chosen = true
			standard = append(standard, r)
		}
	}
	return standard, custom
}

var ErrReactionInvalid = errors.New("reactions changed")

type ChannelReactions interface {
	AllowedReactions(context.Context, int64) (AllowedReactions, error)
	SetAllowedReactions(context.Context, int64, AllowedReactions) error
}
