// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"

	"komarugram/internal/messenger/model"
)

// A window too narrow for the chat list and a page side by side shows one of
// them over its whole width, as Telegram Desktop's OneColumn does: the chat
// while one is open, the list otherwise. There is no other state to keep:
// going back to the list leaves the chat, and a window made wide again shows
// both columns as they are.

// fitsOneColumn reports whether a window of width has room for one column
// only. It has none for the sidebar then either.
func fitsOneColumn(width unit.Dp) bool {
	return width < listMinWidth+pageMinWidth
}

// clickedAway is c.Clicked for a control that its click may take off the
// screen. A finger lifted leaves the control in the same frame, which the
// control hears of when it is laid out: not laid out, it would look hovered
// when it is back.
func clickedAway(gtx layout.Context, c interface{ Clicked(layout.Context) bool }) bool {
	clicked := false
	for c.Clicked(gtx) {
		clicked = true
	}
	return clicked
}

// chatOpen reports whether the page is a chat's, or of the comments or the
// topic open over it.
func (a *App) chatOpen() bool {
	if !a.section.showsChats() {
		return false
	}
	if a.thread != nil && !a.thread.news {
		return true
	}
	_, ok := a.selectedChat()
	return ok
}

// leaveChat goes from the open chat to the list of chats. The chat keeps its
// draft and its place in the history, as when another one is opened.
func (a *App) leaveChat() {
	a.cancelRecordings()
	if a.info != nil && a.info.visible {
		a.info.Close()
	}
	if a.thread != nil && !a.thread.news {
		a.closeComments()
	}
	if a.history != nil {
		// No longer on screen, the chat need not be polled.
		if w, ok := a.history.source.(model.ChatWatcher); ok {
			w.WatchChat(a.history, 0)
		}
	}
	a.selected, a.found, a.returns = 0, model.Chat{}, nil
	if a.section.kind == sectionSaved {
		// The section is the chat: it would open it again.
		a.section = section{kind: sectionAll}
	}
	a.window.Invalidate()
}

// updateBackKey takes an Escape, which the browser's Back is too, that
// nothing in the frame asked for: it goes back from the comments, from a chat
// to the one it was opened from, and from the chat to the list. It is called
// at the end of the frame, after all that closes on Escape itself, as a key
// goes to who asks for it first. With two columns there is nowhere to go.
func (a *App) updateBackKey(gtx layout.Context) {
	if !a.oneColumn || !a.chatOpen() || a.viewer != nil && a.viewer.open || a.boxViewer != nil {
		return
	}
	page := a.history
	if a.thread != nil {
		page = a.comments
	}
	back := page != nil && page.escaped
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			back = true
		}
	}
	if !back {
		return
	}
	switch {
	case page != nil && page.selectionCount() > 0:
		page.clearSelection()
	case a.thread != nil:
		a.closeComments()
	default:
		a.goBack()
	}
	a.window.Invalidate()
}
