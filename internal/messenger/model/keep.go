// SPDX-License-Identifier: Unlicense OR MIT

package model

import "context"

// Keep is what the cache keeps that Telegram takes back, as AyuGram's
// saved deleted messages and edits history.
type Keep struct {
	// Deleted keeps messages others deleted, marked Deleted, but in chats
	// with bots, and the media an edit replaced; Edits keeps what others'
	// messages were before an edit, whether their media are kept or not.
	Deleted, Edits bool
}

// KeepStore keeps what Keep asks for, and gives back the edits kept.
type KeepStore interface {
	SetKeep(Keep)
	// MessageEdits are the versions msg had before its edits, oldest
	// first; for an album, those of its parts, each under its own key, one
	// part after another. Versions makes a history of them.
	MessageEdits(ctx context.Context, msg Message) ([]Message, error)
}

// BlockedSource knows the peers the account blocked.
type BlockedSource interface {
	// Blocked reports whether the account blocked peer; the first ask
	// starts loading the list, and nothing is blocked until it is known.
	Blocked(peer int64) bool
}

// ChatTranslator translates a chat as a whole, as the official clients'
// translation bar does (docs/TRANSLATION.md).
type ChatTranslator interface {
	// TranslateMessages translates messages of chat by their ids, with
	// messages.translateText: a text for each id, in their order; an
	// empty one Telegram did not translate. fromNews: the channel was
	// opened from News and goes on translated, which Telegram is told.
	TranslateMessages(ctx context.Context, chat int64, ids []MessageID, to string, fromNews bool) ([]TranslatedText, error)
	// ChatAutoTranslated tells a channel whose owner turned
	// autotranslation on: translated without Premium, and at once.
	ChatAutoTranslated(chat int64) bool
	// ChatTranslationHidden tells whether the user hid the chat's
	// translation bar (translations_disabled), which Telegram keeps.
	ChatTranslationHidden(ctx context.Context, chat int64) (bool, error)
	// SetChatTranslationHidden hides the bar, or shows it again.
	SetChatTranslationHidden(ctx context.Context, chat int64, hidden bool) error
}

// Translator translates messages, as Telegram Desktop's translate box does.
type Translator interface {
	// Translate translates message id of chat, or text when id is 0, to
	// the language to, a two-letter code.
	Translate(ctx context.Context, chat int64, id MessageID, text string, to string) (string, error)
}

// UsernameSource knows the usernames of chats.
type UsernameSource interface {
	// Username is chat's public username, without "@", or "".
	Username(chat int64) string
}
