// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/wdk"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// sendMenu belongs only to the text Send slot, never to the microphone,
// the retry button or the check mark that saves an edit.
type sendMenu struct {
	hold                      menuPress
	menu                      contextMenu
	open, saved, online       bool
	hit, dismiss              byte
	later, whenOnline, silent surface
	dialog                    scheduleDialog
}

func (c *messageComposer) canScheduleText(p *chatPage, d *messageDraft) bool {
	_, ok := c.source.(model.ScheduledMessagesStore)
	return ok && c.recording == nil && !d.sending && d.pending == nil && c.permissions(c.chat).Allows(model.SendText) && c.farSlotOf(p, c.chat, d) == farWrite
}

// Telegram Desktop's CanScheduleUntilOnline requires a visible last seen
// and excludes bots, Saved Messages, paid chats and service notifications.
func (c *messageComposer) canSendOnline(p *chatPage) bool {
	if p.kind != model.KindUser || p.threadRoot != 0 || c.chat == 777000 {
		return false
	}
	if source, ok := c.source.(model.GiftSender); ok && source.GiftTaker(c.chat).NoMessage {
		return false
	}
	source, ok := c.source.(model.PresenceSource)
	if !ok {
		return false
	}
	presence, known := source.Presence(c.chat)
	return known && presence.Seen == model.SeenAt
}

func (m *sendMenu) target(gtx layout.Context, size image.Point) {
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &m.hit)
}

func (c *messageComposer) updateSendMenu(gtx layout.Context, p *chatPage, d *messageDraft, l localization.Catalog) bool {
	m := &c.sendMenu
	m.hold.input = c.touch
	_, pressed := m.hold.Update(gtx, &m.hit)
	if !pressed && !m.open && !m.dialog.modal.Shown() {
		return false
	}
	if m.dialog.modal.closing {
		return true
	}
	if !c.canScheduleText(p, d) || p.frozen.Frozen() {
		*m = sendMenu{}
		return false
	}
	// Drain the button while the menu owns this gesture, including the
	// release of a finger held over Send.
	c.send.Clicked(gtx)
	if m.dialog.modal.Shown() {
		if when, ok := m.dialog.update(gtx, l); ok {
			c.submitTextWith(when, m.dialog.silent)
		}
		return true
	}
	if pressed {
		m.open, m.saved, m.online = true, p.kind == model.KindSaved, c.canSendOnline(p)
		c.attachOpen, c.pickerOpen, c.fieldMenu.open = false, false, false
		gtx.Execute(key.FocusCmd{})
		gtx.Execute(op.InvalidateCmd{})
		return true
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &m.dismiss, Kinds: pointer.Press}, key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if k, ok := ev.(key.Event); ok && k.State != key.Press {
			continue
		}
		m.open = false
		return true
	}
	switch {
	case m.later.Clicked(gtx):
		source, ok := c.source.(model.PremiumSource)
		m.dialog.open(gtx.Now, m.saved, ok && source.Premium().Active)
		m.dialog.update(gtx, l)
	case m.online && m.whenOnline.Clicked(gtx):
		if c.canSendOnline(p) {
			c.submitTextWith(model.Schedule{WhenOnline: true}, false)
		}
	case !m.saved && m.silent.Clicked(gtx):
		c.submitTextWith(model.Schedule{}, true)
	default:
		return true
	}
	m.open = false
	return true
}

func (m *sendMenu) layout(gtx layout.Context, p *chatPage, anchor image.Point, l localization.Catalog) {
	if !m.open && m.menu.bounds.Empty() {
		return
	}
	size := gtx.Constraints.Max
	if m.open {
		area := clip.Rect{Max: size}.Push(gtx.Ops)
		event.Op(gtx.Ops, &m.dismiss)
		area.Pop()
	}
	rows := 1
	title := "schedule.message"
	if m.saved {
		title = "schedule.reminder"
	} else {
		rows++
	}
	if m.online {
		rows++
	}
	pad := gtx.Dp(menuPadding)
	h := min(gtx.Dp(menuItemHeight), max(0, (size.Y-2*pad)/rows))
	w := min(gtx.Dp(320), max(0, size.X-gtx.Dp(16)))
	x := max(0, min(anchor.X, size.X)-w)
	y := max(0, anchor.Y-2*pad-h*rows)
	rect := image.Rect(x, y, x+w, y+2*pad+h*rows)
	radius := gtx.Dp(12)
	m.menu.Layout(gtx, m.open, rect, menuFromBottomRight, radius, func(gtx layout.Context) layout.Dimensions {
		size := gtx.Constraints.Max
		defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
		overlayFill(gtx, p.menuBackdrop(), size, m.menu.bounds.Min, scheme(gtx).SurfaceContainerHigh, radius)
		event.Op(gtx.Ops, &m.menu)
		row := func(s *surface, icon wdk.IconWidget, label string) {
			inRect(gtx, image.Rect(0, pad, size.X, pad+h), func(gtx layout.Context) layout.Dimensions {
				return menuRow(gtx, s, icon, l.T(label), false)
			})
			pad += h
		}
		row(&m.later, iconCalendar, title)
		if m.online {
			row(&m.whenOnline, iconPersonal, "schedule.online")
		}
		if !m.saved {
			row(&m.silent, iconNotificationsOff, "schedule.silent")
		}
		return layout.Dimensions{Size: size}
	})
}
