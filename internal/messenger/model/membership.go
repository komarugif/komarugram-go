// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
)

// ChatMembership is separate from posting rights: an administrator is also a member.
//
// Channel: a channel or a supergroup, which can be joined from here. Request:
// joining sends a request to the admins instead (a supergroup with join
// requests turned on, which its creator is exempt from).
type ChatMembership struct{ Known, Left, Creator, Broadcast, Channel, Request, InNews bool }

// LeavePlan describes the consequence that must be confirmed before leaving.
// A zero SuccessorID means Telegram did not nominate a successor.
type LeavePlan struct {
	ChatID              int64
	Creator, BasicGroup bool
	SuccessorID         int64
	SuccessorName       string
}

var (
	ErrJoinVerification = errors.New("joining requires bot verification in Telegram Desktop")
	ErrJoinRequested    = errors.New("join request sent")
	ErrJoinFull         = errors.New("the group is full")
	ErrLeavePlanChanged = errors.New("ownership changed; reopen the leave confirmation")
	ErrOwnerCannotLeave = errors.New("Telegram requires transferring ownership before leaving")
)

type NewsMembershipStore interface {
	NewsAvailable() bool
	SetNewsMembership(context.Context, int64, bool) error
	// MoveChatToNews moves a joined broadcast channel's subscription out
	// of the chat list into News (channels.editChannelNews): the dialog
	// leaves Chats, and the channel's posts stay in the Added feed.
	MoveChatToNews(context.Context, int64) error
}

type MembershipStore interface {
	Membership(int64) ChatMembership
	JoinChat(context.Context, int64) error
	PrepareLeave(context.Context, int64) (LeavePlan, error)
	LeaveChat(context.Context, int64, LeavePlan) error
}
