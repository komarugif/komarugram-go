// SPDX-License-Identifier: Unlicense OR MIT

package model

import "context"

// ChatRemovals are the ways the account can take a chat, or what is in it,
// away: the items of its menu.
type ChatRemovals struct {
	// Clear: the history can be cleared, the chat staying in the list.
	Clear bool
	// Delete: the chat goes with its history: a private chat, or a basic
	// group, which the account leaves with it.
	Delete bool
	// Leave: a channel or a supergroup, which the account leaves.
	Leave bool
}

// RemovalPlan is what taking a chat away comes to, which its dialog asks
// about.
type RemovalPlan struct {
	ChatID int64
	Kind   ChatKind
	// Clear is set for clearing the history alone.
	Clear bool
	// ForAll: the account may choose to do it for the others too: clear a
	// private chat on both sides, or delete the group or the channel it
	// created. OnlyForAll: a channel's posts go for everyone, unasked.
	ForAll, OnlyForAll bool
	// Bot: a bot, which can be blocked with its chat.
	Bot bool
	// Leave tells who the chat is left to: see MembershipStore.
	Leave LeavePlan
	// UpTo is the last message a clearing takes, 0 for all there are: see
	// Withholder.
	UpTo MessageID
}

// RemovalChoice is what was chosen in the dialog.
type RemovalChoice struct {
	// ForAll does it for the others too, where the plan has it.
	ForAll bool
	// Block blocks the bot whose chat is deleted.
	Block bool
}

// ChatRemover is a Store that clears and deletes chats.
type ChatRemover interface {
	// Removals are the ways to take chat away, all false for a chat that is
	// not known.
	Removals(chat int64) ChatRemovals
	// PlanRemoval asks Telegram what clearing chat (clear), or deleting or
	// leaving it, comes to.
	PlanRemoval(ctx context.Context, chat int64, clear bool) (RemovalPlan, error)
	// RemoveChat does what plan says. A plan that is no longer true fails
	// with ErrLeavePlanChanged.
	RemoveChat(ctx context.Context, plan RemovalPlan, choice RemovalChoice) error
}
