// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
	"time"
)

// Inline mode: a bot asked from any chat with `@bot query`, whose answers
// are sent as the user's own messages, signed "via @bot"
// (docs/INLINE_BOTS.md).

// ErrNotConnected means this account has no Telegram connection.
var ErrNotConnected = errors.New("not connected to Telegram")

// ErrNotInlineBot is a username that names no bot of inline mode: a user,
// a chat, or a bot without a placeholder, which every client takes for one
// that does not answer queries.
var ErrNotInlineBot = errors.New("not an inline bot")

// ErrInlineExpired is a result sent after its answer's life: Telegram
// keeps the results of a query for a while only, and a result chosen
// earlier must be chosen again from a new answer. It is not asked again.
var ErrInlineExpired = errors.New("inline result expired")

// InlineBot is a bot that answers queries.
type InlineBot struct {
	Name string
	// ID is its chat id.
	ID       int64
	Username string
	// Placeholder is what the field shows greyed after `@bot `.
	Placeholder string
}

// InlineQuery is what a bot is asked.
type InlineQuery struct {
	// Chat is where the query is typed (a topic's or thread's own id for
	// one), 0 for none.
	Chat  int64
	Bot   int64
	Query string
	// Offset is the Next of the page before, empty for the first page.
	Offset string
}

// InlineAnswer is a page of a bot's answer to a query.
type InlineAnswer struct {
	// QueryID names the answer when one of its results is sent.
	QueryID int64
	Bot     int64
	// Gallery: the bot asks for its results as a grid of media rather than
	// a list of rows.
	Gallery bool
	// Next asks for the next page; empty when this one is the last.
	Next string
	// Switch is the button the bot puts over its results, nil for none.
	Switch  *InlineSwitch
	Results []InlineResult
	// Until is when the answer stops being taken for the query as it is.
	Until time.Time
}

// InlineSwitch is the button over a bot's results: to its own chat with a
// start parameter, or to a Mini App.
type InlineSwitch struct {
	Text string
	// StartParam is for the bot's chat; URL for the Mini App, when set.
	StartParam, URL string
}

// InlineResultKind is how a result is drawn: the result's type of the
// protocol, as Telegram Desktop reads it.
type InlineResultKind uint8

const (
	InlineArticle InlineResultKind = iota
	InlinePhoto
	InlineGIF
	InlineSticker
	InlineVideo
	// InlineAudio is music and voice alike.
	InlineAudio
	InlineFile
	InlineContact
	InlineGeo
	InlineVenue
	InlineGame
	// InlineWidget is a result that sends an HTML widget, whatever its type.
	InlineWidget
)

// InlineResult is one of a bot's results.
type InlineResult struct {
	Invoice                 bool // Payment support is required regardless of the row kind.
	ID                      string
	Kind                    InlineResultKind
	Title, Description, URL string
	// Thumb is the picture of the result's row or tile, nil for none.
	Thumb *MessageMedia
	// Content is the result's media, nil for none: what a tile plays;
	// ContentKind what it is. DocumentID is Telegram's document it is, 0
	// for a photo or a file on the web.
	Content     *MessageMedia
	ContentKind MessageKind
	DocumentID  int64
	// Message is what sending the result sends, as it is shown until
	// Telegram has it.
	Message Message
}

// InlineChoice is a result chosen to be sent.
type InlineChoice struct {
	// Bot is the bot's chat id, BotName its username.
	Bot      int64
	BotName  string `json:",omitempty"`
	QueryID  int64
	ResultID string
	Prepared bool `json:",omitempty"` // The destination draft belongs to the user.
	// HideVia sends the result without "via @bot": Telegram takes it of
	// the bots of its configuration alone, the GIF search's.
	HideVia bool `json:",omitempty"`
	// Shown is the message shown until Telegram has the one sent; nil for
	// an item of the picker, whose media is shown.
	Shown *Message `json:",omitempty"`
}

// Choose is the result r of the answer a, to be sent.
func (a InlineAnswer) Choose(r InlineResult, botName string) *InlineChoice {
	shown := r.Message
	return &InlineChoice{Bot: a.Bot, BotName: botName, QueryID: a.QueryID, ResultID: r.ID, Shown: &shown}
}

// InlineSendKind is the right sending a result needs besides SendInline,
// as Telegram Desktop checks it (SendData::getErrorOnSend): a photo's, a
// document's of its kind, and SendInline alone for the rest. An item of
// the picker is the GIF search's.
func InlineSendKind(c InlineChoice) SendKind {
	if c.Shown == nil {
		return SendGIF
	}
	switch c.Shown.Kind {
	case MessagePhoto:
		return SendPhoto
	case MessageVideo:
		return SendVideo
	case MessageMusic:
		return SendMusic
	case MessageVoice:
		return SendVoice
	case MessageRound:
		return SendRoundVideo
	case MessageSticker:
		return SendSticker
	case MessageGIF:
		return SendGIF
	case MessageFile:
		return SendFile
	}
	return SendInline
}

// InlineBotSource asks bots of inline mode.
type InlineBotSource interface {
	// InlineBot is the bot of username, as found for chat: ErrNotInlineBot
	// when it is none.
	InlineBot(ctx context.Context, chat int64, username string) (InlineBot, error)
	// InlineResults is a page of the bot's answer to q: as kept while it
	// may be reused, from Telegram otherwise.
	InlineResults(ctx context.Context, q InlineQuery) (InlineAnswer, error)
}

// InlinePeers is the set of destinations accepted by a switch button or
// prepared message. An omitted filter accepts all supported chat kinds.
type InlinePeers uint16

const (
	InlineSameBot InlinePeers = 1 << iota
	InlinePM
	InlineBotPM
	InlineChat
	InlineMegagroup
	InlineBroadcast
	// A nonempty filter containing only unsupported types must not allow all.
	InlineOther
)

func (types InlinePeers) Allows(c Chat, bot int64) bool {
	var kind InlinePeers
	switch c.Kind {
	case KindUser, KindSaved:
		kind = InlinePM
	case KindBot:
		kind = InlineBotPM
		if c.ID == bot {
			kind |= InlineSameBot
		}
	case KindGroup:
		kind = InlineChat
		if IsChannelID(c.ID) || c.Forum {
			kind = InlineMegagroup
		}
	case KindChannel:
		kind = InlineBroadcast
	default:
		return false
	}
	return types == 0 || types&kind != 0
}

// InlineQueryButton switches the composer to a query without sending it.
type InlineQueryButton struct {
	SamePeer bool
	Query    string
	Peers    InlinePeers
}

// PreparedInline is the message Telegram returned for a Mini App's opaque id.
type PreparedInline struct {
	Choice *InlineChoice
	Peers  InlinePeers
}

type InlineSwitchStore interface {
	StartInlineBot(ctx context.Context, bot int64, param string) (Chat, error)
	PreparedInlineMessage(ctx context.Context, bot int64, id string) (PreparedInline, error)
}

// RecentInlineSource suggests bots for @ at the start of the field.
// RecentInlineBots returns immediately, even while the rating is refreshed.
type RecentInlineSource interface {
	RecentInlineBots() []InlineBot
	RemoveRecentInlineBot(ctx context.Context, bot int64) error
}
