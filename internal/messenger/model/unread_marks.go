// SPDX-License-Identifier: Unlicense OR MIT

package model

import "context"

// UnreadMark is a kind of what a chat marks apart from its unread messages.
type UnreadMark uint8

const (
	// UnreadMentions are messages that name the account, or answer it.
	UnreadMentions UnreadMark = iota
	// UnreadReactions are the account's messages someone reacted to.
	UnreadReactions
	// UnreadMarks is how many kinds there are.
	UnreadMarks
)

// UnreadMarker is a Store that knows the messages of a chat with unread
// mentions and reactions.
type UnreadMarker interface {
	// Marked returns how many messages of chat, or of a forum's topic, have
	// kind unread, and the ids of the oldest of them, in their order; the
	// ask starts loading those. The slice is not to be changed.
	Marked(chat int64, kind UnreadMark) (count int, ids []MessageID)
	// SeeMarked tells that the messages ids of chat, among those Marked
	// gave, were on screen: they are read, when Ghost.SendRead allows it.
	SeeMarked(chat int64, kind UnreadMark, ids []MessageID)
	// ReadMarked marks every one of kind in chat read, whatever Ghost says.
	ReadMarked(ctx context.Context, chat int64, kind UnreadMark) error
}

// Connected is a Store that tells whether it can ask Telegram for something
// now; one that does not tell always can.
type Connected interface{ Connected() bool }

// Marks is how many of kind the chat has.
func (c Chat) Marks(kind UnreadMark) int {
	if kind == UnreadReactions {
		return c.UnreadReactions
	}
	return c.UnreadMentions
}

// SetMarks makes n the count of kind.
func (c *Chat) SetMarks(kind UnreadMark, n int) {
	if kind == UnreadReactions {
		c.UnreadReactions = max(n, 0)
	} else {
		c.UnreadMentions = max(n, 0)
	}
}

// Marks is how many of kind the topic has.
func (t Topic) Marks(kind UnreadMark) int {
	if kind == UnreadReactions {
		return t.Reactions
	}
	return t.Mentions
}

// SetMarks makes n the count of kind.
func (t *Topic) SetMarks(kind UnreadMark, n int) {
	if kind == UnreadReactions {
		t.Reactions = max(n, 0)
	} else {
		t.Mentions = max(n, 0)
	}
}
