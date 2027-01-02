// SPDX-License-Identifier: Unlicense OR MIT

// Package secretview is what the clients with windows and in a terminal share of
// showing secret chats: what they ask of a store, and a conversation in the
// terms an ordinary chat is drawn in. What it makes stays in memory: nothing of
// a secret chat goes to the history cache, to a search or to the cloud's lists.
package secretview

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
	"komarugram/internal/messenger/security"
)

// Store is a store with secret chats. It deliberately has no cloud send, search
// or draft methods.
type Store interface {
	SecretHasInbox() bool
	SecretStatus() (available, online bool, revision uint64)
	SecretPeerName(int64) string
	SecretAction(context.Context, secretchat.Action, int64, int64) ([]secretchat.Chat, error)
	SecretMessages(context.Context, int64, secretchat.Operation) ([]secretchat.Message, error)
}

// MediaStore is a Store with the files of secret chats, and what may be picked
// to send there.
type MediaStore interface {
	SecretFiles(context.Context, int64, model.OutgoingMessage) ([]secretchat.Message, error)
	SecretMedia(context.Context, model.Message) ([]byte, error)
	SecretPicker(context.Context, model.PickerTab) (model.PickerPage, error)
}

// Timers are the lifetimes of messages to choose from, in seconds, 0 for none.
var Timers = [...]int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 30, 60, 3600, 86400, 604800}

// Duration names a lifetime.
func Duration(l localization.Catalog, seconds int) string {
	switch seconds {
	case 0:
		return l.T("secret_chat.off")
	case 1:
		return l.T("secret_chat.t1")
	case 60:
		return l.T("secret_chat.minute")
	case 3600:
		return l.T("secret_chat.hour")
	case 86400:
		return l.T("secret_chat.day")
	case 604800:
		return l.T("secret_chat.week")
	}
	return l.Count("duration.seconds", seconds, nil)
}

// MediaDuration names the lifetime of an attachment, model.ViewOnce too.
func MediaDuration(l localization.Catalog, seconds int) string {
	if seconds == model.ViewOnce {
		return l.T("files.timer_once")
	}
	return Duration(l, seconds)
}

// Title is the name of the row of a secret chat: whom it is with.
func Title(l localization.Catalog, c model.Chat) string {
	if c.Title != "" {
		return c.Title
	}
	if c.SecretPeer != 0 {
		return l.Format("secret_chat.user", map[string]string{"id": strconv.FormatInt(c.SecretPeer, 10)})
	}
	return l.T("secret_chat.title")
}

// Status tells how far the exchange of keys with the other side got.
func Status(l localization.Catalog, c secretchat.Chat) string {
	if c.Unsupported {
		return l.T("secret_chat.unsupported")
	}
	if c.State == secretchat.Established && !c.Ready {
		return l.T("secret_chat.negotiating")
	}
	if c.State == "" {
		return l.T("secret_chat.title")
	}
	return l.T("secret_chat." + string(c.State))
}

// Dialog is the row of c among the chats, its ID 0 for one that cannot have any.
func Dialog(store Store, c secretchat.Chat) model.Chat {
	d := model.Chat{ID: model.SecretDialogID(c.ID), Pinned: c.Pinned, Kind: model.KindSecret, SecretPeer: c.Peer, Title: store.SecretPeerName(c.Peer), Unread: c.Unread}
	if c.LastDate > 0 {
		d.LastTime = time.Unix(c.LastDate, 0)
	}
	return d
}

// Order is that of the rows: the pinned ones first, then the latest.
func Order(a, b model.Chat) int {
	if a.Pinned != b.Pinned {
		if a.Pinned {
			return -1
		}
		return 1
	}
	return b.SortTime().Compare(a.SortTime())
}

// AllClosed reports whether none of chats needs the protected storage any more.
func AllClosed(chats []secretchat.Chat) bool {
	return !slices.ContainsFunc(chats, func(c secretchat.Chat) bool { return c.State != secretchat.Closed || c.Kept })
}

// Conversation is what messages of a secret chat are drawn by.
type Conversation struct {
	// Chat is its state, and Dialog the ID of its row.
	Chat   secretchat.Chat
	Dialog int64
	// Visible reports whether a message, by its local ID, is there still: a
	// reply to another shows nothing of it.
	Visible func(local int) bool
	// Online is whether what waits goes on by itself.
	Online   bool
	Now      time.Time
	Revision uint64
	Catalog  localization.Catalog
}

// Counting reports whether the picture of v, or its recording, counts down, and
// not the line of the message.
func Counting(v secretchat.Message) bool { return v.Expires > 0 && v.TimedMedia() }

// Message is v as one of an ordinary chat.
func (c Conversation) Message(v secretchat.Message) model.Message {
	l := c.Catalog
	m := model.Message{Key: model.MessageKey{ChatID: c.Dialog, MessageID: model.MessageID(v.LocalID)}, Outgoing: v.Outgoing, NoForwards: true, Kind: model.MessageText, Text: v.Text, Date: time.Unix(int64(v.Date), 0), ContentRevision: c.Revision}
	if c.Visible(v.ReplyTo) {
		m.ReplyToMessageID = model.MessageID(v.ReplyTo)
	}
	if !v.Outgoing {
		m.SenderID = c.Chat.Peer
	}
	if v.UnsupportedMedia {
		m.Text = l.T("secret_chat.media")
		if v.Text != "" {
			m.Text += "\n\n" + v.Text
		}
	} else if v.Outgoing || v.Read || v.TTL == 0 {
		m.Entities = v.Entities
		// Telegram may send a plain URL without an explicit URL entity.
		// Recognising one is local and never starts a preview request.
		if len(m.Entities) == 0 && strings.Contains(m.Text, ".") {
			for _, e := range model.PlainEntities(m.Text) {
				if e.Kind == model.EntityURL {
					m.Entities = append(m.Entities, e)
				}
			}
		}
	}
	if !v.Outgoing && !v.Read && v.TTL > 0 {
		m.Text = l.T("secret_chat.hidden")
	} else if a := v.Attachment; a != nil {
		m.Kind, m.Media, m.Contact, m.Place, m.GroupedID = a.Kind, a.Media, a.Contact, a.Place, a.Group
		// Keep short-lived media covered in history, even after viewing.
		m.MediaSpoiler = v.TimedMedia()
		if a.WebPage != nil {
			m.WebPage = a.WebPage
			m.Kind = model.MessageText
		}
		if a.Screenshot {
			m.Kind, m.Text = model.MessageService, l.T("secret_chat.screenshot")
		}
	}
	if v.Timer != nil {
		m.Kind = model.MessageService
		m.Service = &model.ServiceAction{Kind: model.ServiceTTL, Count: int64(*v.Timer)}
	}
	if v.Outgoing && v.Date == 0 {
		m.Date = c.Now
		m.Sending = true
		// It waits, unless the chat is closed or its sending has stopped.
		// Without a connection it goes on by itself.
		if c.Chat.Kept || c.Chat.Stuck && c.Online {
			m.SendError = l.T("secret_chat.not_sent")
		}
	}
	if v.Delivered && v.Outgoing && !v.Read {
		m.LocalStatus = l.T("secret_chat.delivered")
	}
	if Counting(v) {
		// Its picture, or its recording's time, counts down.
	} else if v.Expires > 0 {
		m.ExpiresAt, m.LifeTime = time.Unix(v.Expires, 0), v.TTL
	} else if v.TTL > 0 {
		if m.LocalStatus != "" {
			m.LocalStatus += " · "
		}
		m.LocalStatus += Duration(l, v.TTL)
	}
	return m
}

// PickerPage is the page req asks for: what a secret chat may be sent, searched
// here and not by Telegram, which learns nothing of what is looked for.
func PickerPage(ctx context.Context, store Store, req model.PickerRequest) (model.PickerPage, error) {
	files, ok := store.(MediaStore)
	if !ok {
		return model.PickerPage{}, nil
	}
	page, err := files.SecretPicker(ctx, req.Tab)
	if err != nil {
		return model.PickerPage{}, err
	}
	page.Next, page.Stale = "", false
	if q := strings.ToLower(strings.TrimSpace(req.Query)); q != "" {
		var found []model.PickerItem
		match := func(title string, items []model.PickerItem) {
			for _, item := range items {
				if strings.Contains(strings.ToLower(title+" "+item.Emoji+" "+item.Keywords), q) {
					found = append(found, item)
				}
			}
		}
		match("", page.Items)
		for _, pack := range page.Packs {
			match(pack.Title, pack.Items)
		}
		page.Items = found
	}
	return page, nil
}

// SendKinds are what goes to a secret chat.
const SendKinds = model.SendText | model.SendAttachments | model.SendVoice | model.SendRoundVideo | model.SendSticker

// Permissions are what may be sent to a secret chat, ready for it or not.
func Permissions(ready bool) model.SendPermissions {
	return model.SendPermissions{Unavailable: !ready, Default: model.SendAll &^ SendKinds}
}

// Send commits m to the outbox of the secret chat id, which sends it once there
// is a connection: once it returns no error the message is never to be sent
// again. hides reports whether a custom emoji shows as the ordinary one; nil for
// none.
func Send(ctx context.Context, store Store, id int64, m model.OutgoingMessage, hides func(document int64) bool) error {
	if model.SecretChatID(id) == 0 || m.InlineChoice() != nil || m.Story != nil || len(m.Tasks) != 0 {
		return secretchat.ErrOperation
	}
	if !m.Schedule.IsZero() {
		// Nothing of a secret chat is left with Telegram for later.
		return secretchat.ErrOperation
	}
	if enabled, _, _ := store.SecretStatus(); !enabled || !store.SecretHasInbox() {
		return secretchat.ErrOperation
	}
	// A paid emoji of an account without Premium goes as the field shows it:
	// Telegram, which sees nothing here, would not refuse it.
	m.Entities = slices.DeleteFunc(slices.Clone(m.Entities), func(e model.Entity) bool {
		return e.Kind == model.EntityEmoji && hides != nil && hides(e.DocumentID)
	})
	// What was sent goes though the user leaves the chat, or the window
	// locks: the page's composer ends with the page.
	ctx = context.WithoutCancel(ctx)
	var messages []secretchat.Message
	var err error
	if m.Path != "" || m.Files != nil || m.Item != nil {
		files, ok := store.(MediaStore)
		if !ok {
			return secretchat.ErrUnsupported
		}
		messages, err = files.SecretFiles(ctx, id, m)
	} else {
		if strings.TrimSpace(m.Text) == "" || m.Voice != nil || m.Round != nil {
			return secretchat.ErrOperation
		}
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		messages, err = store.SecretMessages(ctx, id, secretchat.Operation{Kind: secretchat.SendText, WebPage: m.WebPage, Silent: m.Silent, Text: m.Text, Entities: m.Entities, ReplyTo: int(m.ReplyTo)})
	}
	// After local commit the outbox owns the message. Retry its stored
	// packet via the message menu, never submit the same text a second time.
	if len(messages) == 0 {
		return err
	}
	return nil
}

// MediaStream opens the file of m, decrypted as it is read.
func MediaStream(ctx context.Context, store Store, m model.Message) (io.ReaderAt, int64, func(), error) {
	if m.Media == nil {
		return nil, 0, nil, secretchat.ErrOperation
	}
	if s, ok := store.(interface {
		SecretStream(context.Context, model.Message) (io.ReaderAt, int64, func(), error)
	}); ok && m.Media.Size > secretchat.PartSize && m.Kind != model.MessageSticker {
		return s.SecretStream(ctx, m)
	}
	files, ok := store.(MediaStore)
	if !ok {
		return nil, 0, nil, secretchat.ErrUnsupported
	}
	b, err := files.SecretMedia(ctx, m)
	if err != nil {
		return nil, 0, nil, err
	}
	return bytes.NewReader(b), int64(len(b)), func() { clear(b) }, nil
}

// Problem names what went wrong, by the end of its key under "secret_chat.".
func Problem(err error) string {
	switch {
	case errors.Is(err, secretchat.ErrRequestsDisabled):
		return "disabled"
	case errors.Is(err, secretchat.ErrUnsupported):
		return "unsupported"
	case errors.Is(err, secretchat.ErrNotReady):
		return "negotiating"
	case errors.Is(err, security.ErrNotProtected):
		return "protect"
	}
	return "failed"
}
