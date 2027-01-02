package model

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
)

type PickerTab int

const (
	PickerEmoji PickerTab = iota
	PickerStickers
	PickerGIF
)

// PickerItem contains display data only. Telegram access hashes stay in the store.
type PickerItem struct {
	Keywords   string
	ID, Emoji  string
	DocumentID int64
	Media      Message
	Custom     bool
	// Inline is the result of a bot an item of the GIF search is, nil for
	// any other: it is sent as the result.
	Inline *InlineChoice `json:",omitempty"`
}

// UnmarshalJSON reads an item as it is kept, in the outbox and among the
// recent ones, also as kept before its result was an InlineChoice: by
// QueryID and ResultID of its own.
func (i *PickerItem) UnmarshalJSON(b []byte) error {
	type plain PickerItem
	var v struct {
		plain
		QueryID  int64
		ResultID string
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*i = PickerItem(v.plain)
	if i.Inline == nil && v.ResultID != "" {
		i.Inline = &InlineChoice{QueryID: v.QueryID, ResultID: v.ResultID, HideVia: true}
	}
	return nil
}

type PickerPack struct {
	ID    int64
	Title string
	Items []PickerItem
	// Complete is false while Items only contains featured cover documents.
	Complete bool
	// Ref opens the full set from a featured preview.
	Ref StickerSetRef
}
type PickerPage struct {
	Recent []PickerItem
	Packs  []PickerPack
	// Featured contains server-recommended sets not installed by this account.
	Featured []PickerPack
	Items    []PickerItem
	Next     string
	// Stale tells a page as the store last kept it, shown while it asks
	// Telegram what changed since: PickerRefresher brings the page after.
	Stale bool `json:",omitempty"`
}
type PickerRequest struct {
	Tab                     PickerTab
	Query, Offset, Language string
	ChatID                  int64
}
type OutgoingMessage struct {
	// Never deliver an explicitly private command as a public message.
	Private  bool        `json:"-"`
	WebPage  *WebPreview `json:",omitempty"`
	Schedule Schedule    `json:",omitzero"`
	Silent   bool        `json:",omitempty"`
	RandomID int64
	Text     string
	Entities []Entity
	Item     *PickerItem
	Path     string
	AsMedia  bool
	Tasks    []string
	// ReplyTo is the message of the same chat this one replies to, 0 for
	// none.
	ReplyTo MessageID
	// Voice makes the file at Path, Opus in OGG, MP3 or M4A, a voice
	// message.
	Voice *VoiceNote
	Round *RoundNote `json:",omitempty"`
	// FFmpeg is the FFmpeg the user set, beside which ffprobe inspects a
	// video sent as media; empty for the one on PATH.
	FFmpeg string
	// Files, when set, are the files sent, with Text as their caption.
	Files *OutgoingFiles
	// Inline, when set, sends a bot's result, and nothing else of the
	// message: see InlineChoice.
	Inline *InlineChoice `json:",omitempty"`
	// Story, when set, is the story sent, as media of the message: its key
	// is the story's peer and id.
	Story *Message `json:",omitempty"`
	// Paced marks one of several messages sent to several chats together:
	// they go one after another, with a pause after each.
	Paced bool `json:",omitempty"`
}

// InlineChoice is the bot's result the message sends, nil for none: its
// own, or its picker item's.
func (m OutgoingMessage) InlineChoice() *InlineChoice {
	if m.Inline != nil {
		return m.Inline
	}
	if m.Item != nil {
		return m.Item.Inline
	}
	return nil
}

// OutgoingFiles are files sent together, as Telegram Desktop's box for
// sending files sends them: photos compressed or as documents, in albums
// or one by one.
type OutgoingFiles struct {
	// Paths are the files, in the order they are sent.
	Paths []string
	// Documents sends photos and videos as files. Group puts what can go in
	// an album in one. HighQuality lets photos keep up to 2560 pixels a
	// side instead of 1280.
	Documents, Group, HighQuality bool
	// Animated are the places in Paths of videos that go as GIFs: what the media
	// editor makes of a GIF.
	Animated []int
	// SilentAsVideo sends videos without sound as videos, which Telegram would
	// otherwise make GIFs of.
	SilentAsVideo bool
	// Spoilers are the places in Paths of photos and videos hidden under a
	// spoiler until they are tapped, as Telegram Desktop's box hides them.
	Spoilers []int `json:",omitempty"`
	// TTLs, when present, has one entry per path. Zero uses the default
	// (the chat timer in secret chats). Cloud media also allow ViewOnce.
	TTLs []int `json:",omitempty"`
}

const ViewOnce = 1<<31 - 1

var ErrAttachmentTimer = errors.New("attachment timer requires a photo or video in a personal chat")
var ErrTimerScheduled = errors.New("self-destructing media cannot be scheduled")

func (f *OutgoingFiles) TTL(i int) int {
	if f == nil || len(f.TTLs) == 0 {
		return 0
	}
	return f.TTLs[i]
}

// IsAnimated reports whether the file at place i goes as a GIF.
func (f *OutgoingFiles) IsAnimated(i int) bool {
	return f != nil && slices.Contains(f.Animated, i)
}

// IsSpoiler reports whether the file at place i goes under a spoiler.
func (f *OutgoingFiles) IsSpoiler(i int) bool {
	return f != nil && slices.Contains(f.Spoilers, i)
}

// VoiceNote is what Telegram shows of a voice message before it is played.
type VoiceNote struct {
	Duration time.Duration
	// Waveform is its loudness in 5-bit bars, as Telegram packs it.
	Waveform []byte
}

// RoundNote describes a square MP4 and the JPEG sent alongside it.
type RoundNote struct {
	Duration  time.Duration
	Side      int
	Thumbnail []byte
}

// RandomID is an identity for a message to send, by which Telegram takes
// one sent again for the same.
func RandomID() int64 {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return time.Now().UnixNano()
	}
	v := int64(binary.LittleEndian.Uint64(b[:]))
	if v == 0 {
		return 1
	}
	return v
}

func (m OutgoingMessage) Validate() error {
	if f := m.Files; f != nil && len(f.TTLs) != 0 {
		if len(f.TTLs) != len(f.Paths) {
			return errors.New("missing attachment timer")
		}
		for _, ttl := range f.TTLs {
			if ttl < 0 || ttl > 60 && ttl != ViewOnce {
				return errors.New("invalid attachment timer")
			}
		}
	}
	if m.RandomID == 0 {
		return errors.New("missing message identity")
	}
	if r := m.Round; r != nil && (m.Path == "" || m.Files != nil || m.Voice != nil || m.Item != nil || m.Inline != nil || m.Text != "" || len(m.Tasks) > 0 || r.Side <= 0 || r.Duration <= 0 || r.Duration > time.Minute || len(r.Thumbnail) == 0) {
		return errors.New("invalid video message")
	}
	if m.Files != nil && len(m.Files.Paths) == 0 {
		return errors.New("no files to send")
	}
	count := 1
	if m.Files != nil {
		count = len(m.Files.Paths)
	}
	if err := m.Schedule.Validate(count); err != nil {
		return err
	}
	if m.Schedule.Repeat != 0 && m.InlineChoice() != nil {
		return errors.New("an inline result cannot repeat")
	}
	if m.Inline != nil {
		if m.Inline.ResultID == "" || m.Item != nil || m.Path != "" || m.Files != nil || m.Voice != nil || len(m.Tasks) > 0 {
			return errors.New("an inline result goes alone")
		}
		return nil
	}
	if m.Story != nil {
		if m.Text != "" || m.Item != nil || m.Path != "" || m.Files != nil || m.Voice != nil || len(m.Tasks) > 0 {
			return errors.New("a story goes alone")
		}
		return nil
	}
	if strings.TrimSpace(m.Text) == "" && m.Item == nil && m.Path == "" && m.Files == nil {
		return errors.New("empty message")
	}
	if len(utf16.Encode([]rune(m.Text))) > 4096 {
		return errors.New("message exceeds 4096 characters")
	}
	if len(m.Tasks) > 0 {
		if strings.TrimSpace(m.Text) == "" || len(m.Tasks) > 30 {
			return errors.New("a checklist needs a title and at most 30 tasks")
		}
		for _, t := range m.Tasks {
			if strings.TrimSpace(t) == "" {
				return errors.New("empty task")
			}
		}
	}
	return nil
}

type MessageSender interface {
	Send(context.Context, int64, OutgoingMessage) error
}

type ComposerStore interface {
	MessageSender
	Picker(context.Context, PickerRequest) (PickerPage, error)
}

// UploadStatus is how far a file on its way to Telegram went: Done bytes of
// Total, both 0 before its upload starts.
type UploadStatus struct {
	Done, Total int64
}

// UploadSource tells of the files on their way, one by one: each file of an
// album is a message of its own.
type UploadSource interface {
	// UploadStatus is key's file's; false for what is no file on its way, or
	// no longer is, Telegram having taken it.
	UploadStatus(key MessageKey) (UploadStatus, bool)
	// CancelUpload takes key's file out of its message, which goes without
	// it; the others go on as they were. It does nothing once the request
	// that carries the file was made.
	CancelUpload(key MessageKey)
}

// OutboxStore accepts a message once its request and attachments are durable.
// Delivery continues independently of the composer and its window.
type OutboxStore interface {
	QueueMessage(context.Context, int64, OutgoingMessage) error
	RetryOutgoing(MessageKey)
	CancelOutgoing(MessageKey)
}

// QueueKind is what goes one after another, with pauses between.
type QueueKind uint8

const (
	// QueueForwards: messages sent to several chats together.
	QueueForwards QueueKind = iota
	QueuePins
	QueueUnpins
	QueueKinds
)

// QueueWork is how far what was asked for got.
type QueueWork struct {
	Kind QueueKind
	// Left of Total are to be done yet, which takes Takes unless Telegram has
	// them wait; Until is when they go on, where it does.
	Left, Total int
	Takes       time.Duration
	Until       time.Time
}

// WorkQueue is a Store that does one after another what Telegram takes no
// faster.
type WorkQueue interface {
	// QueuedWork is what is left of each kind. It is asked in frames.
	QueuedWork() []QueueWork
	// CancelQueued calls off what is left of kind, and returns how many.
	// What is asked of Telegram just then may be done still. It writes to the
	// disk.
	CancelQueued(kind QueueKind) int
}

// ErrNoFFprobe is why a video cannot be sent as one here: nothing can tell its
// size and length.
var ErrNoFFprobe = errors.New("could not inspect video; install ffprobe or attach it as a file")

// SendFailure is a message Telegram will not be asked for again.
type SendFailure struct {
	// Text is what went wrong, as it was told; NoFFprobe says it was ErrNoFFprobe.
	Text      string
	NoFFprobe bool
	// InlineExpired says it was ErrInlineExpired: a bot's result chosen
	// too long ago.
	InlineExpired bool
	// TooSoon says it was ErrScheduleTooSoon.
	TooSoon bool
	// AsFile tells of no failure: a video went as a file, nothing being able to
	// tell its size and length.
	AsFile bool
	// Secret says it was a copy of a message for a secret chat.
	Secret bool
	// Pin and Unpin say it was a message to pin, or to unpin.
	Pin, Unpin bool
}

// SendFailureSource tells of messages that failed, which the queue accepted long
// before. Without it they would only have a mark, wherever they are.
type SendFailureSource interface {
	// TakeSendFailure is the last failure not told yet. It is asked in frames.
	TakeSendFailure() (SendFailure, bool)
}

// LocalPremium is what the client does on its own of what Premium gives. Each
// part is of use with a subscription too, past its higher limits.
type LocalPremium struct {
	// Star shows the Premium star beside the accounts signed in here.
	Star bool
	// Media shows Premium stickers and custom emoji, kept on this device.
	Media bool
	// GIFs and Pins keep the saved GIFs and pinned chats past Telegram's limits.
	GIFs, Pins bool
	// Sync shares what GIFs and Pins keep through a private channel.
	Sync       bool
	FolderTags bool
	// ArchiveMute unlocks the Visibility switch. ArchiveMuteEnabled is its value.
	ArchiveMute, ArchiveMuteEnabled bool
}

// CanSync reports whether Sync has anything to share.
func (l LocalPremium) CanSync() bool { return l.GIFs || l.Pins }

// Consistent is l without Sync when it has nothing to share.
func (l LocalPremium) Consistent() LocalPremium {
	l.Sync = l.Sync && l.CanSync()
	l.ArchiveMuteEnabled = l.ArchiveMute && l.ArchiveMuteEnabled
	return l
}

// AsksForChannel reports whether going from was to l has the user asked about
// the channel: Sync just ticked, or GIFs ticked, which can then go there.
func (l LocalPremium) AsksForChannel(was LocalPremium) bool {
	return l.Sync && (!was.Sync || l.GIFs && !was.GIFs)
}

// Any reports whether any part is on.
func (l LocalPremium) Any() bool { return l != LocalPremium{} }

// AllLocalPremium has every part on.
var AllLocalPremium = LocalPremium{Star: true, Media: true, GIFs: true, Pins: true, Sync: true}

// LocalPremiumStore controls client-only presentation and collections. It never
// changes the account's actual Telegram subscription.
type LocalPremiumStore interface{ SetLocalPremium(LocalPremium) }

// LocalEmojiFilter tells which custom emoji the message field of chat shows as
// ordinary ones: those the account could not really send there. It is asked in
// frames.
type LocalEmojiFilter interface {
	HidesCustomEmoji(chat, document int64) bool
	// CannotSendPaid reports whether paid stickers, or with emoji paid custom
	// emoji, could not be sent to chat, really or locally.
	CannotSendPaid(chat int64, emoji bool) bool
}

// WithoutPaid is items without the paid stickers and custom emoji.
func WithoutPaid(items []PickerItem) []PickerItem {
	var out []PickerItem
	for _, item := range items {
		if m := item.Media.Media; m == nil || !m.Premium {
			out = append(out, item)
		}
	}
	return out
}

// WithoutPaid is the page without the paid stickers and custom emoji, and the
// packs that were nothing else.
func (p PickerPage) WithoutPaid() PickerPage {
	packs := func(packs []PickerPack) []PickerPack {
		var out []PickerPack
		for _, pack := range packs {
			if pack.Items = WithoutPaid(pack.Items); len(pack.Items) > 0 {
				out = append(out, pack)
			}
		}
		return out
	}
	p.Recent, p.Items = WithoutPaid(p.Recent), WithoutPaid(p.Items)
	p.Packs, p.Featured = packs(p.Packs), packs(p.Featured)
	return p
}

type LocalPremiumSource interface{ LocalPinsEnabled() bool }

// PreferSaved deduplicates global search results while retaining saved-pack order.
func PreferSaved(saved, global []PickerItem) []PickerItem {
	out := make([]PickerItem, 0, len(saved)+len(global))
	seen := map[string]bool{}
	for _, items := range [][]PickerItem{saved, global} {
		for _, item := range items {
			if !seen[item.ID] {
				seen[item.ID] = true
				out = append(out, item)
			}
		}
	}
	return out
}

// PickerRefresher is a ComposerStore whose Picker may give a Stale page:
// RefreshPicker waits until it is brought up to date, and gives the page
// of req then.
type PickerRefresher interface {
	RefreshPicker(ctx context.Context, req PickerRequest) (PickerPage, error)
}

// PickerRecentStore optionally persists selections in the account's local cache.
type PickerRecentStore interface {
	RememberPicker(context.Context, PickerTab, PickerItem) error
}

// SavedGIFStore is a ComposerStore that keeps the account's saved GIFs, the
// GIF tab's list, as Telegram Desktop's panel does (messages.saveGif).
type SavedGIFStore interface {
	// SavedGIF reports whether the GIF of media id is among the saved
	// ones, as the store last knew them.
	SavedGIF(id string) bool
	// SaveGIF puts the GIF m shows first among the saved ones, or, with
	// unsave, removes it. A save over the limit drops the last one, and
	// reports it with ErrSavedGIFLimit, the save done.
	SaveGIF(ctx context.Context, m Message, unsave bool) error
}

// ErrSavedGIFLimit tells that a GIF saved took the place of the oldest, the
// saved ones being as many as the account may keep.
var ErrSavedGIFLimit = errors.New("saved GIFs limit reached")

// SavedGIFLimit is how many GIFs an account may keep, by its Premium, as
// Telegram Desktop counts them (saved_gifs_limit).
func SavedGIFLimit(p Premium) int {
	return p.Limit("saved_gifs_limit")
}

// RecentStickerStore is a ComposerStore whose recent stickers can be taken
// off the list (messages.saveRecentSticker with unsave).
type RecentStickerStore interface {
	RemoveRecentSticker(ctx context.Context, item PickerItem) error
}

// PickerItemOf is the item a picker shows of the media of m, a GIF or a
// sticker of a message.
func PickerItemOf(m Message) PickerItem {
	item := PickerItem{Media: Message{Kind: m.Kind, Media: m.Media}}
	if m.Media != nil {
		item.ID, item.Emoji = m.Media.ID, m.Media.Emoji
	}
	return item
}

// WithoutItem is items without the one of id, items itself when none is.
func WithoutItem(items []PickerItem, id string) []PickerItem {
	for i, item := range items {
		if item.ID == id {
			out := make([]PickerItem, 0, len(items)-1)
			out = append(out, items[:i]...)
			return append(out, WithoutItem(items[i+1:], id)...)
		}
	}
	return items
}
