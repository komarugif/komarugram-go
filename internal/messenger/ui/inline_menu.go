// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/schedule"
)

// The menu belongs to the query. Resetting it also drops its target.
type inlineMenu struct {
	menu                                       contextMenu
	target, dismiss, panel                     byte
	hold                                       menuPress
	open                                       bool
	at                                         image.Point
	index                                      int
	send, preview, save, later, online, silent surface
}

func (b *inlinePanel) resultAt(point image.Point) int {
	pos := b.list.Position
	point.Y += pos.Offset
	for n := pos.First; n < min(pos.First+pos.Count, len(b.grid.lines)); n++ {
		line := b.grid.lines[n]
		if point.Y < line.height {
			for i := line.first; i < line.end; i++ {
				if point.In(b.rows[i].box) && !b.rows[i].disabled() {
					return i
				}
			}
			break
		}
		point.Y -= line.height
	}
	return -1
}

func (c *messageComposer) layoutInlineMenu(gtx layout.Context, p *chatPage, body image.Rectangle, l localization.Catalog) {
	b := &c.inline
	m := &b.menu
	for {
		e, ok := m.hold.Update(gtx, &m.target)
		if !ok {
			break
		}
		at := e.Position.Round()
		if i := b.resultAt(at.Sub(body.Min)); i >= 0 {
			*m = inlineMenu{open: true, index: i, at: at}
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	pass := pointer.PassOp{}.Push(gtx.Ops)
	area := clip.Rect(body).Push(gtx.Ops)
	event.Op(gtx.Ops, &m.target)
	area.Pop()
	pass.Pop()

	if !m.open && m.menu.bounds.Empty() {
		return
	}
	r := b.rows[m.index].result
	items := []infoMenuItem{{item: &m.send, icon: iconSend, text: l.T("composer.send")}}
	choice := c.inlineChoice(m.index)
	if choice != nil && c.canScheduleMedia(p, model.OutgoingMessage{Inline: choice}) {
		items = append(items, infoMenuItem{item: &m.later, icon: iconCalendar, text: l.T(schedule.Action(p.kind))})
		if c.canSendOnline(p) {
			items = append(items, infoMenuItem{item: &m.online, icon: iconPersonal, text: l.T("schedule.online")})
		}
		if p.kind != model.KindSaved {
			items = append(items, infoMenuItem{item: &m.silent, icon: iconNotificationsOff, text: l.T("schedule.silent")})
		}
	}
	if r.Kind == model.InlinePhoto || r.Kind == model.InlineVideo && (r.Content != nil || r.Thumb != nil) {
		items = append(items, infoMenuItem{item: &m.preview, icon: iconOpenInNew, text: l.T("inline.open")})
	}
	if gifs, ok := p.source.(model.SavedGIFStore); ok && r.Kind == model.InlineGIF && r.DocumentID != 0 && r.Content != nil && !gifs.SavedGIF(r.Content.ID) {
		items = append(items, infoMenuItem{item: &m.save, icon: iconGIF, text: l.T("composer.save_gif")})
	}
	if m.open {
		if _, ok := gtx.Event(pointer.Filter{Target: &m.dismiss, Kinds: pointer.Press}); ok {
			m.open = false
		}
		for _, it := range items {
			if !m.open || !it.item.Clicked(gtx) {
				continue
			}
			m.open = false
			if it.item == &m.later {
				c.scheduleMedia(gtx, p, l, model.OutgoingMessage{Inline: choice})
			} else if it.item == &m.online || it.item == &m.silent {
				c.submit(c.chat, model.OutgoingMessage{Inline: choice, Schedule: model.Schedule{WhenOnline: it.item == &m.online}, Silent: it.item == &m.silent})
			} else if it.item == &m.save {
				p.saveGIF(model.Message{Kind: r.ContentKind, Media: r.Content}, l)
			} else {
				c.actInline(p, m.index, it.item == &m.preview)
			}
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	if d := c.drafts[p.chat]; d != nil {
		m.menu.holder = &d.editor
	}
	layoutActionMenu(gtx, &m.menu, m.open, m.at, &m.dismiss, &m.panel, items, nil, 0, p.menuBackdrop())
}
