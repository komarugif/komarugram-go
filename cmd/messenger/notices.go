// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"image"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/secretchat"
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
	showNotice(h.notifier, h.preferences.Global(), id, viewOf(app, s.locked.Load()), n, func() image.Image { return noticeAvatar(chat, s.store.Avatar, s.store.CachedMedia) }, func(token string) { h.openChat(id, chat, token) })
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
		v.locked = locked || app.LockDue(time.Now())
		v.chat, v.focused = app.Showing()
	}
	return v
}

// showNotice shows the notification of n to account, if the settings ask
// for one; a click opens it.
func showNotice(notifier notify.Notifier, g preferences.Global, account string, view noticeView, n model.MessageNotice, avatar func() image.Image, open func(token string)) {
	if note, ok := noticeFor(g, account, view, n, localization.For(g.Language)); ok {
		if n.Chat.Kind != model.KindSecret && runtime.GOOS == "windows" && !view.locked && g.Notify.Name {
			note.Icon = avatar()
		}
		note.Open = open
		notifier.Show(note)
	}
}

// noticeFor is the notification of n to account, as the settings ask: none
// of a muted chat, nor of the chat the window shows while it has the focus.
func noticeFor(g preferences.Global, account string, view noticeView, n model.MessageNotice, l localization.Catalog) (notify.Notification, bool) {
	p := g.Notify
	kind, wanted := noticeKind(p, n.Chat.Kind)
	switch {
	case !p.Desktop || n.Chat.Muted || !wanted,
		!p.AllAccounts && account != g.LastAccountID,
		view.focused && view.chat == n.Chat.ID:
		return notify.Notification{}, false
	}
	title, body := noticeText(n, p, view.locked, l)
	return notify.Notification{
		Title: title, Body: body,
		Sound: p.Sound && !n.Silent,
		Tag:   noticeTag(account, n.Chat.ID),
		Kind:  kind, KindName: l.T("notify." + kind),
	}, true
}

// noticeTag names a notification by its account and chat; readNoticeTag
// reads it back.
func noticeTag(account string, chat int64) string {
	return account + "/" + strconv.FormatInt(chat, 10)
}

func readNoticeTag(tag string) (account string, chat int64, ok bool) {
	i := strings.LastIndexByte(tag, '/')
	if i < 0 {
		return "", 0, false
	}
	chat, err := strconv.ParseInt(tag[i+1:], 10, 64)
	return tag[:i], chat, err == nil
}

// openNotice opens the chat of the notification tagged tag, for a
// notification clicked outside the process: on Haiku a click starts the
// messenger again, with -notified, and that start hands the tag over; on
// Android it may be of a process before this one, and start this one.
func (h *accountWindows) openNotice(tag string) {
	if account, chat, ok := readNoticeTag(tag); ok {
		h.openChat(account, chat, "")
	}
}

// startNotice is the chat of a notification clicked while its account was
// not running, for the account's window to open first.
type startNotice struct {
	account string
	chat    int64
}

// takeNotice is the chat account id is to open first, once; 0 for none.
func (h *accountWindows) takeNotice(id string) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.clicked.account != id {
		return 0
	}
	chat := h.clicked.chat
	h.clicked = startNotice{}
	return chat
}

// keepNotices has the shade open the chats of its notifications, and lose
// those that were read, here or on another device; and keep the client
// running while an account does, if the settings ask for it.
func (h *accountWindows) keepNotices(shade notify.Shade) {
	shade.Opens(h.openNotice)
	h.unread = &unreadCounter{tell: func() {
		shade.Withdraw(h.noticeReader())
		// Again where Android refused before: the window was out of sight.
		h.keepRunning(shade)
	}}
	h.preferences.Subscribe(func() { h.keepRunning(shade) })
}

func (h *accountWindows) keepRunning(shade notify.Shade) {
	h.mu.Lock()
	runs := len(h.sessions) > 0 && !h.quitting
	h.mu.Unlock()
	shade.Keep(standing(h.preferences.Global(), runs))
}

// standing is the notification to keep the client running with, nil for not
// to: without messages to tell of, there is no use in it.
func standing(g preferences.Global, runs bool) *notify.Standing {
	if !runs || !g.Notify.Desktop || !g.Notify.Background {
		return nil
	}
	l := localization.For(g.Language)
	return &notify.Standing{Title: l.T("notify.standing_title"), Text: l.T("notify.standing_text"), KindName: l.T("notify.background_title")}
}

// noticeReader tells whether the notification with a tag is of a chat read
// since, or of an account that is no longer here. It is for one pass over
// the notifications: it reads the chats of an account once.
func (h *accountWindows) noticeReader() func(tag string) bool {
	chats := map[string][]model.Chat{}
	private := map[string]map[int]bool{}
	return func(tag string) bool {
		id, chat, ok := readNoticeTag(tag)
		if !ok {
			return false
		}
		h.mu.Lock()
		gone, session := h.accounts[id] == nil || h.leaving[id], h.sessions[id]
		h.mu.Unlock()
		if gone || session == nil {
			return gone
		}
		if wire := model.SecretChatID(chat); wire != 0 {
			// FolderDialogs deliberately excludes these. Keep only the
			// read flags for this pass, and leave notices up while locked
			// storage is unavailable.
			if private[id] == nil && session.store.SecretHasInbox() {
				rows, err := session.store.SecretAction(session.ctx, secretchat.List, 0, 0)
				if err != nil {
					return false
				}
				private[id] = make(map[int]bool, len(rows))
				for _, c := range rows {
					private[id][c.ID] = c.Unread == 0
				}
			}
			return private[id][wire]
		}
		if chats[id] == nil {
			chats[id] = session.store.FolderDialogs()
		}
		return chatRead(chats[id], chat)
	}
}

// chatRead reports whether chat is one of chats, with nothing unread.
func chatRead(chats []model.Chat, chat int64) bool {
	i := slices.IndexFunc(chats, func(c model.Chat) bool { return c.ID == chat })
	return i >= 0 && chats[i].Unread == 0
}

// noticeKind is the kind of notifications of a chat, a key of texts under
// "notify.", and whether p has them shown.
func noticeKind(p preferences.Notify, kind model.ChatKind) (string, bool) {
	switch kind {
	case model.KindGroup:
		return "groups", p.Groups
	case model.KindChannel:
		return "channels", p.Channels
	}
	return "private", p.Private
}

// noticeText is what a notification says: as much as the settings let it
// show, and nothing of the message while the window is locked.
func noticeText(n model.MessageNotice, p preferences.Notify, locked bool, l localization.Catalog) (title, body string) {
	if n.Chat.Kind == model.KindSecret || locked || !p.Name {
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
		h.mu.Lock()
		h.clicked = startNotice{id, chat}
		// Before any account runs, the first window opens this one.
		running := len(h.sessions) > 0
		h.mu.Unlock()
		if running {
			h.Open(id)
		}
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
