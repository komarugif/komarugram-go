// SPDX-License-Identifier: Unlicense OR MIT

package model

import "context"

// WelcomeMessagesStore manages a peer's private list of templates. Its
// operations never post to the peer or go through the ordinary outbox.
type WelcomeMessagesStore interface {
	WelcomeRevision(int64) uint64
	WelcomeMessages(context.Context, int64) (WelcomeList, error)
	SendWelcome(context.Context, int64, OutgoingMessage) error
	EditWelcome(ctx context.Context, chat int64, id int, text string, entities []Entity) error
	DeleteWelcome(ctx context.Context, chat int64, ids []int, all bool) error
}

type WelcomeList struct {
	Messages []Message
	Limit    int
}
