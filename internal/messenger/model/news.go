// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
)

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

// NewsAccess tells of the channels the account lost: Telegram gives their
// posts no more, and the feed drops those it has, as Telegram Desktop does.
type NewsAccess interface {
	// NewsAccessRevision goes up with every channel lost.
	NewsAccessRevision() uint64
	NewsForbidden(chat int64) bool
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
// NewsTranslator translates posts of the feed (feed.translatePosts),
// those of channels the user is not in too. Texts answers one text for
// each post asked, in their order: an empty one is a post Telegram did
// not translate.
type NewsTranslator interface {
	TranslateNewsPosts(ctx context.Context, posts []Message, to string) ([]TranslatedText, error)
	// NewsTranslationAccess tells whether the account may have For You's
	// posts translated, and whether a channel opened from there goes on
	// translated: Telegram Premium has both, and the server may give
	// either without it.
	NewsTranslationAccess() (posts, channels bool)
}

// Translated is how much of a message's text is a translation.
type Translated uint8

const (
	// TranslationComing is a translation on its way: what there is of it, then
	// the rest of the message's own text under an EntityUntranslated.
	TranslationComing Translated = 1 + iota
	TranslationShown
)

// EntityUntranslated is over what is not translated yet of a text that is being
// translated: it is drawn fainter. Telegram has no such entity.
const EntityUntranslated = "untranslated"

// TranslatedText is a post's text in another language, with its
// formatting.
type TranslatedText struct {
	Text     string
	Entities []Entity
}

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

// NewsSettings are the feed's settings Telegram keeps for the account
// (FeedSettings, layer 237): the tab News opens on, the sources of the
// Added feed and For You's translation. The client keeps the last answer
// and shows it until the next one.
type NewsSettings struct {
	// OpenAdded opens News on the Added tab rather than For You.
	OpenAdded bool
	// ExcludeArchive leaves the archived channels out of Added.
	ExcludeArchive bool
	// Folders are the chat folders Added reads its channels from; none:
	// every channel. A channel added to News alone always stays.
	Folders []int64
	// ExpandedView is the other clients' choice of expanded posts;
	// KomaruGram's are always expanded, and it only keeps the value.
	ExpandedView bool
	// TranslateTo is For You's target language, empty while it is off;
	// DoNotTranslate the languages it never translates.
	TranslateTo    string
	DoNotTranslate []string
}

// NewsHiddenChannels is a page of the channels Not interested hid from
// For You, the newest first. Count is all of them, not the page's or the
// search's; Next is the offset of the page after it, empty at the end.
type NewsHiddenChannels struct {
	Count    int
	Channels []Chat
	Next     string
}

// ErrHiddenChannelsLimit is Telegram's refusal to hide one more channel
// from For You: the hidden list is full.
var ErrHiddenChannelsLimit = errors.New("hidden channels limit reached")

// NewsSettingsSource keeps the feed's settings on Telegram. NewsSettings
// is the kept copy, ok once Telegram has told it; LoadNewsSettings asks
// again. The setters answer the settings Telegram keeps after them.
type NewsSettingsSource interface {
	NewsSettings() (settings NewsSettings, ok bool)
	LoadNewsSettings(context.Context) (NewsSettings, error)
	// SetNewsTab keeps the tab the user picked, off the frame: the copy
	// at once, Telegram after it.
	SetNewsTab(NewsTab)
	SetNewsSources(ctx context.Context, excludeArchive bool, folders []int64) (NewsSettings, error)
	// HiddenNewsChannels pages the hidden channels from offset ("" for
	// the first page), those whose title or username match query when
	// it is not empty.
	HiddenNewsChannels(ctx context.Context, query, offset string, limit int) (NewsHiddenChannels, error)
	// SetNewsChannelHidden hides a channel from For You or brings it back.
	SetNewsChannelHidden(ctx context.Context, channel int64, hidden bool) error
	// SetNewsTranslation saves For You's translation: the target
	// language, empty to turn it off, and the languages it never
	// translates.
	SetNewsTranslation(ctx context.Context, to string, skip []string) (NewsSettings, error)
}
