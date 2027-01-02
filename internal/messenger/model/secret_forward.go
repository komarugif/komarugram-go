// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
	"time"
)

// SecretForwarder is a store that sends messages of Telegram's chats to the
// secret ones, as Telegram for Android does: each goes as a new message of the
// account's, with nothing of who wrote it or where, and its file is encrypted
// anew.
type SecretForwarder interface {
	// SecretRecipients are the secret chats that take messages now, the pinned
	// ones first, then the latest. It reads a database.
	SecretRecipients(ctx context.Context) []Chat
	// ForwardToSecret sends msgs to the secret chat to, in their order. What
	// is wrong with them or the chat is told at once; files, which may take a
	// while to come, are waited for in the background, and one that failed is
	// told by SendFailureSource.
	ForwardToSecret(ctx context.Context, msgs []Message, to int64, options ForwardOptions) error
}

// ErrSecretForward is a message no secret chat takes.
var ErrSecretForward = errors.New("this message cannot be sent to a secret chat")

// SecretForwardable tells whether a secret chat takes a copy of m. Its protocol
// has no polls, checklists, articles or stories.
func SecretForwardable(m Message) bool {
	switch {
	case m.Kind == MessageService, m.Kind == MessagePoll, m.Poll != nil, m.Todo != nil, m.Rich != nil, m.StoryOf != nil, m.Story != nil:
		return false
	case m.NoForwards, m.MediaTTL != 0, m.Local() && !m.Playlist, IsSecretDialog(m.Key.ChatID):
		return false
	}
	return m.Text != "" || SecretFile(m) || m.Contact != nil || m.Place != nil || m.Kind == MessageSticker && m.Media != nil
}

// SecretFile tells whether m has a file to encrypt for a secret chat; a sticker
// goes by a reference to Telegram's.
func SecretFile(m Message) bool {
	return m.Media != nil && m.Kind != MessageText && m.Kind != MessageSticker
}

// ByLastTime puts private, chats in order, in their places among chats: before
// the first that is not pinned and whose last message is older.
func ByLastTime(chats, private []Chat) []Chat {
	out := make([]Chat, 0, len(chats)+len(private))
	older := func(c Chat, than time.Time) bool { return c.SortTime().Before(than) }
	for _, c := range chats {
		for len(private) > 0 && !c.Pinned && (private[0].Pinned || older(c, private[0].SortTime())) {
			out, private = append(out, private[0]), private[1:]
		}
		out = append(out, c)
	}
	return append(out, private...)
}
