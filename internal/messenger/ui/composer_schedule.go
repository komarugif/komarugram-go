// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"time"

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

// delivery travels with a send request even when its files need conversion.
type delivery struct {
	when   model.Schedule
	silent bool
}

// Each Send button owns the gesture, menu and calendar above it.
type sendMenu struct {
	hold                      menuPress
	menu                      contextMenu
	open, saved, online       bool
	undated                   bool
	hit, dismiss              byte
	later, whenOnline, silent surface
	dialog                    scheduleDialog
	media                     *model.OutgoingMessage
	tab                       model.PickerTab
	// asked is a message the page of scheduled messages has to ask the date
	// of (submit), and media with ready set goes as it is once it has one.
	// want asks the date of what this Send sends, as a click on it does
	// there (sendTarget.asks).
	asked       *model.OutgoingMessage
	ready, want bool
}

// schedules tells whether messages of the chat may wait for a date.
func (c *messageComposer) schedules() bool {
	_, ok := c.source.(model.ScheduledMessagesStore)
	return ok
}

// delivers tells whether Send has a menu: a secret chat keeps nothing for
// later, and still sends without sound.
func (c *messageComposer) delivers() bool {
	return c.schedules() || c.source != nil && model.IsSecretDialog(c.chat)
}

func (c *messageComposer) canScheduleText(p *chatPage, d *messageDraft) bool {
	if c.privateText(c.chat, d.editor.Text(), d.reply) {
		return false
	}
	if !c.delivers() || c.form != 0 || c.recording != nil || d.sending || c.farSlotOf(p, c.chat, d) != farWrite {
		return false
	}
	if d.pending != nil {
		// What was refused may go again, with another date.
		return d.err != nil && c.checkMessage(c.chat, *d.pending) == nil
	}
	return c.permissions(c.chat).Allows(model.SendText)
}

// repeats tells whether what Send sends may repeat: one message, and no
// bot's result.
func (d *messageDraft) repeats() bool {
	return d.pending == nil || repeats(*d.pending)
}

func repeats(msg model.OutgoingMessage) bool {
	return msg.InlineChoice() == nil && (msg.Files == nil || len(msg.Files.Paths) == 1)
}

// A forward's delivery options belong to the destination, which may be
// Saved Messages or several chats, independently of the open conversation.
type sendTarget struct {
	source          any
	chat            int64
	kind            model.ChatKind
	thread          bool
	touch           *touchInput
	allowed, repeat bool
	// asks is set where Send always asks for the date.
	asks bool
	// undated leaves only the sound to choose, no date.
	undated bool
}

func (c *messageComposer) targetFor(p *chatPage, allowed, repeat bool) sendTarget {
	return sendTarget{source: c.source, chat: c.chat, kind: p.kind, thread: p.threadRoot != 0, touch: c.touch, allowed: c.delivers() && allowed && !p.frozen.Frozen(), repeat: repeat, asks: c.queue != nil, undated: !c.schedules()}
}

func (c *messageComposer) canSendOnline(p *chatPage) bool {
	return c.targetFor(p, true, false).canSendOnline()
}

// Telegram Desktop's CanScheduleUntilOnline requires a visible last seen
// and excludes bots, Saved Messages, paid chats and service notifications.
func (t sendTarget) canSendOnline() bool {
	if t.undated || t.chat == 0 || t.kind != model.KindUser || t.thread || t.chat == 777000 {
		return false
	}
	if source, ok := t.source.(model.GiftSender); ok && source.GiftTaker(t.chat).NoMessage {
		return false
	}
	source, ok := t.source.(model.PresenceSource)
	if !ok {
		return false
	}
	presence, known := source.Presence(t.chat)
	return known && presence.Seen == model.SeenAt
}

func (m *sendMenu) target(gtx layout.Context, size image.Point) {
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &m.hit)
}

func (c *messageComposer) updateSendMenu(gtx layout.Context, p *chatPage, d *messageDraft, l localization.Catalog) bool {
	if r := c.recording; r != nil {
		return c.recordDelivery(gtx, p, l, r)
	}
	m := &c.sendMenu
	if msg := m.asked; msg != nil {
		*m = sendMenu{}
		c.scheduleMedia(gtx, p, l, *msg)
		m.ready = true
		return true
	}
	if m.media != nil {
		if !m.dialog.modal.Shown() {
			m.media = nil
			return false
		}
		if !c.canScheduleMedia(p, *m.media) {
			*m = sendMenu{}
			return true
		}
		if when, ok := m.dialog.update(gtx, l); ok {
			if item := m.media.Item; item != nil && !m.ready {
				c.chooseWith(gtx, m.tab, *item, delivery{when: when, silent: m.dialog.silent})
			} else {
				msg := *m.media
				msg.Schedule, msg.Silent = when, m.dialog.silent
				c.submit(c.chat, msg)
			}
		}
		return true
	}
	// What is not chosen above goes through submit, which asks.
	if c.form == 3 {
		target := c.targetFor(p, !d.sending, true)
		target.asks = false
		return m.update(gtx, target, l, &c.confirm, func(choice delivery) { c.sendTasks(l, choice) })
	}
	if c.form == attachContact+1 || c.form == attachPlace+1 {
		if p.secret == nil {
			return false
		}
		target := c.targetFor(p, c.privateCardReady(p.secret), false)
		return m.update(gtx, target, l, &c.confirm, func(choice delivery) { c.sendPrivateCard(p.secret, choice.silent) })
	}
	target := c.targetFor(p, c.canScheduleText(p, d), d.repeats())
	target.asks = false
	handled := m.update(gtx, target, l, &c.send, func(choice delivery) {
		if d.pending != nil {
			msg := *d.pending
			msg.Schedule, msg.Silent = choice.when, choice.silent
			c.submit(c.chat, msg)
			return
		}
		c.submitTextWith(choice.when, choice.silent)
	})
	if m.open {
		c.attachOpen, c.pickerOpen, c.fieldMenu.open = false, false, false
	}
	return handled
}

func (c *messageComposer) canScheduleMedia(p *chatPage, msg model.OutgoingMessage) bool {
	return c.schedules() && c.canDeliverMedia(p, msg)
}

// canDeliverMedia tells whether msg may go without sound.
func (c *messageComposer) canDeliverMedia(p *chatPage, msg model.OutgoingMessage) bool {
	if !c.delivers() || c.pick != nil || c.chat == 0 || p.frozen.Frozen() {
		return false
	}
	d := c.draft(c.chat)
	return !d.sending && d.editing == nil && c.checkMessage(c.chat, msg) == nil
}

// Keep the chosen document or inline result, never a row index in a list
// that may receive another page while the calendar is open.
func (c *messageComposer) scheduleMedia(gtx layout.Context, p *chatPage, l localization.Catalog, msg model.OutgoingMessage) {
	if !c.canScheduleMedia(p, msg) {
		return
	}
	m := &c.sendMenu
	m.media, m.tab, m.ready = &msg, c.tab, false
	m.dialog.open(gtx.Now, p.kind == model.KindSaved, canRepeat(c.source) && repeats(msg))
	m.dialog.silence(msg.Silent)
	m.dialog.update(gtx, l)
}

func canRepeat(source any) bool {
	premium, ok := source.(model.PremiumSource)
	return ok && premium.Premium().Active
}

func scheduledNotice(when model.Schedule, l localization.Catalog) string {
	if when.WhenOnline {
		return l.T("schedule.queued_online")
	}
	at := when.At.Local()
	return l.Format("schedule.queued", map[string]string{"date": dayOfMonth(l, at, time.Now(), true) + " " + at.Format("15:04")})
}

func scheduleAction(kind model.ChatKind) string {
	if kind == model.KindSaved {
		return "schedule.reminder"
	}
	return "schedule.message"
}

func (m *sendMenu) show(gtx layout.Context, t sendTarget) {
	m.open, m.saved, m.online = true, t.kind == model.KindSaved, t.canSendOnline()
	m.undated = t.undated
	gtx.Execute(key.FocusCmd{})
	gtx.Execute(op.InvalidateCmd{})
}

// update consumes the entire gesture, including the release of a held
// finger. Call it before the ordinary click and keyboard handlers.
func (m *sendMenu) update(gtx layout.Context, t sendTarget, l localization.Catalog, button *surface, send func(delivery)) bool {
	m.hold.input = t.touch
	_, pressed := m.hold.Update(gtx, &m.hit)
	if !pressed && !m.open && !m.dialog.modal.Shown() {
		want := m.want
		m.want = false
		if !t.asks || !t.allowed || !button.Clicked(gtx) && !want {
			return false
		}
		m.saved = t.kind == model.KindSaved
		m.date(gtx, t, l, false)
		return true
	}
	button.Clicked(gtx)
	if m.dialog.modal.closing {
		return true
	}
	if !t.allowed {
		*m = sendMenu{}
		return true
	}
	if m.dialog.modal.Shown() {
		if when, ok := m.dialog.update(gtx, l); ok {
			send(delivery{when: when, silent: m.dialog.silent})
		}
		return true
	}
	if pressed {
		m.show(gtx, t)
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
	case !m.undated && m.later.Clicked(gtx):
		m.date(gtx, t, l, false)
	case m.online && m.whenOnline.Clicked(gtx):
		if t.canSendOnline() {
			send(delivery{when: model.Schedule{WhenOnline: true}})
		}
	case !m.saved && m.silent.Clicked(gtx):
		if t.asks {
			m.date(gtx, t, l, true)
		} else {
			send(delivery{silent: true})
		}
	default:
		return true
	}
	m.open = false
	return true
}

// date opens the calendar.
func (m *sendMenu) date(gtx layout.Context, t sendTarget, l localization.Catalog, silent bool) {
	m.dialog.open(gtx.Now, m.saved, t.repeat && canRepeat(t.source))
	m.dialog.silence(silent)
	m.dialog.update(gtx, l)
}

// button adds the same target to a text button as the composer icon.
func (m *sendMenu) button(gtx layout.Context, button *surface, text string) layout.Dimensions {
	dims := textButton(gtx, button, text)
	if gtx.Enabled() {
		m.target(gtx, dims.Size)
	}
	return dims
}

// over draws the menu above the Send button at the end of a centered card.
func (m *sendMenu) over(gtx layout.Context, l localization.Catalog, card *modal) {
	size := gtx.Constraints.Max
	anchor := size.Add(image.Pt(card.height.width, card.height.value)).Div(2).Sub(image.Pt(gtx.Dp(12)-card.shift, gtx.Dp(60)))
	m.layout(gtx, nil, anchor, l)
	if m.dialog.modal.Shown() {
		m.dialog.layout(gtx, l)
	}
}

func (m *sendMenu) layout(gtx layout.Context, backdrop *blurBackdrop, anchor image.Point, l localization.Catalog) {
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
	if m.undated {
		rows = 1
	}
	pad := gtx.Dp(menuPadding)
	h := min(gtx.Dp(menuItemHeight), max(0, (size.Y-2*pad)/rows))
	w := min(gtx.Dp(320), max(0, size.X-gtx.Dp(16)))
	x := max(0, min(anchor.X, size.X)-w)
	y := max(0, anchor.Y-2*pad-h*rows)
	rect := image.Rect(x, y, x+w, y+2*pad+h*rows)
	radius := gtx.Dp(12)
	m.menu.quiet = m.hold.input.byFinger()
	m.menu.LayoutItems(gtx, m.open, rect, menuFromBottomRight, radius, func(gtx layout.Context) layout.Dimensions {
		size := gtx.Constraints.Max
		defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
		overlayFill(gtx, backdrop, size, m.menu.bounds.Min, scheme(gtx).SurfaceContainerHigh, radius)
		event.Op(gtx.Ops, &m.menu)
		row := func(s *surface, icon wdk.IconWidget, label string) {
			inRect(gtx, image.Rect(0, pad, size.X, pad+h), func(gtx layout.Context) layout.Dimensions {
				return menuRow(gtx, s, icon, l.T(label), false)
			})
			pad += h
		}
		if !m.undated {
			row(&m.later, iconCalendar, title)
		}
		if m.online {
			row(&m.whenOnline, iconPersonal, "schedule.online")
		}
		if !m.saved {
			row(&m.silent, iconNotificationsOff, "schedule.silent")
		}
		return layout.Dimensions{Size: size}
	})
}
