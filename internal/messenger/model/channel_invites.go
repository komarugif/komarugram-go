// SPDX-License-Identifier: Unlicense OR MIT

package model

import "context"

// ChannelInvite only lives in memory. Its URL grants access to the channel.
type ChannelInvite struct {
	URL, Title, By                               string
	Admin                                        int64
	Date, Expires, Limit, Used, Requested, Price int
	Approval, Permanent, Revoked                 bool
}

type InviteOwner struct {
	Chat  Chat
	Count int
}

type InviteList struct {
	Links []ChannelInvite
	More  bool
}

type InviteEdit int

const (
	CreateInvite InviteEdit = iota
	UpdateInvite
	RevokeInvite
	DeleteInvite
	ClearInvites
)

type ChannelInvites interface {
	Invites(context.Context, int64, int64, bool, ChannelInvite) (InviteList, error)
	EditInvite(context.Context, int64, InviteEdit, ChannelInvite) (ChannelInvite, error)
	Importers(context.Context, int64, string, bool, string, ChannelPerson) (PeoplePage, error)
	JoinRequest(context.Context, int64, int64, bool) error
}
