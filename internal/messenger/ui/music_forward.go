// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"

	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/unit"

	"komarugram/internal/messenger/model"
)

// The music window forwards the song it plays with a picker of its own,
// over itself, as the media viewer does: the main window's picker shows
// only over its page of chats, which may not be the page it is on, and
// the main window need not be open at all. Going to the chat forwarded to
// is the main window's, which opens for it.

// openForward opens the picker of the chat to forward song to.
func (p *musicWindow) openForward(gtx layout.Context, song model.Message) {
	f := &p.forward
	if f.busy || !f.prepare(p.source, song.Key.ChatID, []model.Message{song}) {
		return
	}
	if p.avatars == nil {
		p.avatars = newAvatarImages(p.source, p.invalidate)
	}
	f.folders = nil
	if store, ok := p.store.(interface{ Folders() []model.Folder }); ok {
		f.folders = store.Folders
	}
	// Without the account's player, as in tests, there is no main window
	// to go to the chat in, and the picker offers none.
	f.navigate = nil
	if music := p.music; music != nil {
		f.navigate = func(chat model.Chat) { music.request(&musicAction{chat: &chat}) }
	}
	f.open(gtx)
}

// updateForward takes what a forward brought, and reports whether the
// picker is open, when it takes the window's input.
func (p *musicWindow) updateForward(gtx layout.Context) bool {
	f := &p.forward
	if err, done := f.result(p.l); done && err == nil {
		p.notice.Show(p.l.Format("history.forwarded", map[string]string{"chat": p.l.ChatTitle(f.target)}))
	}
	if !f.modal.Shown() {
		p.closeAvatars()
		return false
	}
	return true
}

// layoutForward draws the picker over the window while it is open, and
// forwards to the chat picked.
func (p *musicWindow) layoutForward(gtx layout.Context) {
	f := &p.forward
	if !f.modal.Shown() {
		return
	}
	var avatar avatarLayout
	if p.avatars != nil {
		defer mediaFrame(gtx, p.avatars.media)()
		animate := wdk.AnimationEnabled(gtx, wdk.AnimationAvatar)
		avatar = func(gtx layout.Context, id int64, kind model.ChatKind, title string, size unit.Dp) layout.Dimensions {
			return p.avatars.layout(gtx, &p.images, animate, id, kind, title, size)
		}
	}
	rights, _ := p.source.(model.RightsSource)
	if c, ok := f.layout(gtx, p.l, f.recipients(gtx, p.forwardChats(), rights, p.l), avatar); ok {
		f.forwardTo(context.Background(), p.source, c, p.invalidate)
	}
}

// forwardChats are the chats a song may be forwarded to: those of the
// account's folders, as the main window's picker has them.
func (p *musicWindow) forwardChats() []model.Chat {
	if store, ok := p.store.(interface{ FolderDialogs() []model.Chat }); ok {
		return store.FolderDialogs()
	}
	if p.store == nil {
		return nil
	}
	return p.store.Chats()
}

// closeAvatars lets go of the avatars the picker drew, once it is closed.
func (p *musicWindow) closeAvatars() {
	if p.avatars != nil {
		p.avatars.media.Close()
		p.avatars = nil
	}
}

// invalidate asks the window for a frame; nothing without one, as in tests.
func (p *musicWindow) invalidate() {
	if p.w != nil {
		p.w.Invalidate()
	}
}
