package model

import (
	"context"
	"time"
)

// SendKind identifies independently restricted Telegram composer actions.
type SendKind uint32

const (
	SendText SendKind = 1 << iota
	SendPhoto
	SendVideo
	SendMusic
	SendFile
	SendVoice
	SendRoundVideo
	SendSticker
	SendGIF
	SendInline
	SendPoll
	SendGame
	SendLinkPreview
)
const SendAll = SendText | SendPhoto | SendVideo | SendMusic | SendFile | SendVoice | SendRoundVideo | SendSticker | SendGIF | SendInline | SendPoll | SendGame | SendLinkPreview
const SendAttachments = SendPhoto | SendVideo | SendMusic | SendFile | SendGIF

// SendPermissions keeps default and personal bans separate, for explanations.
// Unavailable also covers unknown peers and old caches without rights.
type SendPermissions struct {
	Unavailable, Broadcast, Gigagroup bool
	Default, Personal                 SendKind
	Until                             int64
	DiscussionID                      int64
	// DirectMessagesID is the chat of a channel's direct messages, 0 when
	// the channel takes none: see DirectMessagesSource.
	DirectMessagesID int64
	// BoostsToLift is how many boosts more would lift Default, 0 when none
	// would.
	BoostsToLift int
	// Slow mode limits immediate delivery, not writing, editing or scheduling.
	SlowModePending bool
	SlowModeSeconds int
	SlowModeUntil   time.Time
}

// LiftedByBoosts tells whether boosts would let the account send k.
func (p SendPermissions) LiftedByBoosts(k SendKind) bool {
	return p.BoostsToLift > 0 && !p.Unavailable && p.Default&k != 0 && p.Personal&k == 0
}

func (p SendPermissions) Allows(k SendKind) bool {
	return !p.Unavailable && (p.Default|p.Personal)&k == 0
}
func (p SendPermissions) Any(k SendKind) bool {
	return !p.Unavailable && k & ^(p.Default|p.Personal) != 0
}
func (p SendPermissions) Expiry(k SendKind) time.Time {
	if p.Default&k != 0 || p.Personal&k == 0 || p.Until <= 0 || p.Until == 2147483647 {
		return time.Time{}
	}
	return time.Unix(p.Until, 0)
}
func (k SendKind) Key() string {
	switch k {
	case SendPhoto:
		return "photos"
	case SendVideo:
		return "videos"
	case SendMusic:
		return "music"
	case SendFile:
		return "files"
	case SendVoice:
		return "voice_messages"
	case SendRoundVideo:
		return "video_messages"
	case SendSticker:
		return "stickers"
	case SendGIF:
		return "gifs"
	case SendInline:
		return "inline"
	case SendPoll:
		return "polls"
	default:
		return "message"
	}
}

type SendRestriction struct {
	Kind        SendKind
	Permissions SendPermissions
}

func (e *SendRestriction) Error() string {
	return "sending " + e.Kind.Key() + " is not allowed in this chat"
}
func (p SendPermissions) Check(k SendKind) error {
	if p.Allows(k) {
		return nil
	}
	return &SendRestriction{Kind: k, Permissions: p}
}
func PickerSendKind(tab PickerTab) SendKind {
	switch tab {
	case PickerStickers:
		return SendSticker
	case PickerGIF:
		return SendGIF
	default:
		return SendText
	}
}
func ItemSendKind(item PickerItem) SendKind {
	if item.Media.Kind == MessageGIF || item.Inline != nil {
		return SendGIF
	}
	return SendSticker
}

type SendPermissionsSource interface{ SendPermissions(int64) SendPermissions }

// SendPermissionsOf is what the account may send to chat, as far as source
// tells: everything where it does not.
func SendPermissionsOf(source any, chat int64) SendPermissions {
	if source, ok := source.(SendPermissionsSource); ok {
		return source.SendPermissions(chat)
	}
	if source, ok := source.(RightsSource); ok {
		return SendPermissions{Unavailable: !source.CanSend(chat)}
	}
	return SendPermissions{}
}

// DiscussionSource resolves channelFull.linked_chat_id without joining the group.
// DirectMessagesSource opens a channel's direct messages: a chat of the
// channel's own, where the account writes to the channel's admins and
// reads their answers, as Telegram Desktop's button beside Mute does.
type DirectMessagesSource interface {
	DirectMessages(ctx context.Context, channel int64) (Chat, error)
}

// NotificationSetter mutes and unmutes a chat's notifications, on every
// device of the account; ChatMuted tells whether they are now.
type NotificationSetter interface {
	ChatMuted(chat int64) bool
	SetChatMuted(ctx context.Context, chat int64, muted bool) error
}

type DiscussionSource interface {
	Discussion(context.Context, int64) (Chat, error)
}

// SendPermissionsRefresher refreshes full peer data while a composer is open.
type SendPermissionsRefresher interface {
	RefreshSendPermissions(context.Context, int64) error
}
