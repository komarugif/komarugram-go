// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"time"
)

// MessageID is Telegram's per-dialog message identifier.
type MessageID int

// MessageKey is globally unique inside the local database. Telegram message
// IDs alone are only unique within an account/dialog combination.
type MessageKey struct {
	AccountID string
	ChatID    int64
	MessageID MessageID
}

// MessageKind describes the payload needed by the renderer without retaining
// the complete MTProto update as the application's database model.
type MessageKind uint8

const (
	MessageText MessageKind = iota
	MessagePhoto
	MessageVideo
	MessageFile
	MessageVoice
	MessageService
	MessageSticker
	MessageGIF
	MessageMusic
	MessagePoll
	// MessageRound is a video message, the round one, which plays in the
	// client with its sound, as a voice message does.
	MessageRound
)

// MaxMediaBytes is the most of a file the client reads into memory whole,
// to draw it: a larger one is streamed, as a video or a file is to open it.
const MaxMediaBytes = 64 << 20

// ErrMediaTooLarge is media larger than MaxMediaBytes, asked for whole.
var ErrMediaTooLarge = fmt.Errorf("media exceeds %d MiB limit", MaxMediaBytes>>20)

// Whole tells whether m's media is small enough to be read whole.
func (m *MessageMedia) Whole() bool {
	return m != nil && m.Size <= MaxMediaBytes
}

// MessageMedia contains durable presentation metadata. The Telegram download
// location/file_reference belongs in the account database adapter because it
// can expire and must not leak into UI state.
type MessageMedia struct {
	RoundShapes []RoundShapeEvent `json:",omitempty"`
	Preview     []byte
	Thumbnail   *MessageMedia
	// LocalPreview is a cached still made before upload. It keeps its ID
	// when Telegram gives the attachment its own media and thumbnail IDs.
	LocalPreview *MessageMedia `json:",omitempty"`
	// StickerSet identifies the pack of a sticker or custom emoji. It is nil
	// for documents without a usable pack reference.
	StickerSet *StickerSetRef `json:",omitempty"`
	// TextColor marks a custom emoji drawn in the color of the text around
	// it, as Telegram marks some: its shape, not its own colors.
	TextColor bool `json:",omitempty"`
	// Premium marks restricted stickers and non-free custom emoji.
	Premium bool `json:",omitempty"`
	// PremiumKnown distinguishes unrestricted media from old cached documents
	// that predate entitlement metadata.
	PremiumKnown bool `json:",omitempty"`
	// Emoji is the emoji a sticker stands for, which a list shows before
	// the word, as Telegram's clients do.
	Emoji     string `json:",omitempty"`
	ID        string
	FileName  string
	MIMEType  string
	Size      int64
	Width     int
	Height    int
	Duration  time.Duration
	Performer string
	Title     string
	// Waveform is a voice message's loudness in 5-bit bars, as Telegram
	// packs it (see voice.Bars); nil when the sender gave none.
	Waveform []byte `json:",omitempty"`
	// Motion is the video a profile photo plays, in its place, looped; nil for one
	// that is only a picture.
	Motion *MessageMedia `json:",omitempty"`
	// Variants are smaller renditions of the same picture that can be
	// downloaded on their own, smallest first. The media itself is the
	// largest. Messages cached before variants existed have none.
	Variants []MessageMedia `json:",omitempty"`
}

// StickerSetRef is the durable part of Telegram's inputStickerSet. Type is
// "id", "short_name", "dice", or one of the named built-in emoji sets.
// Keeping the reference on media also covers custom emoji documents fetched
// from text entities after their message was cached.
type StickerSetRef struct {
	Type       string
	ID         int64  `json:",omitempty"`
	AccessHash int64  `json:",omitempty"`
	ShortName  string `json:",omitempty"`
	Emoticon   string `json:",omitempty"`
}

// Variant returns the smallest rendition that covers w×h pixels, or the
// media itself when no smaller one does.
func (m *MessageMedia) Variant(w, h int) *MessageMedia {
	for i := range m.Variants {
		v := &m.Variants[i]
		if v.Width >= w && v.Height >= h {
			return v
		}
	}
	return m
}

// Message is the durable, renderer-independent part of a history item.
// ContentRevision must change when anything affecting layout changes (an edit,
// media metadata becoming available, reply preview update, and so on).
type Message struct {
	// Ephemeral belongs to this session only, with a local row id.
	Ephemeral *Ephemeral `json:"-"`
	// WelcomeID is a template ID, never an ordinary history message ID.
	WelcomeID int `json:"-"`
	// Scheduled is set only on display copies in the scheduled messages page.
	Scheduled *ScheduledMessage `json:"-"`
	WebPage   *WebPreview       `json:",omitempty"`
	Gift      *Gift             `json:",omitempty"`
	// Place is the location or venue the message shows; Contact, the
	// contact it shares.
	Place   *Place   `json:",omitempty"`
	Contact *Contact `json:",omitempty"`
	Poll    *Poll    `json:",omitempty"`
	// Todo is the message's checklist.
	Todo *Todo `json:",omitempty"`
	// Service is what a service message tells. Messages cached before
	// it existed have none, and show as a service message only.
	Service     *ServiceAction `json:",omitempty"`
	Attachments []Message      `json:"-"`
	Key         MessageKey
	SenderID    int64
	Kind        MessageKind
	Text        string
	// Transcript is supplied with a voice or video message. It is not
	// part of the caption, its entities or the text offered for editing.
	Transcript *Transcript `json:",omitempty"`
	SenderName string
	// SenderBoosts is how many boosts its sender gave the group.
	SenderBoosts int `json:",omitempty"`
	Entities     []Entity
	Buttons      [][]MessageButton
	// Keyboard is the reply keyboard the message sets for the chat, and
	// KeyboardHide takes the last one away.
	Keyboard     *ReplyKeyboard `json:",omitempty"`
	KeyboardHide bool           `json:",omitempty"`
	Date         time.Time
	EditedAt     time.Time
	// HiddenEditAt is the date of an edit Telegram asks not to show
	// (edit_hide), which EditedAt leaves out: messages.getHistory's hash
	// folds it all the same (see tgstore's historyHash).
	HiddenEditAt     time.Time `json:",omitzero"`
	Outgoing         bool
	ReplyToMessageID MessageID
	ReplyQuote       string `json:",omitempty"`
	// ReplyQuoted: the reply quotes a part of the message the sender chose
	// (messageReplyHeader.quote), ReplyQuote, which its quote shows whole
	// with a quote mark, as Telegram Desktop's manualQuote.
	ReplyQuoted   bool `json:",omitempty"`
	ForwardFromID int64
	ForwardDate   time.Time
	// ForwardPostID is the post of ForwardFromID, a channel, the message
	// was forwarded from (fwd_from.channel_post), 0 for none.
	ForwardPostID   MessageID `json:",omitempty"`
	GroupedID       int64
	Media           *MessageMedia
	ContentRevision uint64
	// LocalStatus is a transient annotation beside the message time.
	LocalStatus string `json:"-"`
	// ExpiresAt is when a message of a secret chat goes, LifeTime seconds
	// after its countdown began; zero while nothing counts.
	ExpiresAt time.Time `json:"-"`
	LifeTime  int       `json:"-"`
	// NoForwards is set when the message protects its content: it cannot
	// be forwarded or saved.
	NoForwards bool `json:",omitempty"`
	// MediaSpoiler marks media its sender hid under a spoiler, or one that
	// destructs itself once seen.
	MediaSpoiler bool `json:",omitempty"`
	// MediaTTL is the lifetime of a cloud attachment after opening, in
	// seconds, or ViewOnce. A spoiler alone has no lifetime.
	MediaTTL int `json:",omitempty"`
	// Post is set for a message a channel posted.
	Post bool `json:",omitempty"`
	// ForwardName is who the forwarded message came from, as a name.
	ForwardName string `json:",omitempty"`
	// Forwards counts how often a channel post was shared.
	Forwards int `json:",omitempty"`
	// ViaBotID and ViaBot name the inline bot that sent the message.
	ViaBotID int64  `json:",omitempty"`
	ViaBot   string `json:",omitempty"`
	// Views counts who saw a channel post; PostAuthor signs it.
	Views      int    `json:",omitempty"`
	PostAuthor string `json:",omitempty"`
	// Comments counts a channel post's comments when its channel has a
	// discussion group, which CommentsOpen marks, 0 comments included;
	// Commenters are the peers who commented last, newest first.
	Comments     int        `json:",omitempty"`
	CommentsOpen bool       `json:",omitempty"`
	Commenters   []int64    `json:",omitempty"`
	Reactions    []Reaction `json:",omitempty"`
	// ReactionsListed is set when the account may see who reacted.
	ReactionsListed bool `json:",omitempty"`
	// Deleted marks a message Telegram deleted that the cache kept.
	Deleted bool `json:",omitempty"`
	// RecommendationID and RecommendationRank name the For You batch
	// that recommended the message (feed.forYouFeed's
	// recommendation_id) and its 1-based place among its items. Set
	// only on feed posts, for the attribution feed events carry.
	RecommendationID   int64 `json:",omitempty"`
	RecommendationRank int   `json:",omitempty"`
	// ReplyToTopID is the root of the thread a reply is in, when it
	// replies to another reply there.
	ReplyToTopID MessageID `json:",omitempty"`
	// ForumTopic is set when the message's reply header marks it as part of
	// a forum topic: it replies to the topic's root, or to a message in it.
	ForumTopic bool `json:",omitempty"`
	// Rich is a rich message's article; Text is its summary then.
	Rich *RichPage `json:",omitempty"`
	// Story is what a story has beyond a message: see StoryMessage.
	Story *Story `json:",omitempty"`
	// Playlist is set for a song of the playlist of a user's profile
	// (SharedSavedMusic), no message of a chat: Key.ChatID is the user,
	// Key.MessageID its place in the playlist, counted from -1 down.
	Playlist bool `json:",omitempty"`
	// StoryOf is the story a message of a chat carries, forwarded to it or
	// one the account was mentioned in: its media is the story's, a photo
	// or a video, its text the story's caption. ReplyToStory is the story
	// a message replies to.
	StoryOf      *StoryRef `json:",omitempty"`
	ReplyToStory *StoryRef `json:",omitempty"`
	// MediaUnread is Telegram's mark of a voice message nobody listened to
	// yet: the account, for one that came, or who it was sent to. Telegram
	// sets it on an unread mention as well; only voice messages show it.
	MediaUnread bool `json:",omitempty"`
	// Streaming marks a message a bot streams as it writes it, not one yet:
	// see StreamedDrafts. Stoppable is set when the account may stop it.
	Streaming bool `json:"-"`
	Stoppable bool `json:"-"`
	// Translated tells that the history shows a translation in place of the
	// message's own text, which the interface alone does.
	Translated Translated `json:"-"`
	// Sending marks a message the account sent that Telegram has not taken
	// yet, which only the history shows: it has an id of its own, below
	// zero, until Telegram's comes.
	Sending bool `json:"-"`
	// SendError is a failed outgoing request, retained for retry or cancellation.
	SendError string `json:"-"`
	// LocalPremium marks content kept only on this device.
	LocalPremium bool `json:",omitempty"`
	// Journal identifies local rows, including the service plate. AdminEventID
	// lets media renew a file reference without looking up a deleted message.
	AdminEventID int64         `json:",omitempty"`
	Journal      *JournalEvent `json:"-"`
	// VersionOf is set for an earlier version of an edited message, or the
	// message as it is among them, in the history of its edits (Versions):
	// the id of that message, whose own is made up.
	VersionOf MessageID `json:"-"`
	// MigratedID is the original id of a basic group's read-only row in
	// its successor's list. Only the view uses a separate row number.
	MigratedID MessageID `json:"-"`
}

// Local reports whether m is a row the client shows on its own, such as a
// bot's draft, a pending send, an edit or a row from the previous group.
// It is not one to reply to, select or keep the layout of.
func (m Message) Local() bool {
	return m.Ephemeral != nil || m.Journal != nil || m.Streaming || m.Sending || m.VersionOf != 0 || m.MigratedID != 0 || m.LocalPremium && m.Key.MessageID < 0
}

// Transcript keeps the speech text separately from the message text.
type Transcript struct {
	Text   string
	Stamps []TranscriptStamp `json:",omitempty"`
}

// TranscriptStamp points to a UTF-8 byte boundary in Transcript.Text.
type TranscriptStamp struct {
	Offset int
	TimeMS int
}

// GeneralTopic is the id of the topic every forum has, whose messages have
// no reply header.
const GeneralTopic = 1

// TopicID is the forum topic the message is in: the topic it names, the one
// its creation opened, or else the General one. It means something only for
// a message of a forum.
func (m Message) TopicID() int {
	switch {
	case m.Service != nil && m.Service.Kind == ServiceTopicCreate:
		return int(m.Key.MessageID)
	case m.ForumTopic && m.ReplyToTopID != 0:
		return int(m.ReplyToTopID)
	case m.ForumTopic:
		return int(m.ReplyToMessageID)
	}
	return GeneralTopic
}

// CommentsStore opens the comments of channel posts.
type CommentsStore interface {
	// OpenComments returns the chat that shows the comments to post, a
	// channel post with CommentsOpen. The chat's history loads as any
	// chat's does; its first message is the post as the discussion group
	// has it.
	OpenComments(post Message) Chat
}

// Revision returns a ContentRevision for m that changes with anything stored
// in it: an edit, a reaction, a view. A store without its own counter sets it
// from this.
func Revision(m Message) uint64 {
	m.ContentRevision = 0
	b, err := json.Marshal(m)
	if err != nil {
		return 1
	}
	h := fnv.New64a()
	h.Write(b)
	// 0 is reserved for "not set".
	return h.Sum64()>>1 | 1
}

// TimedMedia is incoming cloud media whose opening consumes a view.
// A retained local copy of a deleted message has already expired.
func (m Message) TimedMedia() bool {
	return m.MediaTTL > 0 && !m.Outgoing && !m.Deleted && m.Media != nil && m.Key.ChatID > 0 && m.Key.MessageID > 0
}

// ExpiredMedia is a timed attachment kept after its time was out: Telegram has
// none of it to give any more, and what the account lacks of it stays lacking.
func (m Message) ExpiredMedia() bool {
	return m.MediaTTL > 0 && m.Deleted && m.Media != nil
}

// MediaTimers starts the clock at the first displayed frame or playback.
// A zero deadline with an active timer means the view lasts until close.
type MediaTimers interface {
	OpenTimedMedia(Message) (time.Time, bool)
	CloseTimedMedia(MessageKey)
	MediaDeadline(MessageKey) (time.Time, bool)
}

// Reaction is one kind of reaction to a message and how many chose it.
type Reaction struct {
	// Emoji is the reaction's emoji; DocumentID, a custom emoji instead;
	// Paid, the Telegram Stars reaction.
	Emoji      string `json:",omitempty"`
	DocumentID int64  `json:",omitempty"`
	Paid       bool   `json:",omitempty"`
	Count      int
	// Chosen is set when the account chose it.
	Chosen bool `json:",omitempty"`
}

// WithMedia returns a copy of m that shows media, such as one of the
// variants of its own, in place of m.Media.
func (m Message) WithMedia(media *MessageMedia) Message {
	m.Media = media
	return m
}

// HistoryCursor is opaque synchronization state for paging in either
// direction. The database may encode Telegram offsets or a local row key.
type HistoryCursor string

// HistorySlice is one ordered page returned from the local cache or network.
type HistorySlice struct {
	Messages    []Message
	Older       HistoryCursor
	Newer       HistoryCursor
	HasOlder    bool
	HasNewer    bool
	FromNetwork bool
}

// History is the state a chat view needs while pages are loaded around an
// anchor. It is deliberately separate from Chat, which stays a cheap list row.
type History struct {
	Revision     uint64
	Offline      bool
	Messages     []Message
	LoadingOlder bool
	LoadingNewer bool
	HasOlder     bool
	HasNewer     bool
	Err          error
	// ThreadRoot is the root of a thread chat, such as a post's comments:
	// replies to it quote nothing, since every message there replies to it.
	ThreadRoot MessageID
	// Count is how many messages Telegram counts in a thread chat, a
	// topic's first message included, once Counted is set: a topic's
	// header tells it, as Telegram Desktop's does.
	Count   int
	Counted bool
}

// RenderEnvironment identifies every external input that can change a
// message's measured height. It is comparable and suitable for a database
// compound key. ScaleMilli is device scale multiplied by 1000.
type RenderEnvironment struct {
	// WidthPx is the width of the history, up to the width past which no
	// row is laid out wider: wider histories keep their heights under it.
	WidthPx        int
	ScaleMilli     int
	TextScaleMilli int
	Locale         string
	FontRevision   uint32
	// LookRevision tells the parts of the look that change how wide a
	// message's time is, and so whether it fits on the text's last line:
	// its seconds and the marks of edited and deleted messages; and whether
	// others' messages are plain, without bubbles. Colors change no height
	// and are not in it.
	LookRevision     uint32
	RendererRevision uint32
}

// MessageLayout is a disposable cached measurement. It must never be treated
// as message data: a different environment or content revision is a cache miss.
type MessageLayout struct {
	Key             MessageKey
	Environment     RenderEnvironment
	ContentRevision uint64
	HeightPx        int
	MeasuredAt      time.Time
	// Profile, when set, is what the row's layout tells of its layout at
	// any width (the UI's row profile), kept under Environment without its
	// width (RowProfiles).
	Profile []byte
}

// ReserveRow is a message the cache keeps after where a history is, as
// HistoryReserve tells it: its revision, whether it is the account's, the
// album it is a part of, whether it has media or is a service message;
// how high its row was laid out in the environment asked, at the revision
// told (Height -1 where it was not), and its row's profile, at the
// revision told (MessageLayout.Profile; nil for none).
type ReserveRow struct {
	ID              MessageID
	Revision        uint64
	Outgoing        bool
	GroupedID       int64
	Media, Service  bool
	Height          int
	HeightRevision  uint64
	Profile         []byte
	ProfileRevision uint64
}

// HistoryWindow is a store whose loaded history can move to the messages
// its cache keeps around a message at once (LoadAround), rather than page
// by page to them: the view went far into the rows whose room the history
// keeps. LoadAround tells whether it started; the history comes as pages
// do.
type HistoryWindow interface {
	LoadAround(chat int64, id MessageID) bool
}

// RowShapes is a store that reads the profiles its cache keeps of the
// rows of a chat's messages low to high, laid out in env at any width, in
// the encoding of version, without the messages: the history draws the
// skeletons of rows it let go of by them. It reads the cache: it is not
// called from a frame.
type RowShapes interface {
	ProfilesBetween(chat int64, env RenderEnvironment, version byte, low, high MessageID) map[MessageID][]byte
}

// HistoryReserve is a store that tells what its cache keeps of a chat's
// history after a message: the messages of the run it keeps whole after
// it, oldest first, at most limit of them, with their heights in env and
// their rows' profiles of the version of their encoding asked. The
// history reserves the room of the rows below what it has loaded by them,
// and draws them as skeletons until their pages come. It reads the cache:
// it is not called from a frame.
type HistoryReserve interface {
	Reserve(chat int64, after MessageID, env RenderEnvironment, version byte, limit int) []ReserveRow
}

// CachedHistory is a store that reads the messages of a chat's history
// its cache keeps, without Telegram: from message from on, in the run it
// keeps whole with it, oldest first, at most limit of them, as a page of
// the history would bring them. The history measures by them the rows of
// the reserve the scroll went past without laying them out. It reads the
// cache: it is not called from a frame.
//
// CachedLookup is message id of chat as the store has it without
// Telegram, for a reply that names it: in the cache's history, or looked
// up on its own before; known is false when it has none.
type CachedHistory interface {
	CachedFrom(chat int64, from MessageID, limit int) []Message
	CachedLookup(chat int64, id MessageID) (m Message, state LookupState, known bool)
}

// RowProfiles is a store that keeps the profiles of rows that come with
// their layouts (MessageLayout.Profile): Profiled tells the revisions of
// the messages of chat it has one of, laid out in env at any width, in the
// version of their encoding, the first byte of each.
type RowProfiles interface {
	Profiled(chat int64, env RenderEnvironment, version byte) map[MessageID]uint64
}

// LayoutChunk stores a prefix-sum segment. Chunk totals let a scrollbar map a
// large pixel offset to a small range without loading or summing every message.
type LayoutChunk struct {
	AccountID     string
	ChatID        int64
	FirstMessage  MessageID
	LastMessage   MessageID
	Environment   RenderEnvironment
	MessageCount  int
	TotalHeightPx int64
	// Revision changes whenever a member measurement changes.
	Revision uint64
}

// Viewport is the durable scroll position. The logical anchor is authoritative;
// AbsoluteOffsetPx is only an acceleration hint for a matching environment.
type Viewport struct {
	AccountID        string
	ChatID           int64
	AnchorMessageID  MessageID
	AnchorOffsetPx   int
	AbsoluteOffsetPx int64
	AtEnd            bool
	Environment      RenderEnvironment
	UpdatedAt        time.Time
}

// HistoryStore is the boundary a future SQLite implementation can satisfy.
// Keeping it separate from Store avoids forcing chat-list-only/demo stores to
// implement history before the history UI exists.
type HistoryStore interface {
	LoadHistory(context.Context, string, int64, HistoryCursor, int) (HistorySlice, error)
	SaveMessages(context.Context, []Message) error
	LoadViewport(context.Context, string, int64) (Viewport, bool, error)
	SaveViewport(context.Context, Viewport) error
	LoadMessageLayouts(context.Context, string, int64, RenderEnvironment) ([]MessageLayout, []LayoutChunk, error)
	SaveMessageLayouts(context.Context, []MessageLayout, []LayoutChunk) error
}

// Entity offsets and lengths use Telegram's UTF-16 code units.
type Entity struct {
	Kind           string
	Offset, Length int
	URL            string
	DocumentID     int64
	Language       string `json:",omitempty"`
	Collapsed      bool   `json:",omitempty"`
	// Date and DateFormat are a formatted date's: Unix seconds, and how it
	// is written.
	Date       int64      `json:",omitempty"`
	DateFormat DateFormat `json:",omitempty"`
	// Button is an inline button's, in a rich message's text.
	Button *MessageButton `json:",omitempty"`
}

// DateFormat is how a formatted date entity is written, as Telegram's
// flags say.
type DateFormat uint8

const (
	DateRelative DateFormat = 1 << iota
	DateShortTime
	DateLongTime
	DateShortDate
	DateLongDate
	DateDayOfWeek
)

// MessageButton is a button of a bot's keyboard, under a message or in a
// reply keyboard. Kind is "url" (opens URL), "callback" (asks the bot,
// with Data, and shows its answer), "copy" (copies Copy), "text" (a reply
// keyboard's button, which sends its own Text) or "action" for what this
// client does not do: it shows the button disabled.
type MessageButton struct {
	Switch          *InlineQueryButton `json:",omitempty"` // Kind "switch_inline".
	Text, URL, Kind string
	Data            []byte `json:",omitempty"`
	Copy            string `json:",omitempty"`
}

// PhotoGallery pages a chat's photos independently of its visible history.
// Sources may use Telegram search or an offline cache. A page is oldest
// first: before it when dir is negative, after it otherwise.
type PhotoGallery interface {
	ChatPhotos(ctx context.Context, chat int64, anchor MessageID, dir, limit int) (GalleryPage, error)
}

// GIFGallery pages a chat's GIFs, as PhotoGallery its photos and videos: a
// GIF opened goes on to the chat's other GIFs, as in Telegram Desktop, and
// a photo to its photos and videos, not to the GIFs.
type GIFGallery interface {
	ChatGIFs(ctx context.Context, chat int64, anchor MessageID, dir, limit int) (GalleryPage, error)
}

// GalleryPage is a page of a chat's photos, of its GIFs or of the photos of
// its profile.
type GalleryPage struct {
	Messages []Message
	// Total counts the photos of the whole gallery, 0 when it is not known,
	// as for a page read from the offline cache.
	Total int
	// More tells whether there are photos past the page, in its direction.
	More bool
	// Next, for the photos of a profile, is where the page after this one
	// starts; empty after the last one.
	Next string
	// Current, for the photos of a profile, is the key of the one among Messages the
	// profile shows now, where the viewer opens; zero when none of them is.
	Current MessageID
}

// ChatWatcher learns which chats are on screen, so that a store can keep
// up to date the ones Telegram pushes no updates for, such as a channel the
// account has not joined. viewer is whatever shows the chat, such as a
// window's history; chat 0 means it shows none any more.
type ChatWatcher interface {
	WatchChat(viewer any, chat int64)
}

// HistoryReleaser is a store that keeps the histories of the chats shown
// before in memory, to go back to them at once, and lets go of them when no
// window is there to show one.
type HistoryReleaser interface {
	ReleaseHistories()
}

// LayoutKeeper is a store that keeps how high the rows of histories are and
// where each chat was left, all of one layout of messages: with bubbles, or
// plain. KeepLayouts tells it the one messages are drawn in now; what it has
// of the other goes, and the histories it loaded are to open anew: changed.
// ok is false while the store cannot tell yet, and is to be asked again.
type LayoutKeeper interface {
	KeepLayouts(plain bool) (changed, ok bool)
}

// ConversationStore exposes asynchronous history without blocking a Gio frame.
type ConversationStore interface {
	OpenChat(int64)
	History(int64) History
	LoadOlder(int64)
	LoadNewer(int64)
	Viewport(int64) (Viewport, bool)
	SaveView(Viewport, []MessageLayout)
	Layouts(int64, RenderEnvironment) []MessageLayout
	Media(context.Context, Message) ([]byte, error)
}

// LookupState tells how far finding a single message has gone.
type LookupState uint8

const (
	// LookupLoading: the message is on its way.
	LookupLoading LookupState = iota
	// LookupFound: the message is at hand.
	LookupFound
	// LookupGone: Telegram has no such message, as a deleted one.
	LookupGone
)

// MessageLookup finds single messages that a chat's loaded history does
// not hold, such as the one a reply quotes or a pin names. It never
// blocks: the first ask starts the search, and the store tells of its end
// as of any change.
type MessageLookup interface {
	LookupMessage(chat int64, id MessageID) (Message, LookupState)
}

// PinnedSource knows the pinned messages of chats.
type PinnedSource interface {
	// PinnedMessages returns the ids of chat's pinned messages, oldest
	// first, as far as they are known, and none while the account hid
	// them. The first ask starts loading them; the store tells of changes
	// as of any other.
	PinnedMessages(chat int64) []MessageID
	// HidePinned hides chat's pinned messages until another one is pinned,
	// as Telegram Desktop does for a member who may not unpin them. What it
	// returns shows them again, unless they were hidden anew since; nil when
	// there was nothing to hide.
	HidePinned(chat int64) (undo func())
}

// PinnedListSource is a PinnedSource that shows the pinned messages of a chat
// as a history of their own.
type PinnedListSource interface {
	// OpenPinnedList returns the chat whose history has the pinned messages
	// of chat, which may be a topic's, loaded around message at, or from the
	// newest for 0. What is asked of the chat is asked of the one the
	// messages are in, and its pinned messages are those of chat. 0: there
	// is no such list.
	OpenPinnedList(chat int64, at MessageID) int64
}

// PinOptions are what goes with pinning a message.
type PinOptions struct {
	// Silent: the members are not notified.
	Silent bool
	// OnlyMe, in a private chat: the other one does not see it pinned.
	OnlyMe bool
}

// MessagePinner is a Store that pins messages of a chat.
type MessagePinner interface {
	// CanPin tells whether message id of chat may be pinned by the account,
	// and is not. One whose unpinning can be undone may not.
	CanPin(chat int64, id MessageID) bool
	// PinMessages pins ids, oldest first, with one notification for them all.
	// They may wait in a queue, and show pinned meanwhile: it returns once the
	// first was pinned, refused or put off, and a refusal later is told as a
	// SendFailure.
	PinMessages(ctx context.Context, chat int64, ids []MessageID, o PinOptions) error
}

// PinsLeft is what of a chat's messages waits to be pinned and unpinned.
type PinsLeft struct {
	Pin, Unpin int
	// Until is when it goes on, where Telegram asked to wait.
	Until time.Time
}

// PinQueue is a Store whose messages are pinned one after another.
type PinQueue interface {
	PinsQueued(chat int64) PinsLeft
}

// MessageUnpinner is a Store that takes messages off the pinned ones of a
// chat, for everyone in it.
type MessageUnpinner interface {
	// CanUnpin tells whether message id of chat is pinned and the account
	// may unpin it; for id 0, whether it may unpin any.
	CanUnpin(chat int64, id MessageID) bool
	// WithholdPinned leaves messages out of the pinned ones, ids or all when
	// there are none, while unpinning them can be undone. What it returns
	// shows them again, and is called when they are unpinned too.
	WithholdPinned(chat int64, ids []MessageID) (release func())
	// UnpinMessages unpins ids, or all of the chat's when there are none, as
	// PinMessages pins.
	UnpinMessages(ctx context.Context, chat int64, ids []MessageID) error
}
