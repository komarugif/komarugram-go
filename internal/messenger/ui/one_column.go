// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"runtime"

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
	if a.secrets.inChat() {
		return true
	}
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
	if a.secrets.inChat() {
		a.secrets.leave()
		return
	}
	a.leaveCloudChat()
}

func (a *App) leaveCloudChat() {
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

// systemBack is whether the system has a Back button or gesture, which comes
// as an Escape: it goes back in a wide window too then, a tablet's.
var systemBack = runtime.GOOS == "android"

// systemBackPressed takes the system's Back in a frame, for a screen that
// is not a page of the chats. It is asked after all that closes on Escape.
func systemBackPressed(gtx layout.Context) bool {
	if !systemBack {
		return false
	}
	pressed := false
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			return pressed
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			pressed = true
		}
	}
}

// updateBackKey takes an Escape, which the browser's and Android's Back is
// too, that nothing in the frame asked for: it goes back from the comments,
// from a chat to the one it was opened from, from the chat to the list, and
// from another section to the chats. It is called at the end of the frame,
// after all that closes on Escape itself, as a key goes to who asks for it
// first. On the list of all chats it asks for none, and Android's Back leaves
// the client. With two columns there is nowhere to go, but by systemBack and
// from the history of a message's edits, which closes as a dialog does.
func (a *App) updateBackKey(gtx layout.Context) {
	edits := a.editsOver()
	if !a.oneColumn && !systemBack && edits == nil || a.viewer != nil && a.viewer.open || a.boxViewer != nil {
		return
	}
	chat := a.chatOpen()
	if !chat && a.section == (section{kind: sectionAll}) {
		return
	}
	var page *chatPage
	if chat {
		page = a.history
		if a.thread != nil {
			page = a.comments
		}
	}
	if edits != nil {
		page = edits.top()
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
	case edits != nil:
		edits.closeEdits()
	case !chat:
		a.leaveSection(gtx)
	case a.thread != nil:
		a.closeComments()
	default:
		a.goBack()
	}
	a.window.Invalidate()
}

// leaveSection goes a step back in a section with no chat open: within the
// settings and the feed first, then to all chats.
func (a *App) leaveSection(gtx layout.Context) {
	switch {
	case a.section.kind == sectionSearch:
		a.closeSearch()
	case a.section.kind == sectionSettings && a.settings.section != settingsMain:
		a.settings.goBack(gtx)
	case a.section.kind == sectionNews && a.news.searching:
		a.news.leaveSearch()
	case a.section.kind == sectionNews && a.news.panelOpen:
		a.news.panelOpen = false
	default:
		a.openSection(gtx, section{kind: sectionAll})
	}
}
