// SPDX-License-Identifier: Unlicense OR MIT

package model

import "context"

// ForwardOptions control the schedule, attribution and captions of forwarded messages.
type ForwardOptions struct {
	Schedule     Schedule `json:",omitzero"`
	Silent       bool     `json:",omitempty"`
	DropAuthor   bool
	DropCaptions bool // Only valid with DropAuthor.
	// DropAlbumCaptions identifies the forwarded members of partial albums
	// whose captions must be removed. Telegram also drops their attribution.
	DropAlbumCaptions map[MessageID]bool `json:",omitempty"`
	// Paced marks one of several forwards sent together: see
	// OutgoingMessage.Paced.
	Paced bool `json:",omitempty"`
}

// ForwardChatsMost is how many chats one forward may go to. Telegram names
// no limit for accounts, only that it answers too many requests with a wait
// (FLOOD_WAIT) and what looks like spam with a restriction (PEER_FLOOD): this
// is what a person may pick by hand, not a mailing.
const ForwardChatsMost = 20

// Drops tells what the forward of message id leaves out.
func (o ForwardOptions) Drops(id MessageID) (author, captions bool) {
	forced := o.DropAlbumCaptions[id]
	return o.DropAuthor || forced, o.DropAuthor && o.DropCaptions || forced
}

// ForwardSource is the chat a message is forwarded from.
type ForwardSource struct {
	Chat int64
	Name string
	// Saved is set for Saved Messages.
	Saved bool
}

// Forwarded is what m says once it is forwarded with o from the chat from:
// what others did with it, and what it replied to, stay behind. It keeps the
// key of m, which its media are asked for with.
//
// What the account wrote in its Saved Messages comes as written by it, with
// no mark of a forward; what was forwarded there keeps whom it is from. A
// story tells itself whose it is. So it is in Telegram Desktop
// (HistoryItem::computeDropForwardedInfo).
func (m Message) Forwarded(from ForwardSource, o ForwardOptions) Message {
	f := Message{Key: m.Key, Date: m.Date, Kind: m.Kind, Text: m.Text, Entities: m.Entities, Rich: m.Rich, Media: m.Media, MediaSpoiler: m.MediaSpoiler,
		WebPage: m.WebPage, Place: m.Place, Contact: m.Contact, Poll: m.Poll, Todo: m.Todo, StoryOf: m.StoryOf, GroupedID: m.GroupedID, ViaBotID: m.ViaBotID, ViaBot: m.ViaBot}
	dropAuthor, dropCaptions := o.Drops(m.Key.MessageID)
	forward := !m.ForwardDate.IsZero() || m.ForwardFromID != 0 || m.ForwardName != ""
	dropAuthor = dropAuthor || from.Saved && !forward || m.StoryOf != nil
	if dropCaptions && m.Media != nil {
		f.Text, f.Entities = "", nil
	}
	if !dropAuthor {
		f.ForwardFromID, f.ForwardName, f.ForwardPostID = m.ForwardFromID, m.ForwardName, m.ForwardPostID
		if f.ForwardFromID == 0 && f.ForwardName == "" {
			f.ForwardFromID, f.ForwardName = m.SenderID, m.SenderName
		}
		if f.ForwardFromID == 0 && f.ForwardName == "" {
			f.ForwardFromID, f.ForwardName = from.Chat, from.Name
		}
		// What tells a forward: when the message was first sent.
		f.ForwardDate = m.ForwardDate
		if f.ForwardDate.IsZero() {
			f.ForwardDate = m.Date
		}
	}
	return f
}

// MessageForwarderWithOptions supports Telegram's forwarding options.
type MessageForwarderWithOptions interface {
	ForwardMessagesWithOptions(ctx context.Context, from int64, ids []MessageID, to int64, options ForwardOptions) error
}

// MessageRights are what may be done with every one of some messages, as
// Telegram Desktop decides for the buttons over a selection.
type MessageRights struct {
	// Forward: none is a service message, and neither the chat nor a
	// message protects its content.
	Forward bool
	// Save: neither the chat nor a message protects its content, so it may
	// be saved, as by a snapshot.
	Save bool
	// Delete: the account may delete each of them, at least for itself.
	Delete bool
	// Revoke: each can be deleted for everyone as well. In channels and
	// supergroups deleting is always for everyone.
	Revoke bool
	// Everyone is set when a chat only deletes for everyone, as channels and
	// supergroups do.
	Everyone bool
}

// RightsSource is a Store that knows what the account may do in its chats.
type RightsSource interface {
	// MessageRights tells what may be done with msgs, messages of chat.
	MessageRights(chat int64, msgs []Message) MessageRights
	// CanSend reports whether the account can send messages to chat, such
	// as forwarded ones.
	CanSend(chat int64) bool
}

// MessageLinker is a Store that knows the t.me links of messages.
type MessageLinker interface {
	// MessageLink is the link of message id of chat, a channel or a
	// supergroup, as Telegram Desktop copies it. public is false for a
	// link that opens only for the chat's members; ok is false when the
	// chat has no links.
	MessageLink(chat int64, id MessageID) (link string, public, ok bool)
}

// MessageForwarder is a Store that forwards messages.
type MessageForwarder interface {
	// ForwardMessages forwards the messages ids of chat from to chat to, in
	// their order.
	ForwardMessages(ctx context.Context, from int64, ids []MessageID, to int64) error
}
