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

// Older reports whether p is an older feed position than q. Telegram orders
// channel posts by date, then bare channel ID (the smaller one first in
// newest order), then message ID.
func (p NewsPosition) Older(q NewsPosition) bool {
	if p.ID <= 0 || p.Date <= 0 || p.ChatID == 0 {
		return false
	}
	if q.ID == 0 || p.Date != q.Date {
		return q.ID == 0 || p.Date < q.Date
	}
	if p.ChatID != q.ChatID {
		return p.ChatID > q.ChatID
	}
	return p.ID < q.ID
}

// Newer reports whether p names a post and lies past q on the feed: the read
// position only moves that way. A zero q is nothing read.
func (p NewsPosition) Newer(q NewsPosition) bool {
	return p.ID > 0 && p.Date > 0 && p.ChatID != 0 && (q.ID == 0 || q.Older(p))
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
	// ReadNewsFeed marks the Added feed read up to pos, which the user has
	// just seen. Telling Telegram is debounced, and the position never
	// moves back, so every call with the same or an older post is free.
	ReadNewsFeed(NewsPosition)
	// NewsUnread is how many posts the Added feed holds unread, its muted
	// ones apart. Zero until Telegram tells a count.
	NewsUnread() int
}

// NewsReactor can react to posts even when their channel history was never opened.
type NewsReactor interface {
	ChatReactions(chat int64) ([]Reaction, int, bool)
	ToggleNewsReaction(context.Context, Message, Reaction) ([]Reaction, error)
}

// NewsRater rates a recommended post for Telegram's tuning of the feed:
// the Interesting / Not interested actions, no counter on the post. The
// like is told at once; the dislike is held in a queue until the post's
// collapsed card releases it or undoes it, as Telegram Desktop holds it
// in its events outbox. An album is rated under its lowest message id,
// the stable id of the post.
type NewsRater interface {
	RateNewsPost(context.Context, Message, bool) error
	// HoldNewsDislike queues a Not interested and answers the id the
	// card owns. ReleaseNewsDislike tells the held answer and hides the
	// post's channel from For You; DropNewsDislike cancels it, no request
	// made.
	HoldNewsDislike(Message) uint64
	ReleaseNewsDislike(uint64)
	DropNewsDislike(uint64)
}

// The surfaces a feed event names, as Telegram for Android reports them:
// the For You feed, the Added tab and a search over them.
const (
	NewsSurfaceFeed   = "feed"
	NewsSurfaceAdded  = "added"
	NewsSurfaceSearch = "search"
)

// NewsReporter batches the feed's interaction events for
// messages.reportFeedEvents, as both official clients' account-scoped
// outboxes do: what the user opened, forwarded and played of the feed,
// each with the recommendation that showed the post riding on the
// message. The client reports only what the user turned on in the News
// settings.
type NewsReporter interface {
	ReportNewsEvent(m Message, action, kind, surface string)
}

// NewsSnapshot is one tab's saved list, kept beside the account's history
// cache: the posts in their order, albums together, with the channels
// they name. Next is the Added tab's cursor past its oldest saved post,
// More whether a page waits behind it. ScrollFirst and ScrollOffset are
// where the list stood: the index of its first visible post and the
// pixels scrolled past its top, as the chats keep their place. It is
// what the feed opens with after a restart; the posts refresh only by
// the user's own action.
type NewsSnapshot struct {
	Messages     []Message
	Channels     map[int64]Chat
	Next         NewsPosition
	More         bool
	ScrollFirst  int
	ScrollOffset int
}

// NewsSnapshots keeps the feed's own index: the saved lists load with
// the page, an empty save leaves the kept one alone, and the Added feed's
// read frontier travels with its list.
type NewsSnapshots interface {
	NewsSnapshot(tab NewsTab) NewsSnapshot
	SaveNewsSnapshot(tab NewsTab, snapshot NewsSnapshot)
}
