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
)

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

func (c ChannelManage) AdminGrantFor(p ChannelPerson, selected AdminRights) AdminRights {
	mask := c.AdminMask()
	if !c.Creator && c.Group() {
		// A disabled switch is not an edit either.
		mask &= c.Rights
	}
	rights := selected&mask | p.Rights&^mask
	if !c.Creator && !c.Group() {
		rights &= c.Rights
	}
	return rights | AdminOther
}

func (c ChannelManage) Allows(p ChannelPerson, a PersonAction) bool {
	if !c.Editable(p) {
		return false
	}
	switch a {
	case GrantAdmin:
		return c.Can(AdminGrant) && !p.Banned && p.Chat.Kind == KindUser
	case RemoveAdmin:
		return c.Can(AdminGrant) && p.Admin
	case BanSubscriber:
		return c.Can(AdminBlock) && !p.Admin
	case UnbanSubscriber:
		return c.Can(AdminBlock) && p.Banned
	case InviteSubscriber:
		return c.Can(AdminAdd) && !p.Banned && !p.Member && p.Chat.Kind == KindUser
	}
	return false
}

var ErrInviteMissing = errors.New("could not invite user")

type ChannelPeople interface {
	People(context.Context, int64, PeopleKind, string, int) (PeoplePage, error)
	ChannelPerson(context.Context, int64, Chat) (ChannelPerson, error)
	ChangePerson(context.Context, int64, ChannelPerson, PersonAction, AdminRights) error
}
