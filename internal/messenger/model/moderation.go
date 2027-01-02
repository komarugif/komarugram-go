// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
)

// Moderation is what an admin of a supergroup may do about the senders of
// the messages being deleted, beside deleting them.
type Moderation struct {
	// Senders are those who sent the messages, in the messages' order.
	Senders []Chat
	// DeleteAll: all of a sender's messages and reactions can be deleted.
	// Restrict: a sender can be banned or restricted. Either lets the
	// messages be reported as spam.
	DeleteAll, Restrict bool
	// Group has the group's own permissions, which a sender's add to.
	Group ChannelManage
}

// Offered tells whether there is anything to offer.
func (m Moderation) Offered() bool {
	return len(m.Senders) > 0 && (m.DeleteAll || m.Restrict)
}

// CanRestrictSender tells whether the account may ban or restrict a, who
// need not be in the group any more. An admin is dismissed first.
func (c ChannelManage) CanRestrictSender(a ChannelPerson) bool {
	return c.Kind == Supergroup && c.Can(AdminBlock) && c.Editable(a) && (!a.Admin || c.Can(AdminGrant))
}

// MessageModerator acts on those who sent messages to a supergroup. A chat
// may be one of its topics.
type MessageModerator interface {
	// Moderation is nothing when a message is the account's own, was sent
	// by the group or its channel, or is not of a supergroup it manages.
	Moderation(chat int64, msgs []Message) Moderation
	// ModeratedSender is who sent m, with the rights and restrictions they
	// have now. The other methods take the senders it returned.
	ModeratedSender(ctx context.Context, m Message) (ChannelPerson, error)
	// MessagesFrom counts the messages of sender.
	MessagesFrom(ctx context.Context, chat, sender int64) (int, error)
	ReportSender(ctx context.Context, chat, sender int64, ids []MessageID) error
	DeleteMessagesFrom(ctx context.Context, chat, sender int64) error
	DeleteReactionsFrom(ctx context.Context, chat, sender int64) error
	// RestrictSender bans a for good with RestrictView, and otherwise
	// gives a the restrictions r. One banned already stays so.
	RestrictSender(ctx context.Context, chat int64, a ChannelPerson, r GroupRestrictions) error
}

// ErrRestrictionsChanged is what taking a restriction back comes to when it
// is no longer the one given: another admin changed it, or it ran out.
var ErrRestrictionsChanged = errors.New("people: the restrictions changed")

// RestrictionRestorer is a Store that takes back a ban or a restriction the
// account gave.
type RestrictionRestorer interface {
	// RestoreRestrictions gives before, a person of chat as they were, the
	// restrictions they had in place of applied: a banned one may join
	// again, and is not brought back. It fails with ErrRestrictionsChanged
	// when the person has other restrictions than the account gave.
	RestoreRestrictions(ctx context.Context, chat int64, before ChannelPerson, applied GroupRestrictions) error
}

// Restorable tells whether applied, given to a, can be taken back whole: an
// admin dismissed for it, or one banned already, does not become again what
// they were.
func (a ChannelPerson) Restorable(applied GroupRestrictions) bool {
	return !a.Owner && !a.Admin && a.Rights == 0 && !a.Banned && applied.Flags != 0 && !a.Restrictions.Same(applied)
}

// Same tells whether r and other forbid the same for the same time.
func (r GroupRestrictions) Same(other GroupRestrictions) bool {
	if r.Flags.Expanded() != other.Flags.Expanded() {
		return false
	}
	return r.Flags == 0 || r.until() == other.until()
}

// until is when r runs out, 0 for never, which Telegram tells in two ways.
func (r GroupRestrictions) until() int {
	if r.Until == 1<<31-1 {
		return 0
	}
	return r.Until
}
