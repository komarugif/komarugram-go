// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"

	"gio-mw/wdk"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// viewerAction is a button of the viewer's bar.
type viewerAction struct {
	click *widget.Clickable
	icon  wdk.IconWidget
	tip   string
	// stays keeps it in the bar of a narrow window.
	stays bool
}

// viewerMore is the menu that holds the buttons a narrow window has no room
// for: the title is read there, and they are a press further.
type viewerMore struct {
	button widget.Clickable
	open   bool
	menu   contextMenu
	// items are the rows, by the buttons they stand for; what a row does is
	// a click of its button.
	items          map[*widget.Clickable]*surface
	dismiss, panel byte
}

// barActions are the buttons of the bar over m, but for the last, which
// closes the viewer, and the like of a story, which tells a number.
func (v *mediaViewer) barActions(m model.Message, l localization.Catalog) []viewerAction {
	m = v.storyNow(m)
	var actions []viewerAction
	add := func(on bool, a viewerAction) {
		if on {
			actions = append(actions, a)
		}
	}
	add(v.canForward(m), viewerAction{&v.share.forward, iconForward, l.T("viewer.tip_forward"), true})
	add(v.canMakeGIF(m), viewerAction{&v.gif.button, iconGIF, l.T("viewer.gif_title"), false})
	add(v.canEdit(m), viewerAction{&v.edit.button, iconEditBrush, l.T("viewer.tip_edit"), false})
	add(v.canMakeAvatarMain(m), viewerAction{&v.avatar.main, iconCheck, l.T("viewer.avatar_main"), false})
	add(v.canDeleteAvatar(m), viewerAction{&v.avatar.remove, iconDelete, l.T("viewer.avatar_delete"), false})
	add(canKeep(m), viewerAction{&v.copy, iconCopy, l.T("viewer.tip_copy"), false})
	add(v.canSave(m), viewerAction{&v.save, iconDownload, l.T("viewer.tip_save"), false})
	if v.inline != nil {
		add(true, viewerAction{&v.inlineButton, iconSend, l.T("composer.send"), true})
	} else {
		add(v.popout != nil && !m.TimedMedia(), viewerAction{&v.detach, iconOpenInNew, l.T("viewer.tip_window"), false})
	}
	return actions
}

// splitActions tells which of actions a bar width wide shows, and which go
// into the menu: none when there is room, or when the menu's own button would
// take the place of the only one.
func splitActions(gtx layout.Context, actions []viewerAction, width int) (bar, menu []viewerAction) {
	if viewerSides(gtx, width) || len(actions) <= 2 {
		return actions, nil
	}
	for _, a := range actions {
		if a.stays {
			bar = append(bar, a)
		} else {
			menu = append(menu, a)
		}
	}
	if len(menu) < 2 {
		return actions, nil
	}
	return bar, menu
}

// updateMore opens and closes the menu over m, and has its rows click their
// buttons, before those are asked for their clicks.
func (v *mediaViewer) updateMore(gtx layout.Context, m model.Message, l localization.Catalog) {
	o := &v.more
	if o.button.Clicked(gtx) {
		o.open = !o.open
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &o.dismiss, Kinds: pointer.Press})
		if !ok {
			break
		}
		if _, ok := ev.(pointer.Event); ok {
			o.open = false
		}
	}
	_, menu := splitActions(gtx, v.barActions(m, l), gtx.Constraints.Max.X)
	for click, row := range o.items {
		if clickedAway(gtx, row) && o.open && slices.ContainsFunc(menu, func(a viewerAction) bool { return a.click == click }) {
			o.open = false
			click.Click()
		}
	}
	if len(menu) == 0 {
		o.open = false
	}
}

// layoutMore draws the menu, open or closing, under its button.
func (v *mediaViewer) layoutMore(gtx layout.Context, m model.Message, l localization.Catalog) {
	o := &v.more
	_, menu := splitActions(gtx, v.barActions(m, l), gtx.Constraints.Max.X)
	if len(menu) == 0 {
		return
	}
	if o.items == nil {
		o.items = map[*widget.Clickable]*surface{}
	}
	rows := make([]infoMenuItem, 0, len(menu))
	for _, a := range menu {
		if o.items[a.click] == nil {
			o.items[a.click] = new(surface)
		}
		rows = append(rows, infoMenuItem{item: o.items[a.click], icon: a.icon, text: a.tip})
	}
	// Its right edge is the button's: the one before the last (layoutBar).
	at := image.Pt(gtx.Constraints.Max.X-gtx.Dp(12+40+8), gtx.Dp(viewerBar)-gtx.Dp(4))
	o.menu.holder = &v.keys
	layoutActionMenu(gtx, &o.menu, o.open, at, &o.dismiss, &o.panel, rows, nil, 0, nil)
}
