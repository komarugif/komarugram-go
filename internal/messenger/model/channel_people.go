// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
)

type PeopleKind int

const (
	Subscribers PeopleKind = iota
	Administrators
	Blacklist
	Promote
	Invite
	Exceptions
	RestrictionPicker
)

type ChannelPerson struct {
	Rank                                        string
	Restrictions                                GroupRestrictions
	Restricted                                  bool
	Chat                                        Chat
	By                                          string
	Rights                                      AdminRights
	Owner, Self, Admin, CanEdit, Member, Banned bool
	Date                                        int
}

// GroupRoster describes the member view of a group. The account's own
// participant is independent of the first page and of list visibility.
type GroupRoster struct {
	Group ChannelManage
	Self  ChannelPerson
}

type GroupDirectory interface {
	ChannelPeople
	HasGroupRoster(int64) bool
	ManageRevision(int64) uint64
	GroupRoster(context.Context, int64) (GroupRoster, error)
}

type PeoplePage struct {
	People      []ChannelPerson
	Offset, Max int
	More        bool
}

type PersonAction int

const (
	GrantAdmin PersonAction = iota
	RemoveAdmin
	BanSubscriber
	UnbanSubscriber
	InviteSubscriber
	ClearException
)

// GroupOption is changed immediately above a list, independently of the
// draft of the group's name, description and type.
type GroupOption int

const (
	HideMembers GroupOption = iota
	AggressiveAntiSpam
)

func (c ChannelManage) ShowsGroupOption(k GroupOption) bool {
	if c.Kind != Supergroup || !(c.Creator || c.Admin) {
		return false
	}
	switch k {
	case HideMembers:
		return c.Can(AdminBlock) && c.CanList(Subscribers) && c.Members >= c.Limits.HideMembersMin
	case AggressiveAntiSpam:
		return true
	}
	return false
}

func (c ChannelManage) CanSetGroupOption(k GroupOption, on bool) bool {
	return c.ShowsGroupOption(k) && (k == HideMembers ||
		c.Can(AdminDeletePosts) && (c.Members >= c.Limits.AntiSpamMin || c.AntiSpam && !on))
}

func (c *ChannelManage) SetGroupOption(k GroupOption, on bool) {
	switch k {
	case HideMembers:
		c.MembersHidden = on
	case AggressiveAntiSpam:
		c.AntiSpam = on
	}
}

// CanAddMembers includes direct invitations allowed to ordinary members.
// Managing invite links still requires the separate administrator right.
func (c ChannelManage) CanAddMembers() bool {
	if c.Gigagroup {
		return false
	}
	return c.Can(AdminAdd) || c.Group() && !c.InviteBlocked &&
		(c.Unrestricted || c.Restrictions.Flags&RestrictInvite == 0)
}

func (c ChannelManage) CanList(k PeopleKind) bool {
	if c.Kind == BasicGroup {
		switch k {
		case Administrators, Subscribers:
			return c.CanViewMembers
		case Promote:
			return c.Creator && c.CanViewMembers
		case Invite:
			return c.CanViewMembers && c.CanAddMembers()
		default:
			return false
		}
	}
	switch k {
	case Administrators:
		return true
	case Subscribers:
		if c.Group() {
			return c.CanViewMembers && (!c.MembersHidden || c.Admin || c.Creator)
		}
		return c.Creator || c.CanViewMembers
	case Exceptions:
		return c.CanEditPermissions()
	case RestrictionPicker:
		return c.CanEditPermissions() && c.CanList(Subscribers)
	case Blacklist:
		return !c.Group() || c.Can(AdminBlock)
	case Promote:
		return c.Can(AdminGrant)
	case Invite:
		return c.CanAddMembers()
	}
	return false
}

func (c ChannelManage) CanRestrict(p ChannelPerson) bool {
	return (c.Kind != BasicGroup || c.Creator) && c.CanEditPermissions() && c.Editable(p) && !p.Banned && (p.Member || p.Restricted) &&
		(!p.Admin || c.Can(AdminGrant))
}

func (c ChannelManage) Editable(p ChannelPerson) bool {
	return !p.Owner && !p.Self && (c.Creator || !p.Admin || p.CanEdit)
}

// AdminSections orders the editor's cards. Rights absent here are preserved.
func (c ChannelManage) AdminSections() [][]AdminRights {
	if !c.Group() {
		return [][]AdminRights{
			{AdminInfo, AdminWelcome},
			{AdminPost, AdminEditPosts, AdminDeletePosts},
			{AdminPostStories, AdminEditStories, AdminDeleteStories},
			{AdminAdd, AdminCalls, AdminDirect, AdminGrant, AdminBlock},
		}
	}
	members := []AdminRights{AdminDeletePosts, AdminBlock, AdminAdd}
	if c.Forum {
		members = append(members, AdminTopics)
	}
	return [][]AdminRights{
		{AdminInfo, AdminWelcome},
		append(members, AdminPinPosts),
		{AdminPostStories, AdminEditStories, AdminDeleteStories},
		{AdminCalls, AdminRanks, AdminAnonymous, AdminGrant},
	}
}

func (c ChannelManage) AdminMask() AdminRights {
	var mask AdminRights
	for _, section := range c.AdminSections() {
		for _, right := range section {
			mask |= right
		}
	}
	return mask
}

// SharedAdminRights are already granted to all members. Inviting by link
// stays editable even when everyone can add people directly.
func (c ChannelManage) SharedAdminRights() AdminRights {
	if !c.Group() || c.PublicName() != "" {
		return 0
	}
	var shared AdminRights
	if c.Restrictions.Flags&RestrictInfo == 0 {
		shared |= AdminInfo
	}
	if c.Restrictions.Flags&RestrictPin == 0 {
		shared |= AdminPinPosts
	}
	return shared
}

// BasicAdminRights is the indivisible grant of messages.editChatAdmin.
// The creator additionally has the right to appoint admins.
const BasicAdminRights = AdminOther | AdminInfo | AdminDeletePosts | AdminBlock | AdminAdd | AdminPinPosts | AdminCalls | AdminWelcome

func (c ChannelManage) InitialAdminRights(p ChannelPerson) AdminRights {
	if c.Kind == BasicGroup && !p.Admin {
		return BasicAdminRights
	}
	r := p.Rights
	if !p.Admin {
		r = c.AdminMask() &^ (AdminGrant | AdminAnonymous)
		if !c.Creator {
			r &= c.Rights
		}
	}
	return r | c.SharedAdminRights()
}

func (c ChannelManage) AdminGrantFor(p ChannelPerson, selected AdminRights) AdminRights {
	mask := c.AdminMask()
	if !c.Creator && c.Group() {
		// A disabled switch is not an edit either.
		mask &= c.Rights
	}
	rights := (selected|c.SharedAdminRights())&mask | p.Rights&^mask
	if !c.Creator && !c.Group() {
		rights &= c.Rights
	}
	return rights | AdminOther
}

func (c ChannelManage) Allows(p ChannelPerson, a PersonAction) bool {
	if c.Kind == BasicGroup {
		switch a {
		case GrantAdmin, RemoveAdmin:
			if !c.Creator {
				return false
			}
		case BanSubscriber, InviteSubscriber:
		default:
			return false
		}
	}
	if !c.Editable(p) {
		return false
	}
	switch a {
	case GrantAdmin:
		return c.Can(AdminGrant) && !p.Banned && p.Chat.Kind == KindUser && (!c.Group() || p.Member || c.CanAddMembers())
	case RemoveAdmin:
		return c.Can(AdminGrant) && p.Admin
	case BanSubscriber:
		return c.Can(AdminBlock) && !p.Admin && (!c.Group() || !p.Banned && p.Member)
	case ClearException:
		return c.CanRestrict(p) && p.Restricted && !p.Admin
	case UnbanSubscriber:
		return c.Can(AdminBlock) && p.Banned
	case InviteSubscriber:
		return c.CanAddMembers() && !p.Banned && !p.Member && p.Chat.Kind == KindUser
	}
	return false
}

var ErrInviteMissing = errors.New("could not invite user")

type ChannelPeople interface {
	SetMemberTag(context.Context, int64, ChannelPerson, string) error
	SetGroupOption(context.Context, int64, GroupOption, bool) error
	SetMemberRestrictions(context.Context, int64, ChannelPerson, GroupRestrictions) error
	People(context.Context, int64, PeopleKind, string, int) (PeoplePage, error)
	ChannelPerson(context.Context, int64, Chat) (ChannelPerson, error)
	ChangePerson(context.Context, int64, ChannelPerson, PersonAction, AdminRights) error
}
