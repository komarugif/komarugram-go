// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"gio-mw/widget/button"

	"gioui.org/layout"

	"komarugram/internal/messenger/model"
)

// chatReturn is a step of the way back through chats: chat was opened
// from from, as the chat of a sender whose avatar was clicked from their
// group, a channel's discussion from the channel, or the chat of a link,
// a mention or the audio bar; thread, when set, is
// the comments or the forum's topic open over from, which the way back
// opens again.
type chatReturn struct {
	news   bool
	from   model.Chat
	chat   int64
	thread *commentsView
}

// returnsMax is how many steps back the way keeps.
const returnsMax = 32

// openReturning opens chat from from, or from thread over it, with a back
// button in its header that goes back there; the way back goes on from
// from, when it was opened so too. From thread, chat may be from itself,
// as the channel of the comments: they close over it.
func (a *App) openReturning(chat, from model.Chat, thread *commentsView) {
	a.openReturningAt(chat, from, thread, 0)
}

// openReturningAt is openReturning with chat open at message, 0 for where
// it would open: a channel's post a message was forwarded from.
func (a *App) openReturningAt(chat, from model.Chat, thread *commentsView, message model.MessageID) {
	a.openPickReturning(chatPick{ID: chat.ID, Chat: &chat, Message: message}, from, thread)
}

// openFromHere opens pick with a way back to the chat open, and to the
// comments or topic open over it, as openReturning does: what a link, a
// mention or the audio bar opens. With no chat open it only opens pick.
func (a *App) openFromHere(pick chatPick) {
	from, ok := a.selectedChat()
	if !ok {
		if a.thread != nil && !a.thread.news {
			a.closeComments()
		}
		a.open(pick)
		return
	}
	a.openPickReturning(pick, from, a.thread)
}

// openPickReturning is openReturningAt with the chat to open as pick.
func (a *App) openPickReturning(pick chatPick, from model.Chat, thread *commentsView) {
	if thread != nil && thread.news {
		thread = nil
	}
	if n := len(a.returns); n > 0 && a.returns[n-1].chat != from.ID {
		a.returns = nil
	}
	a.open(pick)
	if thread != nil && a.thread == thread {
		a.closeComments()
	}
	if pick.ID == from.ID && thread == nil {
		return
	}
	if len(a.returns) == returnsMax {
		a.returns = append(a.returns[:0], a.returns[1:]...)
	}
	a.returns = append(a.returns, chatReturn{from: from, chat: pick.ID, thread: thread})
	a.window.Invalidate()
}

// returnButton is the back button of the open chat's header, nil when it
// was not opened from another and the list of chats is beside it.
func (a *App) returnButton() *button.Button {
	if len(a.returns) == 0 && !a.oneColumn {
		return nil
	}
	if a.returnBack == nil {
		a.returnBack = button.Text()
	}
	return a.returnBack
}

// updateReturn goes back a step when the header's back button is clicked,
// and forgets the way back once a chat off it is open.
func (a *App) updateReturn(gtx layout.Context) {
	if n := len(a.returns); n > 0 && a.selected != a.returns[n-1].chat {
		a.returns = nil
	}
	if back := a.returnButton(); back != nil && clickedAway(gtx, back) {
		a.goBack()
	}
}

// goBack goes back a step, to the chat the open one was opened from, where
// it was left: its history keeps its place as when another chat is opened.
// In one column a chat that was not opened from another goes to the list.
func (a *App) goBack() {
	n := len(a.returns)
	if n == 0 {
		if (a.oneColumn || systemBack) && a.chatOpen() {
			a.leaveChat()
		}
		return
	}
	r := a.returns[n-1]
	a.returns = a.returns[:n-1]
	if a.info != nil && a.info.visible {
		a.info.Close()
	}
	if r.news {
		if a.thread != nil && !a.thread.news {
			a.closeComments()
		}
		a.section = section{kind: sectionNews}
		return
	}
	a.open(chatPick{ID: r.from.ID, Chat: &r.from})
	if r.thread != nil && a.comments != nil {
		a.thread = r.thread
	}
}
