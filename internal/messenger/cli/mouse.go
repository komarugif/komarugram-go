// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"image"
	"slices"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"komarugram/internal/messenger/model"
	"komarugram/internal/terminal"
)

// wheelRows is how many rows of a history a notch of the wheel scrolls, and
// wheelChats how many chats of the list.
const (
	wheelRows  = 3
	wheelChats = 2
)

// MouseHandler implements tview.Primitive. What is under the pointer takes
// the action by the client's own state, as it does the keys (App.key), and
// the focus follows.
func (v *view) MouseHandler() func(tview.MouseAction, *tcell.EventMouse, func(tview.Primitive)) (bool, tview.Primitive) {
	return func(action tview.MouseAction, event *tcell.EventMouse, _ func(tview.Primitive)) (bool, tview.Primitive) {
		consumed := v.a.mouse(action, event)
		if consumed {
			v.a.setFocus()
		}
		return consumed, nil
	}
}

// mouse takes an action, and reports whether there is something to draw for
// it.
func (a *App) mouse(action tview.MouseAction, event *tcell.EventMouse) bool {
	x, y := event.Position()
	if a.drag(action, event) {
		return true
	}
	click, wheel := false, 0
	switch action {
	case tview.MouseLeftClick, tview.MouseLeftDoubleClick:
		// The second click of two that are close is told in place of a
		// click.
		click = true
		a.toast = ""
	case tview.MouseScrollUp:
		wheel = -1
	case tview.MouseScrollDown:
		wheel = 1
	default:
		return false
	}
	if click && a.picker.docked && !a.pickerView.has(x, y) {
		// What is beside it takes the keys.
		a.picker.keys = false
	}
	switch {
	case click && a.problems.InRect(x, y):
		a.retry()
	case a.panel != nil:
		a.panelView.mouse(x, y, click, wheel)
	case a.help:
		if click {
			a.help = false
			return true
		}
		a.helpPage.MouseHandler()(action, event, func(tview.Primitive) {})
	case a.screen == screenSettings:
		a.settings.mouse(x, y, click, wheel)
	case a.screen == screenAccounts:
		a.accounts.mouse(x, y, click, wheel)
	case a.session == nil:
		return false
	case a.dialog != nil:
		a.asked.mouse(x, y, click, wheel)
	case a.set != nil:
		a.stickerSet.mouse(x, y, click, wheel)
	case a.picker.open && a.pickerView.has(x, y):
		a.pickerView.mouse(x, y, click, wheel)
	case a.picker.open && !a.picker.docked:
		if click {
			a.closePicker()
		}
	case a.shown != nil:
		a.picture.mouse(x, y, click, wheel)
	case a.onScreen(a.listed) && a.listed.InRect(x, y):
		a.listMouse(x, y, click, wheel)
	case a.chat != nil && a.onScreen(a.opened) && a.opened.InRect(x, y):
		a.chatMouse(x, y, click, wheel)
	default:
		return false
	}
	return true
}

// onScreen reports whether part of the chats' section is laid out: in a
// narrow terminal one of them is, and the other keeps its old place.
func (a *App) onScreen(part *tview.Flex) bool {
	n := a.arranged
	return !n.narrow || (part == a.opened) == n.inChat
}

// drag gives the field the button pressed in it, and what follows until it is
// let go: the cursor, and the text selected.
func (a *App) drag(action tview.MouseAction, event *tcell.EventMouse) bool {
	x, y := event.Position()
	none := func(tview.Primitive) {}
	if a.dragged == nil {
		if a.session == nil || a.chat == nil || a.panel != nil || a.help || a.screen != screenChats || a.shown != nil || a.set != nil || a.dialog != nil || !a.onScreen(a.opened) || a.arranged.composer == nil {
			return false
		}
		field := a.composer()
		if !field.InRect(x, y) {
			return false
		}
		switch action {
		case tview.MouseLeftDown:
			a.inChat, a.dragged = true, field
			a.attachedTo().keys = false
			if a.picker.keys = false; !a.picker.docked {
				a.closePicker()
			}
			a.chat.selected = 0
		case tview.MouseLeftClick:
			return true
		case tview.MouseLeftDoubleClick:
		default:
			return false
		}
		field.MouseHandler()(action, event, none)
		return true
	}
	// Outside the field the pointer is at its nearest cell.
	fx, fy, fw, fh := a.dragged.GetInnerRect()
	at := tcell.NewEventMouse(min(max(x, fx), fx+fw-1), min(max(y, fy), fy+fh-1), event.Buttons(), event.Modifiers())
	switch action {
	case tview.MouseMove, tview.MouseLeftUp:
		a.dragged.MouseHandler()(action, at, none)
	}
	if action == tview.MouseLeftUp {
		a.dragged = nil
	}
	return true
}

// listMouse takes a click on a folder, on the search or on a chat, and the
// wheel, which scrolls the list and leaves the choice where it is.
func (a *App) listMouse(x, y int, click bool, wheel int) {
	a.refreshList(a.catalog())
	s := &a.list
	if wheel != 0 {
		s.top, s.scrolled = s.top+wheel*wheelChats, true
		return
	}
	left, top, _, _ := a.listed.GetRect()
	if y == top {
		if a.arranged.searching {
			s.searching, a.inChat = true, false
			return
		}
		at := left
		for i := range s.tabs {
			tab := (s.tab + i) % len(s.tabs)
			if at += terminal.Width(s.tabs[tab].title) + 2; x < at {
				a.inChat = false
				a.turnTo(tab)
				return
			}
		}
		return
	}
	if i := s.top + (y-top-1)/listRow; i < len(s.chats) {
		s.index, s.searching = i, false
		s.selected, s.message = s.chats[i].ID, s.chats[i].message
		a.openEntry(s.chats[i])
	}
}

// chatMouse takes a click on the open chat and the wheel over it.
func (a *App) chatMouse(x, y int, click bool, wheel int) {
	v := a.chat
	if wheel != 0 {
		v.byHand()
		v.scroll(wheel * wheelRows)
		return
	}
	a.inChat = true
	if a.arranged.queued && a.waiting.InRect(x, y) {
		a.openQueue()
		return
	}
	if a.arranged.composer != nil {
		if fx, fy, _, _ := a.files.GetRect(); a.arranged.filesRows > 0 && a.files.InRect(x, y) {
			a.clickFile(x-fx, y-fy)
			return
		}
		a.attachedTo().keys = false
	}
	left, top, _, h := a.history.GetRect()
	switch row := y - top - 1; {
	case row < 0 && a.chat.queue != nil:
		a.closeQueue()
	case row < 0:
		if a.arranged.narrow {
			// The name of the chat, where the list is out of sight.
			a.inChat = false
		}
	case row == h-2:
		if !v.following {
			v.toEnd(a.shownStore())
		}
	case row < h-2:
		a.clickMessage(v, x-left-1, row)
	}
}

// clickMessage takes a click on a row of the history, at a column of its
// text: its media opens, its spoiler is uncovered, and else the message is
// chosen, or no more.
func (a *App) clickMessage(v *chatView, column, row int) {
	seen := v.visible()
	i := slices.IndexFunc(seen, func(s place) bool { return row >= s.start && row < s.start+s.rows })
	if i < 0 {
		v.selected = 0
		return
	}
	s := seen[i]
	m, rows, at := v.messages[s.index], v.block(s.index), row-s.start
	id, onPart := m.Key.MessageID, false
	for _, k := range v.areas[s.index] {
		if image.Pt(column, at).In(k.at) {
			v.pickStop(k.place)
			if m, r, ok := v.chosenReaction(); ok {
				a.react(m, r)
			} else {
				a.openLink(k.url)
			}
			return
		}
	}
	for _, area := range v.media[s.index] {
		if !image.Pt(column, at).In(area.at) {
			continue
		}
		id, onPart = area.part.Key.MessageID, true
		if !a.opens(area.part) {
			break
		}
		if a.hidden(v, area.part) && !isTimed(area.part) {
			from := image.Pt(column, at).Sub(area.picture)
			a.reveal(v, area.part, &from)
			return
		}
		v.pick(id)
		if v.queue != nil {
			a.askScheduled()
			return
		}
		a.openMedia(area.part)
		return
	}
	switch {
	case rows[at].at(column) == string(spoilerMark) && a.uncover(v, m):
	case v.selected == id || !onPart && partOf(m, v.selected) >= 0:
		v.selected = 0
	default:
		v.pick(id)
	}
}

// uncover shows what the words of m have under spoilers, and reports whether
// any of it was covered.
func (a *App) uncover(v *chatView, m model.Message) bool {
	covered := false
	for _, part := range partsOf(m) {
		if id := part.Key.MessageID; !v.revealed[id] && maskSpoilers(part.Text, part.Entities) != part.Text {
			v.revealed[id], covered = true, true
		}
	}
	return covered
}

// hidden reports whether the picture of m is in the history under a spoiler.
func (a *App) hidden(v *chatView, m model.Message) bool {
	return (m.MediaSpoiler && !v.revealed[m.Key.MessageID] || isTimed(m)) && a.Preferences.Global().Terminal.PicturesInHistory
}

// at is the character of l at a column.
func (l line) at(column int) string {
	for _, s := range l {
		w := terminal.Width(s.text)
		if column >= w {
			column -= w
			continue
		}
		for _, r := range s.text {
			if column -= terminal.Width(string(r)); column < 0 {
				return string(r)
			}
		}
	}
	return ""
}

// mouse takes a click on the picture, whose halves are the ways to the ones
// before and after it, or beside it, which closes it; and the wheel.
func (p *pictureView) mouse(x, y int, click bool, wheel int) {
	left, _, w, _ := p.frame.GetRect()
	switch {
	case wheel != 0:
		p.a.stepPicture(wheel)
	case !p.frame.InRect(x, y):
		p.a.closePicture()
	case x < left+w/2:
		p.a.stepPicture(-1)
	default:
		p.a.stepPicture(1)
	}
}
