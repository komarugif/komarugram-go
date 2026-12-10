// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"bytes"
	"context"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"strconv"
	"strings"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/tgstore"
	"komarugram/internal/messenger/ui"
	"komarugram/internal/notify"
)

// notice shows a notification of a message that came to the account of s.
func (h *accountWindows) notice(s *accountSession, n model.MessageNotice) {
	id := s.accountID()
	if h.notifier == nil || id == "" {
		return
	}
	app := s.app.Load()
	if s.window.Load() == nil {
		app = nil
	}
	chat := n.Chat.ID
	if s.store != nil && n.MessageID > 0 && s.store.IsMessageRead(chat, n.MessageID) {
		return
	}
	g := h.preferences.Global()
	view := viewOf(app, s.locked.Load())
	var avatar image.Image
	if !view.locked && g.Notify.Name && s.store != nil {
		avatar = noticeAvatar(s.store, chat)
		if n.MessageID > 0 && s.store.IsMessageRead(chat, n.MessageID) {
			return
		}
	}
	if note, ok := noticeFor(g, id, view, n, localization.For(g.Language)); ok {
		note.Icon = avatar
		note.Open = func(token string) { h.openChat(id, chat, token) }
		h.notifier.Show(note)
	}
}

// noticeAvatar decodes the peer's cached/available avatar for a desktop
// notification without blocking for long. Stripped thumbnails (10x10) are
// skipped so Windows never shows a blurry upscaled preview.
func noticeAvatar(store *tgstore.Store, chat int64) image.Image {
	msg, ok := store.Avatar(chat)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	if data, err := store.Media(ctx, msg); err == nil && len(data) > 0 {
		if im, _, err := image.Decode(bytes.NewReader(data)); err == nil {
			return im
		}
	}
	return nil
}

// noticeView is what the account's window shows: the chat open while it
// has the focus, and whether it is locked.
type noticeView struct {
	chat            int64
	focused, locked bool
}

// viewOf is what app shows; nil for no window.
func viewOf(app *ui.App, locked bool) noticeView {
	v := noticeView{locked: locked}
	if app != nil {
		v.chat, v.focused = app.Showing()
	}
	return v
}

// showNotice shows the notification of n to account, if the settings ask
// for one; a click opens it.
func showNotice(notifier notify.Notifier, g preferences.Global, account string, view noticeView, n model.MessageNotice, open func(token string)) {
	if note, ok := noticeFor(g, account, view, n, localization.For(g.Language)); ok {
		note.Open = open
		notifier.Show(note)
	}
}

// noticeFor is the notification of n to account, as the settings ask: none
// of a muted chat, nor of the chat the window shows while it has the focus.
func noticeFor(g preferences.Global, account string, view noticeView, n model.MessageNotice, l localization.Catalog) (notify.Notification, bool) {
	p := g.Notify
	switch {
	case !p.Desktop || n.Chat.Muted || !noticeKind(p, n.Chat.Kind),
		!p.AllAccounts && account != g.LastAccountID,
		view.focused && view.chat == n.Chat.ID:
		return notify.Notification{}, false
	}
	title, body := noticeText(n, p, view.locked, l)
	return notify.Notification{
		Title: title, Body: body,
		Sound: p.Sound && !n.Silent,
		Tag:   noticeTag(account, n.Chat.ID),
	}, true
}

// noticeTag names a notification by its account and chat; openNotice reads
// it back.
func noticeTag(account string, chat int64) string {
	return account + "/" + strconv.FormatInt(chat, 10)
}

// openNotice opens the chat of the notification tagged tag, for a
// notification clicked outside the process: on Haiku a click starts the
// messenger again, with -notified, and that start hands the tag over.
func (h *accountWindows) openNotice(tag string) {
	i := strings.LastIndexByte(tag, '/')
	if i < 0 {
		return
	}
	chat, err := strconv.ParseInt(tag[i+1:], 10, 64)
	if err != nil {
		return
	}
	h.openChat(tag[:i], chat, "")
}

func noticeKind(p preferences.Notify, kind model.ChatKind) bool {
	switch kind {
	case model.KindGroup:
		return p.Groups
	case model.KindChannel:
		return p.Channels
	}
	return p.Private
}

// noticeText is what a notification says: as much as the settings let it
// show, and nothing of the message while the window is locked.
func noticeText(n model.MessageNotice, p preferences.Notify, locked bool, l localization.Catalog) (title, body string) {
	if locked || !p.Name {
		return l.T("app.title"), l.T("notify.new_message")
	}
	title = l.ChatTitle(n.Chat)
	if !p.Text {
		return title, l.T("notify.new_message")
	}
	sender, text := l.Preview(n.Message, title, n.Chat.Kind == model.KindChannel)
	if sender != "" {
		return title, sender + ": " + text
	}
	return title, text
}

// openChat brings the account's window, opened again if it was closed, and
// opens chat in it.
func (h *accountWindows) openChat(id string, chat int64, token string) {
	h.mu.Lock()
	window, session := h.windows[id], h.sessions[id]
	h.mu.Unlock()
	if session == nil {
		return
	}
	if app := session.app.Load(); app != nil && window != nil {
		app.OpenChat(chat)
		h.remember(id)
		window.Activate(token)
		return
	}
	session.openChat.Store(chat)
	h.Open(id)
}
