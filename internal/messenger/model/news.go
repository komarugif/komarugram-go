// SPDX-License-Identifier: Unlicense OR MIT

package model

import "context"

type NewsTab int

const (
	NewsForYou NewsTab = iota
	NewsAdded
)

// NewsPosition is the server cursor for the chronological Added feed.
type NewsPosition struct {
	Date   int
	ChatID int64
	ID     MessageID
}

type NewsBatch struct {
	Messages []Message
	Channels map[int64]Chat
	Next     NewsPosition
	More     bool
}

type NewsInterest struct {
	ID              int
	Title           string
	Emoji           string
	EmojiDocumentID int64
}

type NewsInterests struct {
	Categories []NewsInterest
	Selected   []int
}

type NewsSource interface {
	SearchNews(context.Context, string) (NewsBatch, error)
	NewsInterests(context.Context) (NewsInterests, error)
	SetNewsInterests(context.Context, []int) error
	NewsAvailable() bool
	News(context.Context, NewsTab, NewsPosition) (NewsBatch, error)
}

// NewsReactor can react to posts even when their channel history was never opened.
type NewsReactor interface {
	ChatReactions(chat int64) ([]Reaction, int, bool)
	ToggleNewsReaction(context.Context, Message, Reaction) ([]Reaction, error)
}
